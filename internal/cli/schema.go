package cli

import (
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/shape"
)

// Flag describes one flag in the catalogue.
type Flag struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default string `json:"default"`
	Usage   string `json:"usage"`
}

// CommandSpec describes one command in the catalogue.
type CommandSpec struct {
	Name            string `json:"name"`
	Usage           string `json:"usage"`
	Summary         string `json:"summary"`
	SchemaVersion   int    `json:"schema_version"`
	ReadsServer     bool   `json:"reads_server"`
	RunsRepoScripts bool   `json:"runs_repo_scripts"`
	Writes          string `json:"writes"`
	Flags           []Flag `json:"flags"`
	Interactive     bool   `json:"interactive"`
}

// Catalogue is the output of backbar schema commands.
type Catalogue struct {
	CatalogueVersion int               `json:"catalogue_version"`
	GlobalFlags      []Flag            `json:"global_flags"`
	Commands         []CommandSpec     `json:"commands"`
	ErrorCodes       []errs.Spec       `json:"error_codes"`
	ExitCodes        map[string]string `json:"exit_codes"`
}

// OutputSchema is the output of backbar schema output.
type OutputSchema struct {
	Command       string        `json:"command"`
	SchemaVersion int           `json:"schema_version"`
	Fields        []shape.Field `json:"fields"`
}

// VersionResult is the output of backbar version.
type VersionResult struct {
	Version   string `json:"version"`
	GoVersion string `json:"go_version"`
	Platform  string `json:"platform"`
}

func flagsOf(fs *pflag.FlagSet) []Flag {
	out := []Flag{}
	fs.VisitAll(func(f *pflag.Flag) {
		out = append(out, Flag{Name: f.Name, Type: f.Value.Type(), Default: f.DefValue, Usage: f.Usage})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// BuildCatalogue walks the command tree.
func BuildCatalogue(root *cobra.Command) Catalogue {
	cat := Catalogue{
		CatalogueVersion: 1,
		GlobalFlags:      flagsOf(root.PersistentFlags()),
		Commands:         []CommandSpec{},
		ErrorCodes:       errs.Catalogue(),
		ExitCodes: map[string]string{
			"0": "success",
			"1": "a check, the doctor, init or a deploy found something to fix",
			"2": "usage: the command, its flags or the repository kind are wrong",
			"3": "pending: waiting on a person or on a deploy",
			"4": "transient: the network, the server or a timeout; try again later",
			"5": "internal, or a prerequisite is missing",
		},
	}
	for _, s := range specs {
		c, _, err := root.Find(strings.Fields(s.path))
		if err != nil || c == root {
			continue
		}
		cat.Commands = append(cat.Commands, CommandSpec{
			Name: s.path, Usage: c.UseLine(), Summary: c.Short, SchemaVersion: s.schemaVersion,
			ReadsServer: s.readsRemote, RunsRepoScripts: s.runsScripts, Writes: s.writes,
			Flags: flagsOf(c.LocalNonPersistentFlags()), Interactive: false,
		})
	}
	return cat
}

// OutputShape is the shape of a command's whole JSON envelope.
func OutputShape(path string) ([]shape.Field, bool) {
	switch path {
	case "find":
		return shape.Of(Envelope[FindResult]{}), true
	case "guide":
		return shape.Of(Envelope[GuideResult]{}), true
	case "context":
		return shape.Of(Envelope[ContextResult]{}), true
	case "doctor":
		return shape.Of(Envelope[DoctorResult]{}), true
	case "init":
		return shape.Of(Envelope[InitResult]{}), true
	case "declare":
		return shape.Of(Envelope[DeclareResult]{}), true
	case "lint":
		return shape.Of(Envelope[LintResult]{}), true
	case "check":
		return shape.Of(Envelope[CheckResult]{}), true
	case "repo health":
		return shape.Of(Envelope[HealthResult]{}), true
	case "repo protect":
		return shape.Of(Envelope[RepoProtectResult]{}), true
	case "status":
		return shape.Of(Envelope[StatusResult]{}), true
	case "deploy wait":
		return shape.Of(Envelope[WaitResult]{}), true
	case "schema commands":
		return shape.Of(Envelope[Catalogue]{}), true
	case "schema output":
		return shape.Of(Envelope[OutputSchema]{}), true
	case "version":
		return shape.Of(Envelope[VersionResult]{}), true
	}
	return nil, false
}

func schemaCmd(a *app, root *cobra.Command) *cobra.Command {
	s := &cobra.Command{Use: "schema", Short: "Machine-readable descriptions of backbar itself"}
	s.AddCommand(&cobra.Command{
		Use:   "commands",
		Short: "The command catalogue: commands, flags, output schema versions, error and exit codes",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			cat := BuildCatalogue(root)
			emit(a, "schema commands", cat, nil, func(w io.Writer) {
				for _, c := range cat.Commands {
					fmt.Fprintf(w, "%-16s v%d  %s\n", c.Name, c.SchemaVersion, c.Summary)
				}
			})
			return done(a)
		},
	})
	s.AddCommand(&cobra.Command{
		Use:   "output <command>",
		Short: "The JSON fields a command prints, with their types",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			path := strings.Join(args, " ")
			fields, ok := OutputShape(path)
			sp, _ := specFor(path)
			res := OutputSchema{Command: path, SchemaVersion: sp.schemaVersion, Fields: fields}
			if !ok {
				res.Fields = []shape.Field{}
				emit(a, "schema output", res, errs.New(errs.Usage, "Run backbar schema commands for the names.", "no command %q", path), nil)
				return done(a)
			}
			emit(a, "schema output", res, nil, func(w io.Writer) {
				for _, f := range fields {
					fmt.Fprintf(w, "%-50s %s\n", f.Path, f.Type)
				}
			})
			return done(a)
		},
	})
	return s
}

func versionCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print backbar's version",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			v := VersionResult{Version: Version, GoVersion: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH}
			emit(a, "version", v, nil, func(w io.Writer) { fmt.Fprintf(w, "backbar %s (%s, %s)\n", v.Version, v.GoVersion, v.Platform) })
			return done(a)
		},
	}
}
