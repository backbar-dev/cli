package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// Step is one script backbar handed over to, and what it did.
type Step struct {
	Name       string   `json:"name"`
	Command    []string `json:"command"`
	Status     string   `json:"status"` // passed, failed, pending or skipped
	ExitCode   int      `json:"exit_code"`
	DurationMS int64    `json:"duration_ms"`
	Output     []string `json:"output_tail"`
	Note       string   `json:"note"`
}

// InitResult is the output of backbar init.
type InitResult struct {
	Starters  []Starter       `json:"starters"`
	Checklist *SetupChecklist `json:"checklist"`
	Repo      repo.Info       `json:"repo"`
	Action    string          `json:"action"` // none, handed_over or needs_person
	Step      *Step           `json:"step"`
	Next      []string        `json:"next"`
}

const blockSetupRecovery = "If setup stopped during make check, fix the reported problem and run bash scripts/init.sh from the site root. For an earlier failure, review the unfinished changes first."

// Gas removes init.sh after generating the app, just before its final
// vet and test commands. The full CI target can require committed files.
func setupCheck(info repo.Info) string {
	if info.Kind == repo.App && !exists(info.Root, "scripts", "init.sh") && makeTargets(info.Root)["test"] {
		return "make test"
	}
	return "backbar check"
}

func initCmd(a *app) *cobra.Command {
	var plan, checklist bool
	cmd := &cobra.Command{
		Use:   "init [--plan] [--checklist | -- script flags]",
		Short: "Detect the repository's kind and hand over to its own setup script",
		Long: "init works out whether it stands in a server repo, an app, a static site or an empty\n" +
			"directory, and hands over to that repository's own setup script without reimplementing it:\n" +
			"an app's or a site's scripts/init.sh (always with --yes, so it never asks a question), or a\n" +
			"server repo's setup.sh, which only checks and reports the next step. Flags after -- go to\n" +
			"the script. Use --plan before -- to preview the arguments without running it.\nExample: backbar init --plan --json",
		RunE: func(c *cobra.Command, args []string) error {
			res, e := runInit(c.Context(), a.dir, args, plan, checklist)
			emit(a, "init", res, e, func(w io.Writer) { printInit(w, res) })
			return done(a)
		},
	}
	cmd.Flags().BoolVar(&checklist, "checklist", false, "Read the server setup checklist as structured steps without running any suggested action")
	cmd.Flags().BoolVar(&plan, "plan", false, "Show the setup arguments without running the script or validating its inputs")
	return cmd
}

func runStep(ctx context.Context, root, name string, env []string, timeout time.Duration, argv ...string) Step {
	r := runx.Run(ctx, runx.Opts{Dir: root, Env: env, Timeout: timeout}, argv[0], argv[1:]...)
	s := Step{Name: name, Command: argv, ExitCode: r.ExitCode, DurationMS: r.Duration.Milliseconds(), Output: r.Tail(30)}
	switch {
	case r.StartErr != nil:
		s.Status, s.Note = "failed", r.StartErr.Error()
	case r.ExitCode == 0:
		s.Status = "passed"
	default:
		s.Status = "failed"
	}
	return s
}

// setupGuidance suggests questions. Only the checkout's script decides
// which values are required, inferred or valid for that version.
func setupGuidance(kind repo.Kind) []string {
	var questions []string
	switch kind {
	case repo.App:
		questions = []string{
			"What should people call the app (--title), and which organisation runs it (--organisation)?",
			"What is the most sensitive information the app will hold (--data-class), and which time zone should dates use (--time-zone)?",
			"Who should people contact (--contact and --contact-email)? Confirm what can appear in the project.",
			"Review the app name, module and design (--name, --module, --pack). For a local trial, check whether scripts/init.sh supports --offline. For GitHub, confirm the owner, repository and reviewer (--owner, --repo, --codeowner).",
		}
	case repo.Static:
		questions = []string{
			"What should readers call the site (--title), and where should it appear (--domain and --host)?",
			"Who may read the site (--access), and do editors need the browser editor (--cms)?",
			"Check the site name on the server (--slug), GitHub owner, repository and reviewer (--owner, --repo, --codeowner).",
		}
	default:
		return []string{"Review the arguments, then omit --plan to run setup."}
	}
	return append(questions, "Check scripts/init.sh for this version's defaults. Pass the answers after -- and preview them again before removing --plan. The script runs with --yes and will not ask questions.")
}

