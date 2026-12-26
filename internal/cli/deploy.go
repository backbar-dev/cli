package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/remote"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// ServerWait is what deploy wait last read from the server.
type ServerWait struct {
	Alias          string `json:"alias"`
	LiveCommit     string `json:"live_commit"`
	ActiveState    string `json:"auto_deploy_active_state"`
	Result         string `json:"auto_deploy_result"`
	Held           string `json:"held"`
	LastDeployLine string `json:"last_deploy_line"`
	LastOutcome    string `json:"last_deploy_outcome"`
	Serving        bool   `json:"serving"`
}

// HTTPWait is what deploy wait last read from the app's URL.
type HTTPWait struct {
	URL           string `json:"url"`
	StatusCode    int    `json:"status_code"`
	ReleaseHeader string `json:"x_release"`
	Serving       bool   `json:"serving"`
	Error         string `json:"error"`
}

// WaitResult is the output of backbar deploy wait.
type WaitResult struct {
	Repo          repo.Info   `json:"repo"`
	TargetCommit  string      `json:"target_commit"`
	TargetRelease string      `json:"target_release"`
	Methods       []string    `json:"methods"` // release_tree, x_release, http_2xx
	Server        *ServerWait `json:"server"`
	HTTP          *HTTPWait   `json:"http"`
	Polls         int         `json:"polls"`
	WaitedSeconds int         `json:"waited_seconds"`
	Serving       bool        `json:"serving"`
	Notes         []string    `json:"notes"`
}

type waitOpts struct {
	require2xx                          bool
	alias, branch, commit, url, release string
	timeout, interval                   time.Duration
}

func deployCmd(a *app) *cobra.Command {
	d := &cobra.Command{Use: "deploy", Short: "Deploy-related commands (first release: wait)"}
	var o waitOpts
	w := &cobra.Command{
		Use:   "wait",
		Short: "Wait for a recorded server deployment, a matching X-Release header or both",
		Long: "In a server repo, deploy wait checks that the release tree and the last deployment record\n" +
			"both name the intended commit and that auto-deploy has finished. The target defaults to\n" +
			"the origin's tip. With --url it also waits for the app to answer with X-Release naming --release.\n" +
			"In an app repo, --url is required, and the release is HEAD's first 12 characters unless\n" +
			"--release says otherwise. --timeout 0 checks once without waiting.",
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if !c.Flags().Changed("interval") && o.timeout > 0 {
				// Give a short wait room to see a change after its first poll.
				o.interval = min(o.interval, o.timeout/4)
			}
			res, e := runWait(c.Context(), a.dir, o)
			emit(a, "deploy wait", res, e, func(w io.Writer) { printWait(w, res) })
			return done(a)
		},
	}
	w.Flags().StringVar(&o.alias, "ssh-alias", "", "the server's admin alias (default: the inventory's host, with -admin in restricted mode)")
	w.Flags().StringVar(&o.branch, "branch", "main", "the deploy branch")
	w.Flags().StringVar(&o.commit, "commit", "", "the server repo commit to wait for (default: the origin's tip of --branch)")
	w.Flags().StringVar(&o.url, "url", "", "a public URL the app answers with X-Release")
	w.Flags().StringVar(&o.release, "release", "", "the release ID X-Release must name (default in an app repo: HEAD's first 12 characters)")
	w.Flags().BoolVar(&o.require2xx, "require-2xx", false, "also require a successful HTTP response from --url in the same poll as X-Release")
	w.Flags().DurationVar(&o.timeout, "timeout", 10*time.Minute, "time allowed for polling, including replies (0 checks once)")
	w.Flags().DurationVar(&o.interval, "interval", 15*time.Second, "pause between checks (by default at most a quarter of the timeout)")
	d.AddCommand(w)
	return d
}

// Git IDs can be abbreviated on either side. Other release names must
// match exactly, even when one is the prefix of another.
var commitID = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

func releaseMatches(header, want string) bool {
	if header == want {
		return header != ""
	}
	return commitID.MatchString(header) && commitID.MatchString(want) &&
		(strings.HasPrefix(header, want) || strings.HasPrefix(want, header))
}

