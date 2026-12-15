package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	Repo   repo.Info `json:"repo"`
	Action string    `json:"action"` // none, handed_over or needs_person
	Step   *Step     `json:"step"`
	Next   []string  `json:"next"`
}

func initCmd(a *app) *cobra.Command {
	var plan bool
	cmd := &cobra.Command{
		Use:   "init [--plan] [-- script flags]",
		Short: "Detect the repository's kind and hand over to its own setup script",
		Long: "init works out whether it stands in a server repo, an app, a static site or an empty\n" +
			"directory, and hands over to that repository's own setup script without reimplementing it:\n" +
			"an app's or a site's scripts/init.sh (always with --yes, so it never asks a question), or a\n" +
			"server repo's setup.sh, which only checks and reports the next step. Flags after -- go to\n" +
			"the script. Use --plan before -- to preview the arguments without running it.\nExample: backbar init -- --name rota --title Rota --data-class none",
		RunE: func(c *cobra.Command, args []string) error {
			res, e := runInit(c.Context(), a.dir, args, plan)
			emit(a, "init", res, e, func(w io.Writer) { printInit(w, res) })
			return done(a)
		},
	}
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

func runInit(ctx context.Context, dir string, passthrough []string, plan bool) (InitResult, *errs.Error) {
	res := InitResult{Action: "none", Next: []string{}}
	info, e := detect(ctx, dir)
	if e != nil {
		return res, e
	}
	res.Repo = info
	for _, p := range passthrough {
		if p == "--force" {
			return res, errs.New(errs.Usage, "backbar has no --force, and passes none to a script.", "--force is not accepted")
		}
	}

	// Keep the preview and execution on the same path through script selection.
	preview := func(argv []string) (InitResult, *errs.Error) {
		res.Step = &Step{Name: filepath.Base(argv[1]), Command: argv, Status: "skipped", Output: []string{}, Note: "Preview only. No script ran."}
		res.Next = []string{"Review the arguments, then omit --plan to run setup."}
		return res, nil
	}

	switch info.Kind {
	case repo.Empty:
		res.Action = "needs_person"
		res.Next = []string{
			"A person chooses the template and creates the repository from it on GitHub: the app template for a Go app, the static site template for a site, or the server template for a new server.",
			"Once the repository exists, clone it here and run backbar init again.",
		}
		return res, errs.New(errs.EmptyRepo, "Ask the owner which template to start from; creating a repository is their decision.", "the directory is empty, so there is nothing to hand over to yet")

	case repo.App, repo.Static:
		if info.Initialised {
			res.Next = []string{"The repository has already been set up. Run backbar check."}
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
		if s.Status != "passed" {
			return res, errs.New(errs.InitFailed, "Read output_tail, fix the flags or the cause, and run backbar init again.", "scripts/init.sh exited %d", s.ExitCode)
		}
		res.Next = []string{"Review the changes with git status, then run backbar check.", "A person signs and pushes the first commit."}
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
		argv := append([]string{"bash", script}, passthrough...)
		if plan {
			return preview(argv)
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
			return res, errs.New(errs.InitFailed, "Read output_tail for the cause.", "setup.sh exited %d", s.ExitCode)
		}
	}
	return res, errs.New(errs.WrongRepoKind, "Run backbar init in a server repo, an app, a static site or an empty directory.",
		"%s is not a kind of repository backbar knows", tilde(info.Root))
}

func printInit(w io.Writer, r InitResult) {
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
	for _, n := range r.Next {
		fmt.Fprintf(w, "Next: %s\n", n)
	}
}
