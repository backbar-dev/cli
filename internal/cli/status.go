package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/remote"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// Local is the repository's state on this machine.
type Local struct {
	Branch          string `json:"branch"`
	Head            string `json:"head"`
	HeadSignature   string `json:"head_signature"` // N absent, E present but not verified
	DirtyFiles      int    `json:"dirty_files"`
	DeployBranch    string `json:"deploy_branch"`
	OriginTip       string `json:"origin_tip"`
	OriginTipSource string `json:"origin_tip_source"` // ls-remote, local-ref or unavailable
	HeadIsOriginTip bool   `json:"head_is_origin_tip"`
	Ahead           int    `json:"ahead"`
	Behind          int    `json:"behind"`
	ScaffoldCommit  string `json:"scaffold_commit"` // the gitlink HEAD records (server repos)
	ScaffoldMoved   bool   `json:"scaffold_moved"`  // the checked-out scaffold differs from that gitlink
	comparedTip     string // ahead and behind describe this cached ref, even if lookupOrigin finds a newer tip
}

// Remote is the server's deployed state, as read through the admin alias.
type Remote struct {
	Administrator    *remote.Administrator `json:"administrator,omitempty"`
	Target           Target                `json:"target"`
	Reachable        bool                  `json:"reachable"`
	State            *remote.State         `json:"state"`
	LiveIsOriginTip  *bool                 `json:"live_is_origin_tip"`
	HostLayerCurrent *bool                 `json:"host_layer_current"`
	CommandsRun      []string              `json:"commands_run"`
}

// StatusResult is the output of backbar status.
type StatusResult struct {
	Repo   repo.Info `json:"repo"`
	Local  Local     `json:"local"`
	Remote *Remote   `json:"remote"`
}

func statusCmd(a *app) *cobra.Command {
	var alias, branch string
	var local, offline bool
	c := &cobra.Command{
		Use:   "status",
		Short: "Show local state and, for a server repo, the selected release, recorded deployment, conformance and auto-deploy result (read-only)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			res, e := runStatus(c.Context(), a.dir, alias, branch, local, offline)
			emit(a, "status", res, e, func(w io.Writer) { printStatus(w, res) })
			return done(a)
		},
	}
	c.Flags().StringVar(&alias, "ssh-alias", "", "the server's admin alias (default: the inventory's host, with -admin in restricted mode)")
	c.Flags().StringVar(&branch, "branch", "main", "the deploy branch")
	c.Flags().BoolVar(&local, "local", false, "read only this machine; do not contact the server")
	c.Flags().BoolVar(&offline, "offline", false, "use the local origin ref instead of asking the origin with git ls-remote")
	return c
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func localReadFailure() *errs.Error {
	return errs.New(errs.Internal, "Check the repository index and temporary directory.", "could not read the working tree safely")
}

func readLocal(ctx context.Context, info repo.Info, branch string) (Local, *errs.Error) {
	d := info.Root
	l := Local{DeployBranch: branch, OriginTipSource: "unavailable"}
	if !info.IsGit {
		return Local{}, localReadFailure()
	}
	var ok bool
	l.Branch, l.Head, ok = runx.GitHead(ctx, d)
	if !ok {
		return Local{}, localReadFailure()
	}
	if l.Head != "" {
		// Report presence without executing a checkout's chosen verifier.
		raw, ok := git(ctx, d, "cat-file", "commit", l.Head)
		if !ok {
			return Local{}, localReadFailure()
		}
		headers, _, _ := strings.Cut(raw, "\n\n")
		l.HeadSignature = "N"
		if strings.Contains(headers, "\ngpgsig ") || strings.Contains(headers, "\ngpgsig-sha256 ") {
			l.HeadSignature = "E"
		}
	}
	localRef, ok := runx.GitRef(ctx, d, "refs/remotes/origin/"+branch)
	if !ok {
		return Local{}, localReadFailure()
	}
	if localRef != "" {
		l.OriginTip, l.OriginTipSource = localRef, "local-ref"
	}
	l.HeadIsOriginTip = l.Head != "" && l.Head == l.OriginTip
	if l.Head != "" && localRef != "" {
		out, ok := git(ctx, d, "rev-list", "--left-right", "--count", localRef+"..."+l.Head)
		f := strings.Fields(out)
		if !ok || len(f) != 2 {
			return Local{}, localReadFailure()
		}
		var err error
		l.Behind, err = strconv.Atoi(f[0])
		if err != nil {
			return Local{}, localReadFailure()
		}
		l.Ahead, err = strconv.Atoi(f[1])
		if err != nil {
			return Local{}, localReadFailure()
		}
		l.comparedTip = localRef
	}
	if info.Kind == repo.Server && l.Head != "" {
		entry, ok := git(ctx, d, "ls-tree", l.Head, "--", "scaffold")
		if !ok {
			return Local{}, localReadFailure()
		}
		if entry != "" {
			metadata, path, _ := strings.Cut(entry, "\t")
			fields := strings.Fields(metadata)
			if path != "scaffold" || len(fields) != 3 || !runx.ValidObjectID(fields[2]) {
				return Local{}, localReadFailure()
			}
			// An ordinary tracked directory is not a submodule.
			if fields[0] == "160000" && fields[1] == "commit" {
				l.ScaffoldCommit = fields[2]
				co, ok := git(ctx, d+"/scaffold", "rev-parse", "--verify", "HEAD")
				if !ok || !runx.ValidObjectID(co) {
					return Local{}, localReadFailure()
				}
				l.ScaffoldMoved = co != l.ScaffoldCommit
			}
		}
	}
	return l, nil
}

