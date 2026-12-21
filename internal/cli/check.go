package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/localfile"
	"github.com/backbar-dev/cli/internal/repo"
)

// CheckResult is the output of backbar check.
type CheckResult struct {
	Repo   repo.Info `json:"repo"`
	Steps  []Step    `json:"steps"`
	Passed bool      `json:"passed"`
}

func checkCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Run the repository's own checks, including server files, inventory, routes and declared copies",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			res, e := runCheck(c.Context(), a.dir)
			emit(a, "check", res, e, func(w io.Writer) { printSteps(w, res) })
			return done(a)
		},
	}
}

var makeTarget = regexp.MustCompile(`^([A-Za-z0-9_.-]+(?:[ \t]+[A-Za-z0-9_.-]+)*)\s*:+([^:=]|$)`)

// makeTargets lists the targets a Makefile defines at the start of a line.
func makeTargets(root string) map[string]bool {
	out := map[string]bool{}
	f, err := localfile.Open(filepath.Join(root, "Makefile"))
	if err != nil {
		return out
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if m := makeTarget.FindStringSubmatch(s.Text()); m != nil {
			for _, name := range strings.Fields(m[1]) {
				out[name] = true
			}
		}
	}
	return out
}

// checkTargets keeps context and check in agreement about which rules run.
func checkTargets(kind repo.Kind, targets map[string]bool) []string {
	candidates := []string{"test", "lint", "check-generated"}
	if kind == repo.Static {
		candidates = []string{"check"}
	} else if targets["ci"] {
		return []string{"ci"}
	}
	var selected []string
	for _, name := range candidates {
		if targets[name] {
			selected = append(selected, name)
		}
	}
	return selected
}

type plannedStep struct {
	name string
	argv []string
	skip string
}

// serverSteps are the checks a server repo's CI runs, from the scaffold
// submodule itself as CI does (scaffold docs/14), never through the shims.
func serverSteps(root string) []plannedStep {
	pick := func(paths ...string) string {
		for _, p := range paths {
			if exists(root, p) {
				return p
			}
		}
		return ""
	}
	var steps []plannedStep
	for _, c := range []struct{ name, script, why string }{
		{"server-files", "check-server-files.sh", "the scaffold has no check-server-files.sh"},
		{"inventory", "check-inventory.sh", "this scaffold predates check-inventory.sh (the tracked inventory check)"},
		{"caddy-routes", "check-generated-sync.sh", "the scaffold has no check-generated-sync.sh"},
	} {
		p := pick("scaffold/scripts/server/"+c.script, "scaffold/scripts/"+c.script)
		if p == "" {
			steps = append(steps, plannedStep{name: c.name, skip: c.why})
			continue
		}
		steps = append(steps, plannedStep{name: c.name, argv: []string{"bash", p}})
	}
	// The v1 renderer already checks each declaration against the decisions
	// before comparing the generated files. A missing renderer must fail a
	// declared copy. Older servers without declarations keep their checks.
	const renderer = "scaffold/scripts/server/render-backbar-compose.py"
	if copies, _ := fs.Glob(os.DirFS(root), "apps/*/"+repo.AppManifest); len(copies) != 0 {
		steps = append(steps, plannedStep{name: "app-copies", argv: []string{"python3", "-B", renderer, "--check"}})
	}
	return steps
}

func runCheck(ctx context.Context, dir string) (CheckResult, *errs.Error) {
	res := CheckResult{Steps: []Step{}}
	info, e := detectForHandoff(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	var planned []plannedStep
	var env []string
	switch info.Kind {
	case repo.Server:
		planned = serverSteps(info.Root)
		env = []string{"SERVER_ROOT=" + info.Root}
	case repo.App, repo.Static:
		for _, target := range checkTargets(info.Kind, makeTargets(info.Root)) {
			planned = append(planned, plannedStep{name: "make " + target, argv: []string{"make", target}})
		}
	default:
		return res, errs.New(errs.WrongRepoKind,
			"Run backbar check in a server repository, Gas app or Block site. "+otherAppHint,
			"backbar check cannot select checks for %s", tilde(info.Root))
	}
	if len(planned) == 0 {
		hint := "For a Gas app, check the Makefile for ci, test, lint or check-generated."
		if info.Kind == repo.Static {
			hint = "For a Block site, look for the check target in the site's Makefile."
		} else if info.Manifest == repo.AppManifest {
			hint += " " + otherAppHint
		}
		return res, errs.New(errs.WrongRepoKind, hint, "no supported Makefile checks found")
	}
	ran := 0
	for _, p := range planned {
		if p.skip != "" {
			res.Steps = append(res.Steps, Step{Name: p.name, Command: []string{}, Status: "skipped", ExitCode: 0, Output: []string{}, Note: p.skip})
			continue
		}
		s := runStep(ctx, info.Root, p.name, env, 30*time.Minute, p.argv...)
		ran++
		res.Steps = append(res.Steps, s)
	}
	if ran == 0 {
		return res, errs.New(errs.ChecksFailed, "Check that the scaffold submodule is present and includes the check scripts listed above.", "no server checks ran")
	}
	res.Passed = countStatus(res.Steps, "passed") == ran
	if !res.Passed {
		return res, errs.New(errs.ChecksFailed, "Read each failed step's output_tail, fix the cause and run backbar check again.", "%d of %d check(s) failed", countStatus(res.Steps, "failed"), ran)
	}
	return res, nil
}

func countStatus(steps []Step, st string) int {
	n := 0
	for _, s := range steps {
		if s.Status == st {
			n++
		}
	}
	return n
}

func printSteps(w io.Writer, r CheckResult) {
	fmt.Fprintf(w, "Repository: %s (%s)\n", tilde(r.Repo.Root), r.Repo.Kind)
	for _, s := range r.Steps {
		fmt.Fprintf(w, "  %-7s %-16s %s\n", strings.ToUpper(s.Status), s.Name, strings.Join(s.Command, " "))
		if s.Note != "" {
			fmt.Fprintf(w, "          %s\n", s.Note)
		}
		if s.Status == "failed" {
			for _, l := range s.Output {
				fmt.Fprintf(w, "          | %s\n", l)
			}
		}
	}
}
