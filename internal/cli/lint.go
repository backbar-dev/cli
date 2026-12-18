package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/backbar-dev/circuit/backbar/declaration"
	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/spf13/cobra"
)

type LintResult struct {
	Draft  bool   `json:"draft"`
	File   string `json:"file"`
	Passed bool   `json:"passed"`
}

func lintCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use: "lint", Short: "Check backbar.yaml against the draft app schema offline", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			const file = repo.AppManifest
			_, err := lintFile(filepath.Join(a.dir, file))
			var finding *errs.Error
			if err != nil {
				finding = errs.New(errs.ChecksFailed, "Check backbar.yaml in the app directory and run backbar lint again.", "%v", err)
			}
			emit(a, "lint", LintResult{File: file, Passed: err == nil, Draft: true}, finding, func(w io.Writer) {
				if err == nil {
					fmt.Fprintln(w, "backbar.yaml passes the offline draft checks.")
				}
			})
			return done(a)
		},
	}
}

func lintFile(path string) (map[string]any, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return lintManifest(f)
}

func lintManifest(f *os.File) (map[string]any, error) {
	// Never validate one declaration when another tool could build the other.
	if _, err := os.Stat(filepath.Join(filepath.Dir(f.Name()), "app.yaml")); err == nil {
		// Keep Circuit's ErrTwoDeclarations text without linking its server packages.
		return nil, errors.New("the app's root holds both backbar.yaml and app.yaml, and an app is declared by one file: remove app.yaml, because backbar.yaml replaces it")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	// Keep one byte beyond the limit so Circuit can report an oversized file.
	data, err := io.ReadAll(io.LimitReader(f, declaration.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	// An app can declare a third-party product. Only the server has the
	// decisions needed to judge its grants.
	report := declaration.CheckFile(data)
	for i, p := range report.Problems {
		report.Problems[i].Message = lintMessage(p, report.Declaration)
	}
	if err := report.Err(); err != nil {
		return nil, err
	}
	return report.Declaration, nil
}

// Preserve the CLI's existing field hints. Circuit owns the verdict and
// supplies every new diagnostic. If a message changes, keep it intact.
func lintMessage(p declaration.Problem, doc map[string]any) string {
	msg := p.Message
	if p.Stage == declaration.StageSchema {
		// The CLI points to the field with a JSON pointer.
		if loc, ok := strings.CutPrefix(msg, "backbar.yaml: $."); ok {
			if field, text, ok := strings.Cut(loc, ": "); ok && !strings.ContainsAny(field, " /~") {
				// An environment key can contain path or message separators.
				// In that case a JSON pointer would name a different field.
				if _, key, variable := strings.Cut(field, ".environment."); variable &&
					(strings.ContainsAny(key, ".[]") || strings.Contains(text, ": ")) {
					return msg
				}
				path := strings.NewReplacer(".", "/", "[", "/", "]", "").Replace(field)
				return "backbar.yaml: at '/" + path + "': " + text
			}
		}
	}
	if p.Stage != declaration.StageFile {
		return msg
	}
	switch {
	case strings.HasPrefix(msg, "resources.memory: ") && strings.HasSuffix(msg, " is below 16m, the smallest ceiling (A2.6)."):
		return "resources.memory must be at least 16m"
	case strings.HasPrefix(msg, "services: ") && strings.HasSuffix(msg, ", below 16m, the smallest ceiling (A2.6)."):
		services, _ := doc["services"].([]any)
		index := -1
		for i, service := range services {
			s, _ := service.(map[string]any)
			if strings.HasPrefix(msg, fmt.Sprintf("services: %s asks for memory: %s,", s["name"], s["memory"])) {
				if index != -1 {
					return msg // Two entries fit the hint. Keep Circuit's wording.
				}
				index = i
			}
		}
		if index != -1 {
			return fmt.Sprintf("services[%d].memory must be at least 16m", index)
		}
	case strings.HasPrefix(msg, "routes: a third-party product's whole-site rule is one route on /** with methods: [any],"):
		return "a third-party app needs one /** route with methods [any]"
	}
	return msg
}
