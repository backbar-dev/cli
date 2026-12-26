package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/runx"
	"github.com/spf13/cobra"
)

// RegisterHit keeps the common evidence fields for capabilities and pages.
type RegisterHit struct {
	ID     string         `json:"id"`
	Kind   string         `json:"kind"`
	Title  string         `json:"title"`
	Text   string         `json:"text"`
	Source string         `json:"source"`
	Score  float64        `json:"score"`
	Status registerStatus `json:"status"`
}

type registerStatus struct {
	Implementation string `json:"implementation"`
	Verification   string `json:"verification"`
	Decision       string `json:"decision"`
	Deployed       string `json:"deployed"`
	FirstRelease   string `json:"first_release"`
	LatestChange   string `json:"latest_change"`
	Page           string `json:"status"`
	Date           string `json:"date"`
}

// kitregister uses Go field names for capabilities. Case folding covers
// Implementation and its peers, but not underscores in our two release fields.
func (s *registerStatus) UnmarshalJSON(data []byte) error {
	type plain registerStatus
	return json.Unmarshal(data, &struct {
		*plain
		FirstRelease *string
		LatestChange *string
	}{(*plain)(s), &s.FirstRelease, &s.LatestChange})
}

type FindResult struct {
	Query   string        `json:"query"`
	Matches []RegisterHit `json:"matches"`
	Note    string        `json:"note"`
}

func findCmd(a *app) *cobra.Command {
	var limit int
	c := &cobra.Command{Use: "find WORDS...", Short: "Search this repository's feature register with Circuit's kitregister",
		RunE: func(c *cobra.Command, args []string) error {
			res, e := findRegister(c.Context(), a.dir, strings.TrimSpace(strings.Join(args, " ")), limit)
			emit(a, "find", res, e, func(w io.Writer) {
				if e != nil {
					return
				}
				for _, m := range res.Matches {
					fmt.Fprintf(w, "%s  %s (%s)\n  %s\n  %s\n", m.ID, m.Title, m.Kind, m.Text, m.Source)
					if m.Status.Implementation != "" {
						fmt.Fprintf(w, "  Implementation: %s. Verification: %s. Deployed: %s.\n", m.Status.Implementation, m.Status.Verification, m.Status.Deployed)
					}
					if m.Status.FirstRelease != "" {
						fmt.Fprintf(w, "  First release %s\n", m.Status.FirstRelease)
					}
					if m.Status.LatestChange != "" {
						fmt.Fprintf(w, "  Latest change %s\n", m.Status.LatestChange)
					}
				}
				if res.Note != "" {
					fmt.Fprintln(w, res.Note)
				}
			})
			return done(a)
		}}
	c.Flags().IntVar(&limit, "limit", 6, "maximum number of matches")
	return c
}

func findRegister(ctx context.Context, dir, query string, limit int) (FindResult, *errs.Error) {
	res := FindResult{Query: query, Matches: []RegisterHit{}}
	if query == "" || limit < 1 {
		return res, errs.New(errs.Usage, "Try backbar find dashboard.", "supply search words and a positive limit")
	}
	info, e := detect(ctx, dir)
	if e != nil {
		return res, e
	}
	if !exists(info.Root, "capabilities.yaml") {
		return res, errs.New(errs.WrongRepoKind, "Choose a checkout with capabilities.yaml or search the code directly.", "this repository has no feature register")
	}
	tool, ok := runx.Look("kitregister")
	if !ok {
		return res, errs.New(errs.PrereqMissing, "See the feature search section of the CLI README for installation.", "kitregister is missing from PATH")
	}
	// A partial search prints a warning alongside JSON. Treat that as an
	// incomplete result rather than silently reporting an empty register.
	r := runx.Run(ctx, runx.Opts{Dir: info.Root, Timeout: 30 * time.Second}, tool, "find", "-json", "-n", strconv.Itoa(limit), "--", query)
	var hits []RegisterHit
	if !r.OK() || json.Unmarshal([]byte(r.Output), &hits) != nil || hits == nil {
		return res, errs.New(errs.Internal, "Run kitregister find directly in the checkout to see its diagnostics.", "kitregister did not return a complete list of matches")
	}
	res.Matches = hits
	if len(hits) == 0 {
		res.Note = "No register matches. Check the code before proposing a new feature."
	}
	return res, nil
}