func runInit(ctx context.Context, dir string, passthrough []string, plan, checklist bool) (InitResult, *errs.Error) {
	res := InitResult{Starters: []Starter{}, Action: "none", Next: []string{}}
	info, e := detectForHandoff(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	if checklist && (info.Kind != repo.Server || len(passthrough) != 0) {
		return res, errs.New(errs.Usage, "Use backbar init --checklist in a server repository without script arguments.", "--checklist requires a server repository and takes no script arguments")
	}
	for _, p := range passthrough {
		if p == "--force" {
			return res, errs.New(errs.Usage, "backbar has no --force, and passes none to a script.", "--force is not accepted")
		}
	}

	// Keep the preview and execution on the same path through script selection.
	preview := func(argv []string) (InitResult, *errs.Error) {
		res.Step = &Step{Name: filepath.Base(argv[1]), Command: argv, Status: "skipped", Output: []string{}, Note: "Preview only. No script ran."}
		res.Next = setupGuidance(info.Kind)
		return res, nil
	}

	switch info.Kind {
	case repo.Empty:
		res.Action = "needs_person"
		res.Starters = starters
		res.Next = startingSteps()
		return res, errs.New(errs.EmptyRepo, "For a new project, the owner chooses the template and creates the repository. For an existing image, see backbar guide empty.", "this folder is empty")

	case repo.App, repo.Static:
		if info.Initialised {
			res.Next = []string{"No setup script ran. Run " + setupCheck(info) + " to verify the project."}
			if info.Kind == repo.Static && exists(info.Root, "scripts", "init.sh") {
				res.Next = []string{"No setup script ran.", blockSetupRecovery}
			}
			return res, nil
		}
		if !exists(info.Root, "scripts", "init.sh") {
			return res, errs.New(errs.InitHandoffMissing, "Update the copy from its template, or ask the owner.", "scripts/init.sh is missing")
		}
		argv := append([]string{"bash", "scripts/init.sh", "--yes"}, passthrough...)
		if plan {
			return preview(argv)
		}
		s := runStep(ctx, info.Root, "init.sh", nil, 20*time.Minute, argv...)
		res.Step, res.Action = &s, "handed_over"
		// The script can change the template name even if a later check fails.
		if after, err := repo.Detect(ctx, info.Root); err == nil && after.Kind == info.Kind {
			res.Repo = after
		}
		if s.Status != "passed" {
			hint := "Review the failed step and local changes before retrying setup."
			if res.Repo.Initialised {
				res.Next = []string{"Setup stopped after the manifest changed. Running backbar init again here will skip setup."}
				hint = "Keep this copy and review the failed step. Fix the cause and run " + setupCheck(res.Repo) + ", or retry setup in a fresh copy of the template."
				if res.Repo.Kind == repo.Static && exists(res.Repo.Root, "scripts", "init.sh") {
					hint = blockSetupRecovery
				}
			}
			return res, errs.New(errs.InitFailed, hint, "scripts/init.sh exited %d", s.ExitCode)
		}
		commit := "A person signs and pushes the first commit."
		if info.Kind == repo.App {
			commit = "Keep offline trials on this computer. For a GitHub project, a person signs and pushes the first commit."
		}
		res.Next = []string{"Review the changes with git status, then run backbar check.", commit}
		return res, nil

	case repo.Server:
		script := ""
		for _, p := range []string{"scaffold/scripts/server/setup.sh", "scripts/setup.sh"} {
			if exists(info.Root, p) {
				script = p
				break
			}
		}
		if script == "" {
			return res, errs.New(errs.InitHandoffMissing,
				"The scaffold this server is pinned to predates setup.sh. Bumping the scaffold is the owner's decision.",
				"neither scaffold/scripts/server/setup.sh nor scripts/setup.sh exists")
		}
		if checklist {
			passthrough = []string{"--json"}
		}
		argv := append([]string{"bash", script}, passthrough...)
		if plan {
			return preview(argv)
		}
		if checklist {
			return runChecklist(ctx, res, argv)
		}
		s := runStep(ctx, info.Root, "setup.sh", []string{"SERVER_ROOT=" + info.Root}, 10*time.Minute, argv...)
		res.Step, res.Action = &s, "handed_over"
		switch s.ExitCode {
		case 0:
			res.Next = []string{"Every setup step is done. The next step, scripts/provision.sh, is run by a person."}
			return res, nil
		case 3:
			s.Status = "pending"
			res.Step, res.Action = &s, "needs_person"
			res.Next = []string{"setup.sh names the next step in output_tail. A step marked for a person is theirs to do; stop and ask."}
			return res, errs.New(errs.InitPending, "Read output_tail for the next step.", "setup.sh reports a pending step")
		default:
			return res, serverSetupError(ctx, res, false)
		}
	}
	return res, errs.New(errs.WrongRepoKind,
		"Run backbar init in a server repository, Gas app, Block site or empty directory. "+otherAppHint,
		"backbar init cannot select a setup script for %s", tilde(info.Root))
}

// Theatre's top-level setup.sh can exist in a clone without its scaffold.
// Diagnose a failed handoff only. Older servers can have their own script.
func serverSetupError(ctx context.Context, res InitResult, checklist bool) *errs.Error {
	code := res.Step.ExitCode
	if code == 127 && res.Step.Command[1] == "scripts/setup.sh" {
		root := res.Repo.Root
		if files, err := os.ReadDir(filepath.Join(root, "scaffold")); err == nil && len(files) == 0 {
			entry, ok := git(ctx, root, "ls-tree", "HEAD", "--", "scaffold")
			if ok && strings.HasPrefix(entry, "160000 commit ") {
				return errs.New(errs.InitFailed,
					"From the server repository root, run git submodule update --init --checkout -- scaffold and repeat the setup command.",
					"setup.sh exited %d with the scaffold submodule empty", code)
			}
		}
	}
	if checklist {
		return errs.New(errs.InitFailed, "Run backbar init for the plain checklist and check the scaffold version.", "setup.sh returned no consistent schema 1 checklist (exit %d)", code)
	}
	return errs.New(errs.InitFailed, "Read output_tail for the cause.", "setup.sh exited %d", code)
}

func printInit(w io.Writer, r InitResult) {
	if len(r.Starters) > 0 {
		fmt.Fprintln(w, strings.Join(r.Next, "\n\n"))
		return
	}
	fmt.Fprintf(w, "Repository: %s (%s), action: %s\n", tilde(r.Repo.Root), r.Repo.Kind, r.Action)
	if r.Step != nil && r.Step.Status == "skipped" {
		args, _ := json.Marshal(r.Step.Command)
		fmt.Fprintf(w, "Planned arguments (no script ran): %s\n", args)
	} else if r.Step != nil {
		fmt.Fprintf(w, "Ran: %s (exit %d)\n", strings.Join(r.Step.Command, " "), r.Step.ExitCode)
		for _, l := range r.Step.Output {
			fmt.Fprintf(w, "  | %s\n", l)
		}
	}
	if r.Checklist != nil {
		for _, item := range r.Checklist.Steps {
			fmt.Fprintf(w, "  [%s] %s\n", item.State, item.Title)
			for _, missing := range item.Missing {
				fmt.Fprintf(w, "    %s\n", missing)
			}
			if item.Why != nil {
				fmt.Fprintf(w, "    %s\n", *item.Why)
			}
		}
	}
	if r.Step != nil && r.Step.Status == "skipped" && (r.Repo.Kind == repo.App || r.Repo.Kind == repo.Static) {
		fmt.Fprintln(w, "\nBefore you run setup")
		for _, line := range r.Next {
			fmt.Fprintln(w, "  •", line)
		}
		return
	}
	for _, n := range r.Next {
		fmt.Fprintf(w, "Next: %s\n", n)
	}
}
