package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/manifest"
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
			err := lintFile(filepath.Join(a.dir, file))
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

func lintFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	obj, err := manifest.Read(f)
	if err != nil {
		return err
	}
	return manifest.Validate(obj)
}
