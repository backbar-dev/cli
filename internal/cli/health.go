package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/spf13/cobra"
)

type HealthResult struct {
	Since        string       `json:"since"`
	Repositories []RepoHealth `json:"repositories"`
}
type RepoHealth struct {
	Repository    string            `json:"repository"`
	Merged        int               `json:"merged"`
	MedianSeconds float64           `json:"median_seconds"`
	Failures      []WorkflowFailure `json:"failures"`
	Green         []int             `json:"green_without_auto_merge"`
	Drafts        []int             `json:"old_drafts"`
	Skips         []int             `json:"skipped_ci"`
}
type WorkflowFailure struct {
	Workflow string `json:"workflow"`
	Since    string `json:"since"`
	URL      string `json:"url"`
}

func healthCmd(a *app) *cobra.Command {
	var repo, org string
	var window time.Duration
	c := &cobra.Command{Use: "health", Short: "Read merge times, failing main workflows and pull requests needing attention", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			res, e := runHealth(c.Context(), a.dir, repo, org, window, time.Now().UTC())
			emit(a, "repo health", res, e, func(w io.Writer) { printHealth(w, res) })
			return done(a)
		}}
	c.Flags().StringVar(&repo, "repo", "", "OWNER/NAME (defaults to origin)")
	c.Flags().StringVar(&org, "org", "", "read all visible repositories in this organisation")
	c.Flags().DurationVar(&window, "window", 48*time.Hour, "merge window, for example 168h")
	return c
}

func printHealth(w io.Writer, res HealthResult) {
	fmt.Fprintln(w, "Merges since", res.Since)
	for _, r := range res.Repositories {
		fmt.Fprintf(w, "%s  %d merged", r.Repository, r.Merged)
		if r.Merged > 0 {
			fmt.Fprint(w, ", median ", time.Duration(r.MedianSeconds*float64(time.Second)))
		}
		fmt.Fprintln(w)
		for _, f := range r.Failures {
			fmt.Fprintf(w, "  %s failing on main since %s  %s\n", f.Workflow, f.Since, f.URL)
		}
		for _, g := range []struct {
			label string
			ids   []int
		}{{"Green without auto-merge", r.Green}, {"Drafts older than two days", r.Drafts}, {"CI skip marker", r.Skips}} {
			if len(g.ids) == 0 {
				continue
			}
			fmt.Fprint(w, "  ", g.label)
			for _, n := range g.ids {
				fmt.Fprintf(w, " #%d", n)
			}
			fmt.Fprintln(w)
		}
	}
}

func readHealth(ctx context.Context, api hostAPI, path string, body, dst any) error {
	method := "GET"
	if body != nil {
		method = "POST"
	} // GitHub GraphQL queries use POST.
	b, err := api(ctx, method, path, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func runHealth(ctx context.Context, dir, repo, org string, window time.Duration, now time.Time) (HealthResult, *errs.Error) {
	res := HealthResult{Since: now.Add(-window).Format(time.RFC3339), Repositories: []RepoHealth{}}
	if window <= 0 || (org != "" && (repo != "" || !regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9-]*$").MatchString(org))) {
		return res, errs.New(errs.Usage, "Choose --org or --repo and a positive --window.", "invalid health options")
	}
	var names []string
	if org == "" {
		name, e := resolveRepoName(ctx, dir, repo)
		if e != nil {
			return res, e
		}
		names = append(names, name)
	}
	api, e := newHostAPI()
	if e != nil {
		return res, e
	}
	failure := func(err error) *errs.Error {
		return errs.New(errs.HostRefused, "Check GitHub read access to repositories, pull requests and Actions.", "%v", err)
	}
	if org != "" {
		for page := 1; ; page++ {
			var rows []struct {
				FullName string `json:"full_name"`
			}
			if err := readHealth(ctx, api, fmt.Sprintf("orgs/%s/repos?per_page=100&page=%d", org, page), nil, &rows); err != nil {
				return res, failure(err)
			}
			for _, row := range rows {
				names = append(names, row.FullName)
			}
			if len(rows) < 100 {
				break
			}
		}
		slices.Sort(names)
	}
	// Bound concurrent requests and keep output in repository order.
	reports := make([]RepoHealth, len(names))
	problems := make([]error, len(names))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, name := range names {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			r := RepoHealth{Repository: name, Failures: []WorkflowFailure{}, Green: []int{}, Drafts: []int{}, Skips: []int{}}
			err := r.pulls(ctx, api, now, window)
			if err == nil {
				err = r.workflows(ctx, api)
			}
			reports[i], problems[i] = r, err
		})
	}
	wg.Wait()
	for i, err := range problems {
		if err != nil {
			return res, failure(fmt.Errorf("%s: %w", names[i], err))
		}
	}
	res.Repositories = reports
	return res, nil
}

