package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/runx"
)

// The engineering loop: an agent opens a pull request with auto-merge on, and
// the Git host merges it, squashed and pinned to the head it checked, the
// moment the required checks pass. Nobody pushes to main directly, and nothing
// waits for a person, a label or a scheduled merger. repo protect applies the
// repository rules that make that so. GitHub is the host today; GitLab, Gitea
// and Forgejo offer the same three things (required checks, a protected
// default branch and merge-when-green), so another host is another adapter
// here, not a different loop.

// rulesetName is the one ruleset repo protect owns on each repository.
const rulesetName = "Backbar main"

// actionsAppID is GitHub Actions' app ID. Each required check must come from
// it, so no other token can report a check of the same name.
const actionsAppID = 15368

// RepoProtectResult is the output of backbar repo protect.
type RepoProtectResult struct {
	Repo           string   `json:"repo"`
	DryRun         bool     `json:"dry_run"`
	RequiredChecks []string `json:"required_checks"`
	Changes        []string `json:"changes"` // empty when the repository already followed the rules
	RulesetID      int64    `json:"ruleset_id"`
}

// hostAPI calls the Git host's REST API. body is sent as JSON when not nil.
type hostAPI func(ctx context.Context, method, path string, body any) ([]byte, error)

// newHostAPI is replaced in the tests.
var newHostAPI = func() (hostAPI, *errs.Error) {
	if _, ok := runx.Look("gh"); !ok {
		return nil, errs.New(errs.PrereqMissing, "Install the GitHub CLI (gh) and sign in with an account that administers the repository.", "gh is not on PATH")
	}
	return ghAPI, nil
}

func ghAPI(ctx context.Context, method, path string, body any) ([]byte, error) {
	args := []string{"api", "-X", method, "-H", "Accept: application/vnd.github+json", "-H", "X-GitHub-Api-Version: 2022-11-28", path}
	o := runx.Opts{Timeout: 30 * time.Second}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		args = append(args, "--input", "-")
		o.Stdin = string(b)
	}
	r := runx.Run(ctx, o, "gh", args...)
	if !r.OK() {
		return nil, fmt.Errorf("gh %s %s: %s", method, path, firstLine(r.Output))
	}
	return []byte(r.Output), nil
}

func repoCmd(a *app) *cobra.Command {
	r := &cobra.Command{Use: "repo", Short: "Repository rules for the engineering loop"}
	var repoName string
	var checks []string
	var dryRun, noChecks bool
	p := &cobra.Command{
		Use:   "protect",
		Short: "Apply the engineering loop's rules: required checks on main, no direct pushes, squash merges, auto-merge on",
		Long: "repo protect makes the repository's default branch accept changes only through a pull request\n" +
			"whose required checks have passed, squash-merged, and lets each pull request merge itself the\n" +
			"moment they pass. It allows auto-merge, allows only squash merges, deletes merged branches, and\n" +
			"keeps one ruleset named \"" + rulesetName + "\": no direct pushes, force pushes or deletion of the\n" +
			"default branch, no bypass, and the --check names reported by GitHub Actions. Run it again to\n" +
			"change the checks; without --check it keeps the checks already required. A repository with\n" +
			"nothing to check (prose only) passes --no-checks, and its pull requests merge once opened with\n" +
			"auto-merge on. It needs an account\n" +
			"that administers the repository. Agents then open each pull request ready for review and turn\n" +
			"auto-merge on (gh pr merge --auto --squash); a draft, or auto-merge turned off, is the stop.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if noChecks && len(checks) > 0 {
				emit(a, "repo protect", RepoProtectResult{Changes: []string{}, RequiredChecks: []string{}}, errs.New(errs.Usage, "Pass either --check or --no-checks.", "--no-checks contradicts --check"), nil)
				return done(a)
			}
			res, e := runRepoProtect(c.Context(), a.dir, repoName, checks, noChecks, dryRun)
			emit(a, "repo protect", res, e, func(w io.Writer) { printRepoProtect(w, res) })
			return done(a)
		},
	}
	p.Flags().StringVar(&repoName, "repo", "", "OWNER/NAME (default: the origin remote's GitHub repository)")
	p.Flags().StringArrayVar(&checks, "check", nil, "a check that must pass before a merge, as GitHub shows it (for example \"ci / checks\"); repeat for each")
	p.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change and change nothing")
	p.Flags().BoolVar(&noChecks, "no-checks", false, "require no checks, for a repository with nothing to check")
	r.AddCommand(p)
	return r
}

