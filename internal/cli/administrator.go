package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/backbar-dev/cli/internal/remote"
)

// Only an explicit journal exit is a result from the engine. A handled
// rollback can give the systemd unit a successful result.
func printAdministrator(w io.Writer, a *remote.Administrator) {
	if t := a.Attempt; t != nil {
		switch {
		case t.PlanOnly:
			fmt.Fprintf(w, "  Plan only %s", t.Updated)
		case t.Held:
			fmt.Fprintf(w, "  Update %s  %s  %s  changes held", t.Updated, t.Action, t.State)
		default:
			fmt.Fprintf(w, "  Update %s  %s  %s", t.Updated, t.Action, t.State)
		}
		if t.NewHead != "" {
			fmt.Fprintf(w, "  target %s", shortSHA(t.NewHead))
		}
		if !t.PlanOnly && t.ExitCode != nil && !(t.Held && *t.ExitCode == 0) {
			fmt.Fprintf(w, "  exit %d", *t.ExitCode)
		}
		fmt.Fprintln(w)
		for _, group := range []struct {
			label string
			names []string
		}{{"Held apps", t.HeldApps}, {"Held services", t.HeldServices}, {"Held at precheck", t.PrecheckHeld}} {
			if len(group.names) > 0 {
				fmt.Fprintf(w, "    %s  %s\n", group.label, strings.Join(group.names, ", "))
			}
		}
	} else {
		fmt.Fprintln(w, "  Update journal unavailable")
	}
	printDecisions(w, a)
	printContainers(w, a.Manifest)
	fmt.Fprintln(w, "  Role holders unknown")
	printBackups(w, a.Backups)
}

func printDecisions(w io.Writer, a *remote.Administrator) {
	if a.Decisions == nil {
		fmt.Fprintln(w, "  Decisions unavailable for this release")
		return
	}
	if len(a.Decisions.Copies) == 0 {
		fmt.Fprintln(w, "  No Backbar copies recorded")
		return
	}
	fmt.Fprintf(w, "  Decisions in %s  (enforcement unverified)\n", shortSHA(a.Decisions.Commit))
	if !a.Decisions.RuntimeObserved {
		fmt.Fprintln(w, "    No runtime observations in the decision report")
	}
	for _, c := range a.Decisions.Copies {
		if c.Report == nil || c.ImageDigest == nil {
			fmt.Fprintf(w, "    %s  decisions unavailable\n", c.Copy)
			continue
		}
		fmt.Fprintf(w, "    %s  requested %s", c.Copy, imageDigest(*c.ImageDigest))
		for _, s := range a.Manifest.Services {
			if s.Name == c.Copy && s.Status == "running" && s.PinnedDigest != "unknown" && s.PinnedDigest != *c.ImageDigest {
				fmt.Fprint(w, "  different image running")
				break
			}
		}
		fmt.Fprintln(w)
		// The full request, justification, source and optional observations
		// remain in --json. Keep the terminal focused on explicit grants.
		for _, r := range c.Report.Rows {
			if _, granted := r["grant"]; !granted {
				continue
			}
			if line, ok := r["line"].(string); ok {
				fmt.Fprintf(w, "      %s\n", displayText(line))
			}
		}
	}
}

func printContainers(w io.Writer, m *remote.Manifest) {
	if m == nil || !m.ServicesKnown {
		fmt.Fprintln(w, "  Container observations unavailable for this release")
		return
	}
	fmt.Fprintf(w, "  Containers observed %s  (serving version unverified)\n", m.WrittenAt)
	if m.ServicesPartial {
		fmt.Fprintln(w, "    Incomplete observation")
	} else if len(m.Services) == 0 {
		fmt.Fprintln(w, "    No containers recorded")
	}
	for _, s := range m.Services {
		name := s.Name
		if s.Container != "unknown" && s.Container != name {
			name += " (" + s.Container + ")"
		}
		fmt.Fprintf(w, "    %s  %s", name, s.Status)
		if s.Status == "running" {
			fmt.Fprintf(w, "  image %s", imageDigest(s.PinnedDigest))
		}
		if s.Revision != "unknown" {
			fmt.Fprintf(w, "  revision %s", shortSHA(s.Revision))
		}
		fmt.Fprintln(w)
	}
}

func imageDigest(s string) string {
	if sha, ok := strings.CutPrefix(s, "sha256:"); ok {
		return "sha256:" + shortSHA(sha)
	}
	return "unknown"
}

func observedAt(seconds int64) string {
	if seconds <= 0 {
		return "unknown"
	}
	return time.Unix(seconds, 0).UTC().Format(time.RFC3339)
}

func backupWindow(s string) string {
	switch s {
	case "current":
		return "within limit at check"
	case "first_run":
		return "no recorded success"
	case "not_scheduled":
		return "not scheduled"
	}
	return s
}

func printBackups(w io.Writer, b *remote.Backups) {
	if b == nil {
		fmt.Fprintln(w, "  Backup observations unavailable")
		return
	}
	fmt.Fprintf(w, "  Backups as of %s\n", observedAt(b.CheckedAt))
	outcome := b.Job.LatestResult
	if outcome != "success" && outcome != "unknown" {
		outcome = "failed (" + outcome + ")"
	}
	fmt.Fprintf(w, "    Latest run  %s  %s\n", observedAt(b.Job.LastAttempt), outcome)
	if b.Job.Source == "seed" {
		fmt.Fprintln(w, "    Last success  unknown")
		fmt.Fprintf(w, "    Freshness estimate from one service  %s  %s\n", observedAt(b.Job.SeedStamp), backupWindow(b.Job.Freshness))
	} else {
		fmt.Fprintf(w, "    Last success  %s  %s\n", observedAt(b.Job.LastSuccess), backupWindow(b.Job.Freshness))
	}
	for _, c := range b.Copies {
		fmt.Fprintf(w, "    %s  last success %s  %s\n", c.Name, observedAt(c.LastSuccess), backupWindow(c.Freshness))
	}
}