type healthPull struct {
	Number                         int
	Title, Body                    string
	CreatedAt, UpdatedAt, MergedAt time.Time
	IsDraft                        bool
	AutoMergeRequest               *struct{}
	Commits                        struct {
		Nodes []struct {
			Commit struct{ StatusCheckRollup *struct{ State string } }
		}
	}
}

// Read all open requests independently of age. Updated time bounds the
// separate merged history even when an old PR was only just merged.
func (r *RepoHealth) pulls(ctx context.Context, api hostAPI, now time.Time, window time.Duration) error {
	owner, name, _ := strings.Cut(r.Repository, "/")
	var delays []float64
	since := now.Add(-window)
	for _, state := range []string{"OPEN", "MERGED"} {
		fields := "mergedAt updatedAt"
		if state == "OPEN" {
			fields = "number title body isDraft autoMergeRequest{enabledAt} commits(last:1){nodes{commit{statusCheckRollup{state}}}}"
		}
		query := "query($owner:String!,$name:String!,$after:String){repository(owner:$owner,name:$name){pullRequests(first:100,after:$after,states:[" + state + "],orderBy:{field:UPDATED_AT,direction:DESC}){nodes{createdAt " + fields + "} pageInfo{endCursor hasNextPage}}}}"
		vars := map[string]any{"owner": owner, "name": name}
		for {
			var page struct {
				Data struct {
					Repository *struct {
						PullRequests struct {
							Nodes    []healthPull
							PageInfo struct {
								HasNextPage bool
								EndCursor   string
							}
						}
					}
				}
				Errors []struct{ Message string }
			}
			if err := readHealth(ctx, api, "graphql", map[string]any{"query": query, "variables": vars}, &page); err != nil {
				return err
			}
			if len(page.Errors) > 0 {
				return fmt.Errorf("pull requests: %s", page.Errors[0].Message)
			}
			if page.Data.Repository == nil {
				return fmt.Errorf("missing repository")
			}
			batch := page.Data.Repository.PullRequests
			stop := false
			for _, p := range batch.Nodes {
				if state == "MERGED" {
					if p.UpdatedAt.Before(since) {
						stop = true
						break
					}
					if !p.MergedAt.Before(since) {
						delays = append(delays, p.MergedAt.Sub(p.CreatedAt).Seconds())
					}
					continue
				}
				if p.IsDraft && now.Sub(p.CreatedAt) > 48*time.Hour {
					r.Drafts = append(r.Drafts, p.Number)
				}
				if strings.Contains(strings.ToLower(p.Title+"\n"+p.Body), "[skip ci]") {
					r.Skips = append(r.Skips, p.Number)
				}
				if nodes := p.Commits.Nodes; len(nodes) == 1 && p.AutoMergeRequest == nil {
					if checks := nodes[0].Commit.StatusCheckRollup; checks != nil && checks.State == "SUCCESS" {
						r.Green = append(r.Green, p.Number)
					}
				}
			}
			if stop || !batch.PageInfo.HasNextPage {
				break
			}
			vars["after"] = batch.PageInfo.EndCursor
		}
	}
	slices.Sort(delays)
	if n := len(delays); n > 0 {
		r.Merged = n
		r.MedianSeconds = (delays[(n-1)/2] + delays[n/2]) / 2
	}
	return nil
}

// Read each active workflow separately so a busy workflow cannot hide
// a failing scheduled job. Walk back to the start of each failure streak.
func (r *RepoHealth) workflows(ctx context.Context, api hostAPI) error {
	base := "repos/" + r.Repository + "/actions/workflows"
	for page := 1; ; page++ {
		var list struct {
			Workflows []struct {
				ID          int64
				Name, State string
			}
		}
		if err := readHealth(ctx, api, fmt.Sprintf("%s?per_page=100&page=%d", base, page), nil, &list); err != nil {
			return err
		}
		for _, wf := range list.Workflows {
			if wf.State != "active" {
				continue
			}
			failure := WorkflowFailure{Workflow: wf.Name}
			for n := 1; ; n++ {
				var runs struct {
					Runs []struct {
						Conclusion string
						Created    string `json:"created_at"`
						URL        string `json:"html_url"`
					} `json:"workflow_runs"`
				}
				path := fmt.Sprintf("%s/%d/runs?branch=main&status=completed&per_page=30&page=%d", base, wf.ID, n)
				if err := readHealth(ctx, api, path, nil, &runs); err != nil {
					return err
				}
				stop := false
				for _, run := range runs.Runs {
					if run.Conclusion != "failure" && run.Conclusion != "timed_out" && run.Conclusion != "startup_failure" {
						stop = true
						break
					}
					if failure.Since == "" {
						failure.URL = run.URL
					}
					failure.Since = run.Created
				}
				if stop || len(runs.Runs) < 30 {
					break
				}
			}
			if failure.Since != "" {
				r.Failures = append(r.Failures, failure)
			}
		}
		if len(list.Workflows) < 100 {
			break
		}
	}
	return nil
}
