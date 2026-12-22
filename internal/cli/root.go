// Package cli holds backbar's commands.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
)

// Version is set at link time.
var Version = "dev"

// Envelope is every command's JSON output.
type Envelope[T any] struct {
	SchemaVersion  int         `json:"schema_version"`
	Command        string      `json:"command"`
	BackbarVersion string      `json:"backbar_version"`
	OK             bool        `json:"ok"`
	Result         T           `json:"result"`
	Error          *errs.Error `json:"error"`
}

// spec records what the catalogue says about one command.
type spec struct {
	path          string
	schemaVersion int
	result        any // the zero value of the command's result type
	readsRemote   bool
	runsScripts   bool
	writes        string
}

// specs lists every command with output. The order is the catalogue's order.
var specs = []spec{
	{path: "find", schemaVersion: 1, result: FindResult{}, writes: "nothing"},
	{path: "guide", schemaVersion: 1, result: GuideResult{}, writes: "nothing"},
	{path: "context", schemaVersion: 1, result: ContextResult{}, readsRemote: false, writes: "nothing"},
	{path: "doctor", schemaVersion: 1, result: DoctorResult{}, readsRemote: true, writes: "nothing"},
	{path: "init", schemaVersion: 1, result: InitResult{}, runsScripts: true, writes: "the repository's own setup script writes inside the repository; backbar writes nothing"},
	{path: "declare", schemaVersion: 1, result: DeclareResult{}, readsRemote: false, writes: "nothing"},
	{path: "lint", schemaVersion: 1, result: LintResult{}, writes: "nothing"},
	{path: "check", schemaVersion: 1, result: CheckResult{}, runsScripts: true, writes: "only what the repository's own checks write (an app's check-generated regenerates files)"},
	{path: "status", schemaVersion: 1, result: StatusResult{}, readsRemote: true, writes: "nothing"},
	{path: "deploy wait", schemaVersion: 1, result: WaitResult{}, readsRemote: true, writes: "nothing"},
	{path: "repo health", schemaVersion: 1, result: HealthResult{}, readsRemote: true},
	{path: "repo protect", schemaVersion: 1, result: RepoProtectResult{}, readsRemote: true, writes: "the Git host's repository settings and its \"Backbar main\" ruleset (nothing with --dry-run)"},
	{path: "schema commands", schemaVersion: 1, result: Catalogue{}, writes: "nothing"},
	{path: "schema output", schemaVersion: 1, result: OutputSchema{}, writes: "nothing"},
	{path: "version", schemaVersion: 1, result: VersionResult{}, writes: "nothing"},
}

func specFor(path string) (spec, bool) {
	for _, s := range specs {
		if s.path == path {
			return s, true
		}
	}
	return spec{}, false
}

// app is the state shared by one invocation.
type app struct {
	json    bool
	dir     string
	out     io.Writer
	errw    io.Writer
	exit    int
	emitted bool
}

// emit prints a command's result, as JSON or as text, and records the exit
// code. text may be nil.
func emit[T any](a *app, path string, result T, e *errs.Error, text func(io.Writer)) {
	s, ok := specFor(path)
	if !ok {
		s.schemaVersion = 1
	}
	a.emitted = true
	if e != nil {
		a.exit = e.ExitCode
	}
	if a.json {
		env := Envelope[T]{SchemaVersion: s.schemaVersion, Command: path, BackbarVersion: Version, OK: e == nil, Result: result, Error: e}
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if enc.Encode(env) == nil {
			_, _ = io.WriteString(a.out, escapeJSONControls(buf.String()))
		}
		return
	}
	if text != nil {
		text(a.out)
	}
	if e != nil {
		fmt.Fprintf(a.errw, "\n%s: %s\n", e.Code, e.Message)
		if e.Remediation != "" {
			fmt.Fprintf(a.errw, "%s\n", e.Remediation)
		}
		if e.HumanApprovalRequired {
			fmt.Fprintln(a.errw, "This needs a person: stop and ask the owner.")
		}
	}
}

// encoding/json leaves DEL, C1 and bidi controls literal. Escape them after
// encoding so JSON readers recover the original strings, including map keys.
func escapeJSONControls(s string) string {
	var out strings.Builder
	start := 0
	for i, r := range s {
		if r < 0x7f || (r > 0x9f && !unicode.Is(unicode.Bidi_Control, r)) {
			continue
		}
		out.WriteString(s[start:i])
		fmt.Fprintf(&out, `\u%04x`, r)
		start = i + utf8.RuneLen(r)
	}
	if start == 0 {
		return s
	}
	out.WriteString(s[start:])
	return out.String()
}

// NewRoot builds the command tree.
func NewRoot(out, errw io.Writer) (*cobra.Command, *app) {
	a := &app{out: out, errw: errw, dir: "."}
	root := &cobra.Command{
		Use:   "backbar",
		Short: "The Induction CLI: an agent-first interface to Backbar's servers, apps and sites",
		Long: "backbar wraps the scripts each Backbar repository already carries and gives them a\n" +
			"stable interface for coding agents. Start with 'backbar guide'.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print the result as JSON with a schema_version")
	root.PersistentFlags().StringVar(&a.dir, "dir", ".", "the repository to work in")
	root.SetOut(out)
	root.SetErr(errw)
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return errs.New(errs.Usage, "Run 'backbar "+c.Name()+" --help' for the flags.", "%v", err)
	})
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(findCmd(a), guideCmd(a), contextCmd(a), doctorCmd(a), initCmd(a), declareCmd(a), lintCmd(a), checkCmd(a), statusCmd(a), deployCmd(a), repoCmd(a), schemaCmd(a, root), versionCmd(a))
	return root, a
}

// Main runs backbar and returns the process exit code.
func Main(args []string, out, errw io.Writer) int {
	root, a := NewRoot(out, errw)
	root.SetArgs(args)
	err := root.Execute()
	if err != nil && !a.emitted {
		e := errs.From(err)
		if e.Code == errs.Internal && looksLikeUsage(err) {
			e = errs.New(errs.Usage, "Run 'backbar --help' for the commands.", "%v", err)
		}
		// A usage error found before any command ran: report it in the form asked for.
		for _, x := range args {
			if x == "--" {
				break
			}
			if x == "--json" || x == "--json=true" {
				a.json = true
			}
		}
		emit[any](a, "backbar", nil, e, nil)
	}
	return a.exit
}

func looksLikeUsage(err error) bool {
	m := err.Error()
	return strings.Contains(m, "unknown command") || strings.Contains(m, "accepts") ||
		strings.Contains(m, "arg(s)") || strings.Contains(m, "unknown flag") || strings.Contains(m, "unknown shorthand")
}

// emittedError is what a command's RunE returns after it has emitted its own
// output with a non-zero exit code.
type emittedError struct{}

func (emittedError) Error() string { return "emitted" }

func done(a *app) error {
	if a.exit != 0 {
		return emittedError{}
	}
	return nil
}

// Run is the entry point used by main.
func Run() {
	os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
}