func (l *Local) lookupOrigin(ctx context.Context, dir string) *errs.Error {
	remote, ok := runx.GitOrigin(ctx, dir)
	if !ok {
		return localReadFailure()
	}
	// A remote lookup is optional. The local tracking ref is the fallback.
	if tip, ok := runx.GitTip(ctx, dir, remote, l.DeployBranch); ok {
		l.OriginTip, l.OriginTipSource = tip, "ls-remote"
		l.HeadIsOriginTip = l.Head != "" && l.Head == tip
	}
	return nil
}

func boolp(b bool) *bool { return &b }

func runStatus(ctx context.Context, dir, aliasFlag, branch string, local, offline bool) (StatusResult, *errs.Error) {
	var res StatusResult
	info, e := detect(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	if !info.IsGit {
		// The version check only chooses the remedy. Failed discovery
		// cannot yield a change count, even if Git is now available.
		if _, ok := runx.GitVersion(ctx, info.Root); !ok {
			return res, errs.New(errs.PrereqMissing, installGit, "could not read the working tree safely")
		}
		return res, errs.New(errs.NotARepo, "Check the Git working tree selected by --dir.", "could not read the working tree safely")
	}
	// Finish checking the local worktree before contacting an origin.
	state, e := readLocal(ctx, info, branch)
	if e != nil {
		return res, e
	}
	changes, ok := runx.GitStatus(ctx, info.Root, state.Head)
	if !ok {
		return res, localReadFailure()
	}
	if changes != "" {
		state.DirtyFiles = 1 + strings.Count(changes, "\n")
	}
	if !offline {
		if e := state.lookupOrigin(ctx, info.Root); e != nil {
			return res, e
		}
	}
	res.Local = state
	if info.Kind != repo.Server || local {
		return res, nil
	}
	t, te := resolveTarget(ctx, info.Root, aliasFlag)
	rm := &Remote{Target: t, CommandsRun: []string{}}
	res.Remote = rm
	if te != nil {
		return res, te
	}
	rm.CommandsRun = append(rm.CommandsRun, "ssh "+t.Alias+" <remote.StatusScript: readlink, sed -n, systemctl show, sudo -n cat, sudo -n journalctl, sudo -n /usr/local/sbin/vps-deployd status --summary>")
	r := remote.RunStatus(ctx, t.Alias)
	if r.Oversized {
		return res, errs.New(errs.RemoteUnexpected, "Ask the administrator to check the size of the status reports.", "oversized reply from %s", t.Alias)
	}
	if r.ExitCode == 255 || r.StartErr != nil {
		// RunStatus returns only the SSH diagnostic stream on failure.
		detail := []rune(displayText(firstLine(r.Output)))
		message := "no answer from " + t.Alias
		if errors.Is(r.StartErr, exec.ErrWaitDelay) {
			message = "connection to " + t.Alias + " did not close cleanly"
		}
		if len(detail) > 0 {
			message += ": " + string(detail[:min(len(detail), 200)])
		}
		return res, errs.New(errs.SSHUnreachable, "Try again shortly. If it persists, run backbar doctor. Do not try other aliases or keys.", "%s", message)
	}
	if !r.OK() {
		return res, errs.New(errs.RemoteUnexpected, "Run backbar doctor, then try again.", "status read from %s failed (exit %d)", t.Alias, r.ExitCode)
	}
	st, admin, ok := remote.ParseStatus(r.Output)
	if !ok {
		return res, errs.New(errs.RemoteUnexpected, "Run backbar doctor, then try again.", "%s answered, but not with the probe's output (exit %d)", t.Alias, r.ExitCode)
	}
	rm.Reachable, rm.State, rm.Administrator = true, &st, admin
	if st.LiveCommit != "" && res.Local.OriginTip != "" {
		rm.LiveIsOriginTip = boolp(st.LiveCommit == res.Local.OriginTip)
	}
	// Machine writes the literal "unknown" when the site play cannot resolve its commit.
	if runx.ValidObjectID(st.HostApplied) && runx.ValidObjectID(st.ReleaseScaffold) {
		rm.HostLayerCurrent = boolp(st.HostApplied == st.ReleaseScaffold)
	}
	return res, nil
}

func yesNo(b *bool) string {
	switch {
	case b == nil:
		return "unknown"
	case *b:
		return "yes"
	}
	return "no"
}

func statusValue(s string) string {
	return cmp.Or(strings.TrimSpace(displayText(s)), "unknown")
}

func printStatus(w io.Writer, r StatusResult) {
	if r.Local.OriginTipSource == "" {
		return
	}
	l := r.Local
	fmt.Fprintf(w, "Repository: %s (%s)\n", displayText(tilde(r.Repo.Root)), r.Repo.Kind)
	signature := l.HeadSignature
	switch signature {
	case "E":
		signature += ", present but unverified by this CLI"
	case "N":
		signature += ", none present"
	}
	checkout := "HEAD"
	if l.Branch != "" {
		checkout = "branch " + displayText(l.Branch)
	}
	fmt.Fprintf(w, "  %s at %s (signature %s), %d changed file(s)\n", checkout, statusValue(shortSHA(l.Head)), statusValue(signature), l.DirtyFiles)
	fmt.Fprintf(w, "  origin/%s is ", displayText(l.DeployBranch))
	if l.OriginTip == "" {
		fmt.Fprintln(w, "unavailable")
	} else {
		fmt.Fprintf(w, "%s (%s)", shortSHA(l.OriginTip), l.OriginTipSource)
		if l.comparedTip == l.OriginTip {
			fmt.Fprintf(w, "; ahead %d, behind %d", l.Ahead, l.Behind)
		}
		fmt.Fprintln(w)
	}
	if l.ScaffoldCommit != "" {
		fmt.Fprintf(w, "  scaffold %s (checked-out copy moved: %v)\n", shortSHA(l.ScaffoldCommit), l.ScaffoldMoved)
	}
	if r.Remote == nil {
		return
	}
	fmt.Fprintf(w, "Server through %s:\n", displayText(r.Remote.Target.Alias))
	s := r.Remote.State
	if s == nil {
		fmt.Fprintln(w, "  not read")
		return
	}
	fmt.Fprintf(w, "  selected release %s (release tree %v), matches origin tip: %s\n", statusValue(shortSHA(s.LiveCommit)), s.ReleaseTree, yesNo(r.Remote.LiveIsOriginTip))
	if s.ReleaseTree {
		fmt.Fprintf(w, "  last recorded deployment %s\n", statusValue(shortSHA(s.LastDeployed)))
	}
	fmt.Fprintf(w, "  auto-deploy service %s, unit result %s", statusValue(s.AutoDeploy.ActiveState), statusValue(s.AutoDeploy.Result))
	if line := strings.TrimSpace(displayText(s.LastDeployLine)); line != "" {
		fmt.Fprintf(w, ", last deploy line %s (%s)", line, statusValue(s.LastOutcome))
	}
	fmt.Fprintln(w)
	if s.Held != "" {
		fmt.Fprintf(w, "  held commit %s\n", displayText(shortSHA(s.Held)))
	}
	fmt.Fprintf(w, "  host layer applied %s, current: %s\n", statusValue(shortSHA(s.HostApplied)), yesNo(r.Remote.HostLayerCurrent))
	if s.Conformance.Available {
		fmt.Fprintf(w, "  conformance: %d of %d failed (%s)\n", s.Conformance.Failed, s.Conformance.Checked, displayText(s.Conformance.CheckedAt))
	}
	if r.Remote.Administrator != nil {
		printAdministrator(w, r.Remote.Administrator)
	}
	for _, u := range s.Unavailable {
		fmt.Fprintf(w, "  not read: %s\n", displayText(u))
	}
}
