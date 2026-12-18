package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/backbar-dev/cli/internal/errs"
	"github.com/backbar-dev/cli/internal/remote"
	"github.com/backbar-dev/cli/internal/repo"
	"github.com/backbar-dev/cli/internal/runx"
)

// Local is the repository's state on this machine.
type Local struct {
	Branch          string `json:"branch"`
	Head            string `json:"head"`
	HeadSignature   string `json:"head_signature"` // N absent, E present but not verified
	DirtyFiles      int    `json:"dirty_files"`
	DeployBranch    string `json:"deploy_branch"`
	OriginTip       string `json:"origin_tip"`
	OriginTipSource string `json:"origin_tip_source"` // ls-remote, local-ref or unavailable
	HeadIsOriginTip bool   `json:"head_is_origin_tip"`
	Ahead           int    `json:"ahead"`
	Behind          int    `json:"behind"`
	ScaffoldCommit  string `json:"scaffold_commit"` // the gitlink HEAD records (server repos)
	ScaffoldMoved   bool   `json:"scaffold_moved"`  // the checked-out scaffold differs from that gitlink
}

// Remote is the server's deployed state, as read through the admin alias.
type Remote struct {
	Target           Target        `json:"target"`
	Reachable        bool          `json:"reachable"`
	State            *remote.State `json:"state"`
	LiveIsOriginTip  *bool         `json:"live_is_origin_tip"`
	HostLayerCurrent *bool         `json:"host_layer_current"`
	CommandsRun      []string      `json:"commands_run"`
}

// StatusResult is the output of backbar status.
type StatusResult struct {
	Repo   repo.Info `json:"repo"`
	Local  Local     `json:"local"`
	Remote *Remote   `json:"remote"`
}

func statusCmd(a *app) *cobra.Command {
	var alias, branch string
	var local, offline bool
	c := &cobra.Command{
		Use:   "status",
		Short: "Show local state and, for a server repo, the deployed release, conformance and last deploy (read-only)",
		Args:  cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			res, e := runStatus(c.Context(), a.dir, alias, branch, local, offline)
			emit(a, "status", res, e, func(w io.Writer) { printStatus(w, res) })
			return done(a)
		},
	}
	c.Flags().StringVar(&alias, "ssh-alias", "", "the server's admin alias (default: the inventory's host, with -admin in restricted mode)")
	c.Flags().StringVar(&branch, "branch", "main", "the deploy branch")
	c.Flags().BoolVar(&local, "local", false, "read only this machine; do not contact the server")
	c.Flags().BoolVar(&offline, "offline", false, "use the local origin ref instead of asking the origin with git ls-remote")
	return c
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func readLocal(ctx context.Context, info repo.Info, branch string, offline bool) Local {
	d := info.Root
	l := Local{DeployBranch: branch, OriginTipSource: "unavailable"}
	if !info.IsGit {
		return l
	}
	l.Branch, _ = git(ctx, d, "symbolic-ref", "--short", "-q", "HEAD")
	l.Head, _ = git(ctx, d, "rev-parse", "-q", "--verify", "HEAD")
	if l.Head != "" {
		// A checkout can choose its own verifier. Report presence without
		// executing it or treating an unverified signature as trusted.
		if raw, ok := git(ctx, d, "cat-file", "commit", l.Head); ok {
			headers, _, _ := strings.Cut(raw, "\n\n")
			l.HeadSignature = "N"
			if strings.Contains(headers, "\ngpgsig ") || strings.Contains(headers, "\ngpgsig-sha256 ") {
				l.HeadSignature = "E"
			}
		}
	}
	localRef, _ := git(ctx, d, "rev-parse", "-q", "--verify", "refs/remotes/origin/"+branch)
	if l.OriginTip == "" && localRef != "" {
		l.OriginTip, l.OriginTipSource = localRef, "local-ref"
	}
	l.HeadIsOriginTip = l.Head != "" && l.Head == l.OriginTip
	if l.Head != "" && localRef != "" {
		if out, ok := git(ctx, d, "rev-list", "--left-right", "--count", localRef+"...HEAD"); ok {
			if f := strings.Fields(out); len(f) == 2 {
				l.Behind, _ = strconv.Atoi(f[0])
				l.Ahead, _ = strconv.Atoi(f[1])
			}
		}
	}
	if info.Kind == repo.Server && l.Head != "" {
		l.ScaffoldCommit, _ = git(ctx, d, "rev-parse", "-q", "--verify", "HEAD:scaffold")
		if co, ok := git(ctx, d+"/scaffold", "rev-parse", "HEAD"); ok && l.ScaffoldCommit != "" {
			l.ScaffoldMoved = co != l.ScaffoldCommit
		}
	}
	if !offline {
		l.lookupOrigin(ctx, d)
	}
	return l
}

func (l *Local) lookupOrigin(ctx context.Context, dir string) {
	if tip, ok := runx.GitTip(ctx, dir, l.DeployBranch); ok {
		l.OriginTip, l.OriginTipSource = tip, "ls-remote"
		l.HeadIsOriginTip = l.Head != "" && l.Head == tip
	}
}