var githubRemote = regexp.MustCompile(`github\.com[:/]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
var repoNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func resolveRepoName(ctx context.Context, dir, flag string) (string, *errs.Error) {
	if flag != "" {
		if !repoNamePattern.MatchString(flag) {
			return "", errs.New(errs.Usage, "Pass --repo as OWNER/NAME.", "%q is not OWNER/NAME", flag)
		}
		return flag, nil
	}
	url, ok := git(ctx, dir, "remote", "get-url", "origin")
	if !ok {
		return "", errs.New(errs.Usage, "Pass --repo OWNER/NAME, or run inside a clone whose origin is on GitHub.", "no origin remote in %s", dir)
	}
	m := githubRemote.FindStringSubmatch(url)
	if m == nil {
		return "", errs.New(errs.Usage, "Pass --repo OWNER/NAME.", "origin %q is not a GitHub repository", url)
	}
	return m[1] + "/" + m[2], nil
}

type repoSettings struct {
	AllowAutoMerge      bool `json:"allow_auto_merge"`
	AllowSquashMerge    bool `json:"allow_squash_merge"`
	AllowMergeCommit    bool `json:"allow_merge_commit"`
	AllowRebaseMerge    bool `json:"allow_rebase_merge"`
	DeleteBranchOnMerge bool `json:"delete_branch_on_merge"`
}

var wantSettings = repoSettings{AllowAutoMerge: true, AllowSquashMerge: true, DeleteBranchOnMerge: true}

type ruleset struct {
	ID          int64  `json:"id,omitempty"`
	Name        string `json:"name"`
	Target      string `json:"target"`
	Enforcement string `json:"enforcement"`
	Conditions  struct {
		RefName struct {
			Include []string `json:"include"`
			Exclude []string `json:"exclude"`
		} `json:"ref_name"`
	} `json:"conditions"`
	BypassActors []json.RawMessage `json:"bypass_actors"`
	Rules        []rule            `json:"rules"`
}

type rule struct {
	Type       string          `json:"type"`
	Parameters json.RawMessage `json:"parameters,omitempty"`
}

type statusCheck struct {
	Context       string `json:"context"`
	IntegrationID int64  `json:"integration_id,omitempty"`
}

type checksParams struct {
	Strict bool          `json:"strict_required_status_checks_policy"`
	Checks []statusCheck `json:"required_status_checks"`
}

type prParams struct {
	Approvals           int      `json:"required_approving_review_count"`
	DismissStale        bool     `json:"dismiss_stale_reviews_on_push"`
	CodeOwners          bool     `json:"require_code_owner_review"`
	LastPushApproval    bool     `json:"require_last_push_approval"`
	ThreadResolution    bool     `json:"required_review_thread_resolution"`
	AllowedMergeMethods []string `json:"allowed_merge_methods"`
}

func mustRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// wantRuleset is the ruleset the loop needs. Checks are not strict: a pull
// request need not be rebased onto main before it merges, because the checks
// run again on main after every merge, and requiring it would stall
// auto-merge whenever main moves. No review is required by the host: the
// owner chose checks alone as the gate before the first release candidate.
func wantRuleset(checks []string) ruleset {
	var r ruleset
	r.Name, r.Target, r.Enforcement = rulesetName, "branch", "active"
	r.Conditions.RefName.Include = []string{"~DEFAULT_BRANCH"}
	r.Conditions.RefName.Exclude = []string{}
	r.BypassActors = []json.RawMessage{}
	sc := make([]statusCheck, 0, len(checks))
	for _, c := range checks {
		sc = append(sc, statusCheck{Context: c, IntegrationID: actionsAppID})
	}
	r.Rules = []rule{
		{Type: "deletion"},
		{Type: "non_fast_forward"},
		{Type: "pull_request", Parameters: mustRaw(prParams{AllowedMergeMethods: []string{"squash"}})},
	}
	if len(sc) > 0 {
		r.Rules = append(r.Rules, rule{Type: "required_status_checks", Parameters: mustRaw(checksParams{Checks: sc})})
	}
	return r
}

// summary reduces a ruleset to the parts repo protect owns, for comparison.
func summary(r ruleset) string {
	var parts []string
	parts = append(parts, "enforcement="+r.Enforcement, "include="+strings.Join(r.Conditions.RefName.Include, ","), fmt.Sprintf("bypass=%d", len(r.BypassActors)))
	var types []string
	for _, x := range r.Rules {
		types = append(types, x.Type)
		switch x.Type {
		case "required_status_checks":
			var p checksParams
			_ = json.Unmarshal(x.Parameters, &p)
			var cs []string
			for _, c := range p.Checks {
				cs = append(cs, fmt.Sprintf("%s@%d", c.Context, c.IntegrationID))
			}
			sort.Strings(cs)
			parts = append(parts, fmt.Sprintf("checks=%s strict=%v", strings.Join(cs, ","), p.Strict))
		case "pull_request":
			var p prParams
			_ = json.Unmarshal(x.Parameters, &p)
			m := append([]string(nil), p.AllowedMergeMethods...)
			sort.Strings(m)
			parts = append(parts, fmt.Sprintf("approvals=%d merge=%s", p.Approvals, strings.Join(m, ",")))
		}
	}
	sort.Strings(types)
	parts = append(parts, "rules="+strings.Join(types, ","))
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

func requiredChecks(r ruleset) []string {
	var out []string
	for _, x := range r.Rules {
		if x.Type != "required_status_checks" {
			continue
		}
		var p checksParams
		_ = json.Unmarshal(x.Parameters, &p)
		for _, c := range p.Checks {
			out = append(out, c.Context)
		}
	}
	return out
}

func hostRefused(err error) *errs.Error {
	return errs.New(errs.HostRefused, "Run it with an account that administers the repository; do not retry with other credentials.", "%v", err)
}

func runRepoProtect(ctx context.Context, dir, repoFlag string, checkFlags []string, noChecks, dryRun bool) (RepoProtectResult, *errs.Error) {
	res := RepoProtectResult{DryRun: dryRun, Changes: []string{}, RequiredChecks: []string{}}
	name, e := resolveRepoName(ctx, dir, repoFlag)
	if e != nil {
		return res, e
	}
	res.Repo = name
	api, e := newHostAPI()
	if e != nil {
		return res, e
	}

	// Repository settings.
	b, err := api(ctx, "GET", "repos/"+name, nil)
	if err != nil {
		return res, hostRefused(err)
	}
	var have repoSettings
	if err := json.Unmarshal(b, &have); err != nil {
		return res, errs.New(errs.Internal, "", "reading repos/%s: %v", name, err)
	}
	patch := map[string]bool{}
	note := func(field string, from, to bool) {
		if from != to {
			patch[field] = to
			res.Changes = append(res.Changes, fmt.Sprintf("%s: %v -> %v", field, from, to))
		}
	}
	note("allow_auto_merge", have.AllowAutoMerge, wantSettings.AllowAutoMerge)
	note("allow_squash_merge", have.AllowSquashMerge, wantSettings.AllowSquashMerge)
	note("allow_merge_commit", have.AllowMergeCommit, wantSettings.AllowMergeCommit)
	note("allow_rebase_merge", have.AllowRebaseMerge, wantSettings.AllowRebaseMerge)
	note("delete_branch_on_merge", have.DeleteBranchOnMerge, wantSettings.DeleteBranchOnMerge)

	// The ruleset, if repo protect made one before.
	b, err = api(ctx, "GET", "repos/"+name+"/rulesets?per_page=100", nil)
	if err != nil {
		return res, hostRefused(err)
	}
	var list []ruleset
	if err := json.Unmarshal(b, &list); err != nil {
		return res, errs.New(errs.Internal, "", "reading rulesets: %v", err)
	}
	var existing *ruleset
	for _, r := range list {
		if r.Name == rulesetName {
			b, err := api(ctx, "GET", fmt.Sprintf("repos/%s/rulesets/%d", name, r.ID), nil)
			if err != nil {
				return res, hostRefused(err)
			}
			var full ruleset
			if err := json.Unmarshal(b, &full); err != nil {
				return res, errs.New(errs.Internal, "", "reading ruleset %d: %v", r.ID, err)
			}
			existing = &full
			res.RulesetID = r.ID
			break
		}
	}

	checks := dedupe(checkFlags)
	if len(checks) == 0 && existing != nil && !noChecks {
		checks = requiredChecks(*existing)
	}
	if len(checks) == 0 && !noChecks {
		cands := candidateChecks(ctx, api, name)
		hint := "Pass each check that must pass before a merge with --check."
		if len(cands) > 0 {
			hint += " The latest pull request reported: " + strings.Join(cands, "; ") + ". Choose those that run on every pull request."
		}
		res.Changes = []string{} // nothing is applied without the checks
		return res, errs.New(errs.Usage, hint, "%s requires no checks yet, and no --check was given", name)
	}
	res.RequiredChecks = checks
	want := wantRuleset(checks)
	write := true
	switch {
	case existing == nil:
		res.Changes = append(res.Changes, fmt.Sprintf("ruleset %q: created, requiring %s", rulesetName, describeChecks(checks)))
	case summary(*existing) != summary(want):
		res.Changes = append(res.Changes, fmt.Sprintf("ruleset %q: updated to require %s", rulesetName, describeChecks(checks)))
	default:
		write = false
	}

	if dryRun {
		return res, nil
	}
	if len(patch) > 0 {
		if _, err := api(ctx, "PATCH", "repos/"+name, patch); err != nil {
			return res, hostRefused(err)
		}
	}
	switch {
	case !write:
	case res.RulesetID == 0:
		b, err := api(ctx, "POST", "repos/"+name+"/rulesets", want)
		if err != nil {
			return res, hostRefused(err)
		}
		var made ruleset
		_ = json.Unmarshal(b, &made)
		res.RulesetID = made.ID
	default:
		if _, err := api(ctx, "PUT", fmt.Sprintf("repos/%s/rulesets/%d", name, res.RulesetID), want); err != nil {
			return res, hostRefused(err)
		}
	}
	return res, nil
}

// candidateChecks lists the successful checks on the newest pull request's
// head, to help choose --check. It is advice only, so errors are ignored.
func candidateChecks(ctx context.Context, api hostAPI, name string) []string {
	b, err := api(ctx, "GET", "repos/"+name+"/pulls?state=all&per_page=1", nil)
	if err != nil {
		return nil
	}
	var prs []struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if json.Unmarshal(b, &prs) != nil || len(prs) == 0 {
		return nil
	}
	b, err = api(ctx, "GET", "repos/"+name+"/commits/"+prs[0].Head.SHA+"/check-runs?per_page=100", nil)
	if err != nil {
		return nil
	}
	var runs struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if json.Unmarshal(b, &runs) != nil {
		return nil
	}
	var out []string
	for _, r := range runs.CheckRuns {
		if r.Conclusion == "success" {
			out = append(out, r.Name)
		}
	}
	return dedupe(out)
}

func describeChecks(checks []string) string {
	if len(checks) == 0 {
		return "no checks"
	}
	return strings.Join(checks, ", ")
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func printRepoProtect(w io.Writer, r RepoProtectResult) {
	if r.Repo == "" {
		return
	}
	verb := "Applied"
	if r.DryRun {
		verb = "Would apply"
	}
	if len(r.Changes) == 0 {
		fmt.Fprintf(w, "%s already follows the engineering loop's rules.\n", r.Repo)
	} else {
		fmt.Fprintf(w, "%s to %s:\n", verb, r.Repo)
		for _, c := range r.Changes {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	if len(r.RequiredChecks) > 0 {
		fmt.Fprintf(w, "Required checks: %s\n", strings.Join(r.RequiredChecks, ", "))
	}
}
