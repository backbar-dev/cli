package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/localfile"
	"github.com/backbar-dev/cli/internal/remote"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// Check is one line of the doctor's report.
type Check struct {
	Name        string `json:"name"`
	Status      string `json:"status"` // ok, warn, fail or skip
	Detail      string `json:"detail"`
	Remediation string `json:"remediation"`
}

// DoctorResult is the output of backbar doctor.
type DoctorResult struct {
	Repo   repo.Info `json:"repo"`
	Target *Target   `json:"target"`
	Checks []Check   `json:"checks"`
	Failed int       `json:"failed"`
	Warned int       `json:"warned"`
}

type tool struct {
	name    string
	args    []string
	need    func(repo.Kind) bool
	install string
}

func always(repo.Kind) bool { return true }
func kinds(ks ...repo.Kind) func(repo.Kind) bool {
	return func(k repo.Kind) bool {
		for _, x := range ks {
			if x == k {
				return true
			}
		}
		return false
	}
}

const installGit = "Install Git 2.36 or later."

var tools = []tool{
	{"git", []string{"--version"}, always, installGit},
	{"ssh", []string{"-V"}, always, "Install OpenSSH."},
	{"sops", []string{"--version"}, kinds(repo.Server), "Install sops (brew install sops); a server repo keeps its secrets in SOPS."},
	{"age", []string{"--version"}, kinds(repo.Server), "Install age (brew install age); SOPS uses it for the owner's key."},
	{"gh", []string{"--version"}, func(repo.Kind) bool { return false }, "Install the GitHub CLI (brew install gh)."},
	{"docker", []string{"--version"}, func(repo.Kind) bool { return false }, "Install Docker Desktop, or another Docker engine."},
	{"go", []string{"version"}, kinds(repo.App), "Install Go; an app is built and checked with it."},
}

// checkGHAuth is switched off by the tests, because gh auth status asks GitHub.
var checkGHAuth = true

// displayText is only for display. Keep control characters out of the
// terminal without changing the values used for version or file checks.
func displayText(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

func doctorCmd(a *app) *cobra.Command {
	var alias string
	var local bool
	c := &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine's tools, commit signing and, for a server repo, the admin alias (read-only)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			res, e := runDoctor(ctx, a.dir, alias, local)
			emit(a, "doctor", res, e, func(w io.Writer) { printChecks(w, res) })
			return done(a)
		},
	}
	c.Flags().StringVar(&alias, "ssh-alias", "", "the server's admin alias (default: the inventory's host, with -admin in restricted mode)")
	c.Flags().BoolVar(&local, "local", false, "skip the server connection check")
	return c
}