func boolp(b bool) *bool { return &b }

func runStatus(ctx context.Context, dir, aliasFlag, branch string, local, offline bool) (StatusResult, *errs.Error) {
	var res StatusResult
	info, e := detect(ctx, dir)
	res.Repo = info
	if e != nil {
		return res, e
	}
	if !info.IsGit {
		// The version check only chooses the remedy. Failed discovery
		// cannot yield a change count, even if Git is now available.
		if _, ok := runx.GitVersion(ctx, info.Root); !ok {
			return res, errs.New(errs.PrereqMissing, installGit, "could not read the working tree safely")
		}
		return res, errs.New(errs.NotARepo, "Check the Git working tree selected by --dir.", "could not read the working tree safely")
	}
	// Finish checking the local worktree before contacting an origin.
	state := readLocal(ctx, info, branch, true)
	changes, ok := runx.GitStatus(ctx, info.Root, state.Head)
	if !ok {
		return res, errs.New(errs.Internal, "Check the repository index and temporary directory.", "could not read the working tree safely")
	}
	if changes != "" {
		state.DirtyFiles = 1 + strings.Count(changes, "\n")
	}
	if !offline {
		state.lookupOrigin(ctx, info.Root)
	}
	res.Local = state
	if info.Kind != repo.Server || local {
		return res, nil
	}
	t, te := resolveTarget(ctx, info.Root, aliasFlag)
	rm := &Remote{Target: t, CommandsRun: []string{}}
	res.Remote = rm
	if te != nil {
		return res, te
	}
	rm.CommandsRun = append(rm.CommandsRun, "ssh "+t.Alias+" <remote.ProbeScript: readlink, sed -n, systemctl show, sudo -n cat, sudo -n journalctl>")
	st, r, ok := remote.Probe(ctx, t.Alias)
	if !ok {
		if r.ExitCode == 255 || r.StartErr != nil {
			return res, errs.New(errs.SSHUnreachable, "Try again shortly. If it persists, run backbar doctor; do not try other aliases or keys.", "no answer from %s: %s", t.Alias, firstLine(r.Output))
		}
		return res, errs.New(errs.RemoteUnexpected, "Run backbar doctor, then try again.", "%s answered, but not with the probe's output (exit %d)", t.Alias, r.ExitCode)
	}
	rm.Reachable, rm.State = true, &st
	if st.LiveCommit != "" && res.Local.OriginTip != "" {
		rm.LiveIsOriginTip = boolp(st.LiveCommit == res.Local.OriginTip)
	}
	if st.HostApplied != "" && st.ReleaseScaffold != "" && st.ReleaseScaffold != "none" {
		rm.HostLayerCurrent = boolp(st.HostApplied == st.ReleaseScaffold)
	}
	return res, nil
}

func yesNo(b *bool) string {
	switch {
	case b == nil:
		return "unknown"
	case *b:
		return "yes"
	}
	return "no"
}

func printStatus(w io.Writer, r StatusResult) {
	if r.Local.OriginTipSource == "" {
		return
	}
	l := r.Local
	fmt.Fprintf(w, "Repository: %s (%s)\n", tilde(r.Repo.Root), r.Repo.Kind)
	fmt.Fprintf(w, "  branch %s at %s (signature %s), %d changed file(s)\n", l.Branch, shortSHA(l.Head), l.HeadSignature, l.DirtyFiles)
	fmt.Fprintf(w, "  origin/%s is %s (%s); ahead %d, behind %d\n", l.DeployBranch, shortSHA(l.OriginTip), l.OriginTipSource, l.Ahead, l.Behind)
	if l.ScaffoldCommit != "" {
		fmt.Fprintf(w, "  scaffold %s (checked-out copy moved: %v)\n", shortSHA(l.ScaffoldCommit), l.ScaffoldMoved)
	}
	if r.Remote == nil {
		return
	}
	fmt.Fprintf(w, "Server through %s:\n", r.Remote.Target.Alias)
	s := r.Remote.State
	if s == nil {
		fmt.Fprintln(w, "  not read")
		return
	}
	fmt.Fprintf(w, "  live release %s (release tree %v), origin tip live: %s\n", shortSHA(s.LiveCommit), s.ReleaseTree, yesNo(r.Remote.LiveIsOriginTip))
	fmt.Fprintf(w, "  auto-deploy %s, last result %s; last deploy line: %s (%s)\n", s.AutoDeploy.ActiveState, s.AutoDeploy.Result, s.LastDeployLine, s.LastOutcome)
	if s.Held != "" {
		fmt.Fprintf(w, "  held after a rollback: %s\n", shortSHA(s.Held))
	}
	fmt.Fprintf(w, "  host layer applied %s, current: %s\n", shortSHA(s.HostApplied), yesNo(r.Remote.HostLayerCurrent))
	if s.Conformance.Available {
		fmt.Fprintf(w, "  conformance: %d of %d failed (%s)\n", s.Conformance.Failed, s.Conformance.Checked, s.Conformance.CheckedAt)
	}
	for _, u := range s.Unavailable {
		fmt.Fprintf(w, "  not read: %s\n", u)
	}
}