func probeHTTP(ctx context.Context, client *http.Client, u, want string) HTTPWait {
	h := HTTPWait{URL: u}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	req.Header.Set("User-Agent", "backbar/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	h.StatusCode = resp.StatusCode
	h.ReleaseHeader = resp.Header.Get("X-Release")
	h.Serving = releaseMatches(h.ReleaseHeader, want)
	return h
}

func parseUnitTime(s string) (time.Time, bool) {
	for _, layout := range []string{"Mon 2006-01-02 15:04:05 MST", "Mon 2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func runWait(ctx context.Context, dir string, o waitOpts) (WaitResult, *errs.Error) {
	res := WaitResult{Methods: []string{}, Notes: []string{}}
	info, e := detect(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	if o.require2xx && o.url == "" {
		return res, errs.New(errs.Usage, "Pass --url pointing at a page the app serves with X-Release.", "--require-2xx needs --url")
	}
	if o.interval <= 0 {
		o.interval = 15 * time.Second
	}
	if o.url != "" {
		pu, err := url.Parse(o.url)
		if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
			return res, errs.New(errs.Usage, "Pass the app's full address, such as https://app.example.org/.", "--url %q is not an http(s) URL", o.url)
		}
	}

	var target Target
	switch info.Kind {
	case repo.Server:
		l, err := readLocal(ctx, info, o.branch)
		if err != nil {
			return res, err
		}
		if err := l.lookupOrigin(ctx, info.Root); err != nil {
			return res, err
		}
		res.TargetCommit = l.OriginTip
		if l.OriginTipSource == "local-ref" {
			res.Notes = append(res.Notes, "Checking only the local origin ref. The remote tip is unconfirmed.")
		}
		if o.commit != "" {
			full, ok := git(ctx, info.Root, "rev-parse", "-q", "--verify", "--end-of-options", o.commit+"^{commit}")
			if !ok {
				return res, errs.New(errs.Usage, "Pass a commit this repository has.", "%q is not a commit here", o.commit)
			}
			res.TargetCommit = full
			if l.OriginTip == "" {
				return res, errs.New(errs.OriginUnreadable, "Check the network and the origin remote, then try again.", "the origin's %s could not be read", o.branch)
			}
			if _, ok := git(ctx, info.Root, "merge-base", "--is-ancestor", full, l.OriginTip); !ok {
				if l.OriginTipSource == "local-ref" {
					return res, errs.New(errs.CommitNotPushed,
						"Refresh the local origin ref and check the commit again. The remote tip is unconfirmed.",
						"%s is missing from the cached origin/%s history", shortSHA(full), o.branch)
				}
				return res, errs.New(errs.CommitNotPushed,
					"The owner signs and pushes the release; backbar never pushes or signs.",
					"%s is not on origin/%s", shortSHA(full), o.branch)
			}
			if full != l.OriginTip {
				res.Notes = append(res.Notes, "Checking the branch tip that includes --commit.")
				res.TargetCommit = l.OriginTip
			}
		} else if res.TargetCommit == "" {
			return res, errs.New(errs.OriginUnreadable, "Check the network and the origin remote, then try again.", "the origin's %s could not be read", o.branch)
		}
		if l.Head != "" && l.Head != l.OriginTip {
			if _, ok := git(ctx, info.Root, "merge-base", "--is-ancestor", l.Head, l.OriginTip); !ok {
				res.Notes = append(res.Notes, "The target history does not include local HEAD. Check the target commit before relying on this result.")
			}
		}
		t, te := resolveTarget(ctx, info.Root, o.alias)
		if te != nil {
			return res, te
		}
		target = t
		res.Methods = append(res.Methods, "release_tree")
		res.Server = &ServerWait{Alias: t.Alias}
		if o.url != "" {
			if o.release == "" {
				return res, errs.New(errs.Usage, "In a server repo, --url needs --release, the app's release ID.", "--url without --release")
			}
		}
	case repo.App:
		if o.url == "" {
			return res, errs.New(errs.Usage, "Pass --url with a public page the app serves with X-Release.", "an app repo needs --url to see the release")
		}
		if o.release == "" {
			_, head, ok := runx.GitHead(ctx, info.Root)
			if !ok || head == "" {
				return res, errs.New(errs.Usage, "Commit first, or pass --release.", "the app repo has no HEAD")
			}
			o.release = shortSHA(head)
		}
	default:
		if o.url == "" || o.release == "" {
			return res, errs.New(errs.ReleaseUnverifiable, "Run deploy wait in a server repo, or pass --url and --release.", "a %s directory names no release", info.Kind)
		}
	}
	if o.url != "" {
		res.Methods = append(res.Methods, "x_release")
		if o.require2xx {
			res.Methods = append(res.Methods, "http_2xx")
		}
		res.TargetRelease = o.release
		res.HTTP = &HTTPWait{URL: o.url}
	}

	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	start := time.Now()
	pollCtx := ctx
	if o.timeout > 0 {
		var cancel context.CancelFunc
		pollCtx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	var sawPage, sawHeader bool
	var sshErr *errs.Error
	var recordNote string
	for pollCtx.Err() == nil {
		res.Polls++
		serverOK, httpOK := true, true
		if res.Server != nil {
			// A previous poll may have passed the server check while HTTP was pending.
			res.Server.Serving = false
			st, r, ok := remote.Probe(pollCtx, target.Alias)
			if pollCtx.Err() != nil {
				break
			}
			if !ok {
				sshErr = errs.New(errs.SSHUnreachable, "Try again shortly. Do not try other aliases or keys.",
					"no usable answer from %s: %s", target.Alias, firstLine(r.Output))
				serverOK = false
			} else {
				sshErr = nil
				recordNote = ""
				sw := res.Server
				sw.LiveCommit, sw.ActiveState, sw.Result = st.LiveCommit, st.AutoDeploy.ActiveState, st.AutoDeploy.Result
				sw.Held, sw.LastDeployLine, sw.LastOutcome = st.Held, st.LastDeployLine, st.LastOutcome
				if !st.ReleaseTree {
					return finish(&res, start), errs.New(errs.ReleaseUnverifiable,
						"The server does not deploy from the release tree, so pass --url and --release to verify by X-Release.",
						"/opt/deploy on %s is not a release-tree link", target.Alias)
				}
				if st.Held != "" && st.Held == res.TargetCommit {
					return finish(&res, start), errs.New(errs.DeployHeld,
						"Use a reviewed fix in a later commit. An administrator can run 'sudo vps-release unhold' to retry this revision only after fixing the cause outside the repository.",
						"%s is held on the server", shortSHA(st.Held))
				}
				// The release link switches before Compose starts the new app.
				// After an interruption even an idle unit can have the old app running.
				if !st.SudoNoPass && st.LastDeployed == "" {
					return finish(&res, start), errs.New(errs.ReleaseUnverifiable,
						"Check the deployment with the server administrator or verify the app from its repo with --url and --release.",
						"the last deployment record is unavailable through %s", target.Alias)
				}
				if st.LiveCommit != st.LastDeployed {
					recordNote = fmt.Sprintf("Selected release %s, last recorded deployment %s.",
						statusValue(shortSHA(st.LiveCommit)), statusValue(shortSHA(st.LastDeployed)))
				}
				sw.Serving = st.LiveCommit == res.TargetCommit && st.LastDeployed == res.TargetCommit &&
					st.AutoDeploy.ActiveState != "" && st.AutoDeploy.ActiveState != "activating"
				serverOK = sw.Serving
				if !sw.Serving && st.AutoDeploy.ActiveState != "activating" && st.AutoDeploy.Result != "" && st.AutoDeploy.Result != "success" {
					if fin, ok := parseUnitTime(st.AutoDeploy.FinishedAt); ok && fin.After(start) {
						return finish(&res, start), errs.New(errs.DeployFailed,
							"Read last_deploy_line, and the alert the server sent. A fix goes out as a new commit, which the owner signs.",
							"the deploy finished with result %q and %s is not live", st.AutoDeploy.Result, shortSHA(res.TargetCommit))
					}
				}
			}
		}
		if res.HTTP != nil {
			h := probeHTTP(pollCtx, client, o.url, o.release)
			if o.require2xx && (h.StatusCode < 200 || h.StatusCode >= 300) {
				h.Serving = false
			}
			// An outage or rate limit tells us nothing about the app's headers.
			if code := h.StatusCode; code >= 200 && code < 500 && code != http.StatusRequestTimeout && code != http.StatusTooManyRequests {
				sawPage = true
			}
			sawHeader = sawHeader || h.ReleaseHeader != ""
			res.HTTP = &h
			httpOK = h.Serving
		}
		if serverOK && httpOK && pollCtx.Err() == nil {
			if res.Server != nil && res.HTTP == nil {
				res.Notes = append(res.Notes, "An app can stay on its previous version. Run backbar status to check for held apps. Verify X-Release where available.")
			}
			res.Serving = true
			return finish(&res, start), nil
		}
		if o.timeout <= 0 {
			break
		}
		select {
		case <-pollCtx.Done():
		case <-time.After(o.interval):
		}
	}
	finish(&res, start)
	if ctx.Err() != nil {
		return res, errs.New(errs.DeployTimeout, "Run deploy wait again.", "interrupted")
	}
	if sshErr != nil {
		return res, sshErr
	}
	if res.HTTP != nil && !sawHeader && (res.Server == nil || res.Server.Serving) {
		if !sawPage {
			return res, errs.New(errs.DeployTimeout,
				"Try the same check again shortly. If it still fails, check the app address and run backbar status in the server repository.",
				"could not reach a page to check X-Release")
		}
		return res, errs.New(errs.ReleaseUnverifiable,
			"Use an existing public page that returns X-Release. If every page needs sign-in, check X-Release in the browser after signing in.",
			"%s never answered with X-Release", o.url)
	}
	if recordNote != "" {
		res.Notes = append(res.Notes, recordNote)
	}
	hint := "Run backbar status in the server repository to check the last deployment."
	if res.Server == nil {
		hint = "Check --url and the expected release. Ask the operator to run backbar status in the server repository."
	}
	return res, errs.New(errs.DeployTimeout, hint,
		"the requested deployment checks did not pass within %s", o.timeout)
}

func finish(res *WaitResult, start time.Time) WaitResult {
	res.WaitedSeconds = int(time.Since(start).Seconds())
	return *res
}

func printWait(w io.Writer, r WaitResult) {
	if r.Polls == 0 && r.TargetCommit != "" {
		fmt.Fprintf(w, "Target server commit %s\n", shortSHA(r.TargetCommit))
	}
	if r.Polls > 0 {
		var checks []string
		if r.Server != nil {
			commit := "server commit " + shortSHA(r.TargetCommit)
			if r.HTTP == nil {
				commit += " (HTTP not checked)"
			}
			checks = append(checks, commit)
		}
		if r.HTTP != nil {
			checks = append(checks, fmt.Sprintf("X-Release %q", r.TargetRelease))
			if slices.Contains(r.Methods, "http_2xx") {
				checks = append(checks, "HTTP 2xx")
			}
		}
		result := "Could not confirm"
		if r.Serving {
			result = "Confirmed"
		}
		fmt.Fprintf(w, "%s %s (polls %d, elapsed %ds)\n", result, strings.Join(checks, " and "), r.Polls, r.WaitedSeconds)
	}
	if s := r.Server; r.Polls > 0 && s != nil {
		fmt.Fprintf(w, "  server %s: selected %s, auto-deploy %s/%s; last deploy line: %s\n", s.Alias, shortSHA(s.LiveCommit), s.ActiveState, s.Result, s.LastDeployLine)
	}
	if h := r.HTTP; h != nil {
		switch {
		case h.Error != "":
			fmt.Fprintf(w, "  %s: %s\n", h.URL, h.Error)
		case h.StatusCode == 0:
			fmt.Fprintf(w, "  %s: HTTP not checked\n", h.URL)
		default:
			fmt.Fprintf(w, "  %s: last response HTTP %d, X-Release %q\n", h.URL, h.StatusCode, h.ReleaseHeader)
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
}
