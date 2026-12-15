package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/runx"
)

// SetupChecklist follows Machine's setup.sh schema 1. Suggested commands
// are descriptions only. This command never executes them.
type SetupChecklist struct {
	Schema   int         `json:"schema"`
	Repo     string      `json:"repo"`
	Complete bool        `json:"complete"`
	Pending  int         `json:"pending"`
	Next     *string     `json:"next"`
	Steps    []SetupItem `json:"steps"`
	Then     []string    `json:"then"`
}

type SetupItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Human       bool     `json:"human"`
	Why         *string  `json:"why"`
	Missing     []string `json:"missing"`
	Remediation struct {
		Command *string `json:"command"`
		Doc     string  `json:"doc"`
	} `json:"remediation"`
}

// Validate the pending count and actor against the first unfinished item
// before telling a caller who can take the next step.
func (c *SetupChecklist) valid(exit int) bool {
	if c.Schema != 1 || len(c.Steps) == 0 || c.Then == nil || c.Repo == "" {
		return false
	}
	seen := map[string]bool{}
	pending := 0
	for _, item := range c.Steps {
		if item.ID == "" || seen[item.ID] || item.Title == "" || item.Missing == nil {
			return false
		}
		seen[item.ID] = true
		if item.Human != (item.State == "blocked-on-human") {
			return false
		}
		if item.State == "done" {
			continue
		}
		if item.State != "todo" && item.State != "blocked-on-human" {
			return false
		}
		if pending == 0 && (c.Next == nil || *c.Next != item.ID) {
			return false
		}
		pending++
	}
	if c.Pending != pending {
		return false
	}
	if pending == 0 {
		return exit == 0 && c.Complete && c.Next == nil
	}
	return exit == 3 && !c.Complete
}

func runChecklist(ctx context.Context, res InitResult, argv []string) (InitResult, *errs.Error) {
	var stdout bytes.Buffer
	root := res.Repo.Root
	r := runx.Run(ctx, runx.Opts{Dir: root, Env: []string{"SERVER_ROOT=" + root}, Timeout: 10 * time.Minute, Stdout: &stdout}, argv[0], argv[1:]...)
	step := &Step{Name: "setup.sh", Command: argv, ExitCode: r.ExitCode, DurationMS: r.Duration.Milliseconds(), Status: "failed", Output: []string{}}
	res.Step, res.Action = step, "handed_over"
	var checklist SetupChecklist
	if json.Unmarshal(stdout.Bytes(), &checklist) != nil || !checklist.valid(r.ExitCode) {
		return res, errs.New(errs.InitFailed, "Run backbar init for the plain checklist and check the scaffold version.", "setup.sh returned no consistent schema 1 checklist (exit %d)", r.ExitCode)
	}
	res.Checklist = &checklist
	if checklist.Complete {
		step.Status = "passed"
		res.Next = []string{"Setup checks passed. Provisioning remains with the owner."}
		return res, nil
	}
	step.Status = "pending"
	for _, item := range checklist.Steps {
		if item.ID != *checklist.Next {
			continue
		}
		res.Next = []string{item.Title}
		if item.Human {
			res.Action = "needs_person"
			return res, errs.New(errs.InitPending, "Leave the next step to the owner.", "setup.sh marks the next step for a person")
		}
		break
	}
	return res, errs.New(errs.InitTodo, "Read the next checklist item and its documentation.", "setup.sh reports a pending task")
}