func runDoctor(ctx context.Context, dir, aliasFlag string, local bool) (DoctorResult, *errs.Error) {
	res := DoctorResult{Checks: []Check{}}
	info, e := detect(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	add := func(c Check) {
		c.Detail = displayText(c.Detail)
		res.Checks = append(res.Checks, c)
	}

	for _, t := range tools {
		st := "warn"
		if t.need(info.Kind) {
			st = "fail"
		}
		path, ok := runx.Look(t.name)
		if !ok {
			add(Check{"tool:" + t.name, st, "not found on PATH", t.install})
			continue
		}
		if t.name == "git" {
			version, supported := runx.GitVersion(ctx, info.Root)
			if supported {
				st = "ok"
				t.install = ""
			}
			add(Check{"tool:git", st, firstLine(version), t.install})
			continue
		}
		r := runx.Run(ctx, runx.Opts{Timeout: 15 * time.Second, Env: []string{"SOPS_DISABLE_VERSION_CHECK=1", "GOTOOLCHAIN=local", "TMPDIR=/tmp"}}, path, t.args...)
		version := firstLine(r.Output)
		if !r.OK() || version == "" {
			command := t.name + " " + strings.Join(t.args, " ")
			add(Check{"tool:" + t.name, st, "Could not read the tool version.", "Run " + command + " to check the installation."})
			continue
		}
		add(Check{"tool:" + t.name, "ok", version, ""})
	}

	if (info.Kind == repo.App || info.Kind == repo.Static) && makeTargets(info.Root)["doctor"] {
		add(Check{"project:doctor", "skip", "Run make doctor in the project for its pinned tool checks.", ""})
	}

	if _, ok := runx.Look("gh"); ok && checkGHAuth {
		r := runx.Run(ctx, runx.Opts{Timeout: 15 * time.Second}, "gh", "auth", "status")
		if r.OK() {
			add(Check{"gh:signed-in", "ok", "the GitHub CLI is signed in", ""})
		} else {
			add(Check{"gh:signed-in", "warn", "the GitHub CLI is not signed in", "A person signs in with: gh auth login"})
		}
	}

	signingChecks(ctx, info, add)

	if info.Kind == repo.Server && !local {
		t, te := resolveTarget(ctx, info.Root, aliasFlag)
		res.Target = &t
		switch {
		case te != nil:
			add(Check{"server:alias", "fail", te.Message, te.Remediation})
		default:
			add(Check{"server:alias", "ok", fmt.Sprintf("%s (from %s)", t.Alias, t.AliasSource), ""})
			p, r := remote.DoPing(ctx, t.Alias)
			if !p.Reachable {
				add(Check{"server:ssh", "fail", "no answer over SSH: " + firstLine(r.Output),
					"If the key is not loaded, a person runs ssh-add for it. If the server is down, check the provider's panel. Do not try other aliases or keys."})
			} else {
				add(Check{"server:ssh", "ok", "the server answered through " + t.Alias, ""})
				if p.SudoNoPass {
					add(Check{"server:sudo-read", "ok", "sudo -n works, so status can read root-owned deploy state", ""})
				} else {
					add(Check{"server:sudo-read", "warn", "sudo -n is refused for this account, so status reads only world-readable state", ""})
				}
			}
		}
	}

	for _, c := range res.Checks {
		switch c.Status {
		case "fail":
			res.Failed++
		case "warn":
			res.Warned++
		}
	}
	if res.Failed > 0 {
		return res, errs.New(errs.DoctorFailed, "Fix each check marked fail; the remediation is given beside it.", "%d check(s) failed", res.Failed)
	}
	return res, nil
}

// signingChecks reads git's signing settings as they apply in the repository.
// A server deploys only signed commits, so in a server repo an unsigned setup
// fails; elsewhere it warns.
func signingChecks(ctx context.Context, info repo.Info, add func(Check)) {
	st := "warn"
	if info.Kind == repo.Server {
		st = "fail"
	}
	sign, format, key := runx.GitSigning(ctx, info.Root)
	if !sign {
		add(Check{"signing:commit.gpgsign", st, "commit.gpgsign is not true here, so commits are not signed",
			"A person sets up signing once, with the server repo's scripts/setup.sh signing or git config commit.gpgsign true."})
	} else {
		add(Check{"signing:commit.gpgsign", "ok", "commits are signed", ""})
	}
	if format != "ssh" {
		add(Check{"signing:gpg.format", st, fmt.Sprintf("gpg.format is %q; the platform expects ssh signing", format), "git config gpg.format ssh"})
		return
	}
	add(Check{"signing:gpg.format", "ok", "ssh", ""})
	if key == "" {
		add(Check{"signing:key", st, "user.signingkey is not set", "A person sets user.signingkey to the public half of their signing key."})
		return
	}
	pub := expandTilde(key)
	if !strings.HasSuffix(pub, ".pub") && !strings.HasPrefix(key, "ssh-") {
		if _, err := os.Stat(pub + ".pub"); err == nil {
			pub += ".pub"
		}
	}
	body := ""
	if strings.HasPrefix(key, "ssh-") || strings.HasPrefix(key, "key::") {
		body = strings.TrimPrefix(key, "key::")
		add(Check{"signing:key", "ok", "user.signingkey holds a literal public key", ""})
	} else if b, err := localfile.Read(pub); err == nil {
		body = strings.TrimSpace(string(b))
		add(Check{"signing:key", "ok", tilde(pub), ""})
	} else {
		add(Check{"signing:key", st, tilde(pub) + " does not exist", "A person points user.signingkey at their signing key's .pub file."})
		return
	}
	f := strings.Fields(body)
	if len(f) < 2 {
		return
	}
	loaded, _ := runx.Output(ctx, "", "ssh-add", "-L")
	if strings.Contains(loaded, f[1]) {
		add(Check{"signing:agent", "ok", "the signing key is loaded in ssh-agent", ""})
	} else {
		add(Check{"signing:agent", "warn", "the signing key is not loaded in ssh-agent, so a commit will ask for its passphrase",
			"A person loads it with ssh-add; backbar never handles the passphrase."})
	}
}

func printChecks(w io.Writer, r DoctorResult) {
	if len(r.Checks) == 0 {
		return
	}
	fmt.Fprintf(w, "Repository: %s (%s)\n", displayText(tilde(r.Repo.Root)), r.Repo.Kind)
	for _, c := range r.Checks {
		fmt.Fprintf(w, "  %-5s %-24s %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
		if c.Status != "ok" && c.Remediation != "" {
			fmt.Fprintf(w, "        %s\n", c.Remediation)
		}
	}
	fmt.Fprintf(w, "%d failed, %d warned.\n", r.Failed, r.Warned)
}
