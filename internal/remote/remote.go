// Package remote reads a server's deployed state through its admin alias.
//
// Everything sent to a server is one of the fixed scripts in this file. Each
// is read-only: it reads links, files and unit properties, and the only sudo
// it runs is "sudo -n" in front of cat, journalctl or true. "-n" means sudo
// never asks for a password; where sudo would need one, the read is skipped
// and the field is reported as unavailable. TestScriptsAreReadOnly holds the
// scripts to that.
//
// No secret reaches a command line: the scripts carry no values from the
// laptop at all, and auditd on the server records them as written here.
package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/backbar-dev/cli/internal/runx"
)

// PingScript checks that the server answers and whether read-only sudo works
// without a password.
const PingScript = `echo backbar_ping=1
if sudo -n true 2>/dev/null; then echo sudo=1; else echo sudo=0; fi`

// ProbeScript reads the deployed state. The paths are the release tree's
// (scaffold docs/15) and the conformance check's (docs/12).
const ProbeScript = `echo backbar_probe=1
echo "deploy_link=$(readlink /opt/deploy 2>/dev/null)"
if [ -r /opt/deploy/.release ]; then sed -n 's/^commit=/release_commit=/p; s/^scaffold=/release_scaffold=/p; s/^exported=/release_exported=/p' /opt/deploy/.release; fi
systemctl show auto-deploy.service -p ActiveState -p Result -p ExecMainStatus -p ExecMainExitTimestamp 2>/dev/null | sed 's/^/unit_/'
systemctl show vps-conformance.timer -p LoadState -p ActiveState -p LastTriggerUSec -p NextElapseUSecRealtime 2>/dev/null | sed 's/^/conf_timer_/'
systemctl show vps-conformance.service -p Result -p ExecMainExitTimestamp 2>/dev/null | sed 's/^/conf_unit_/'
if sudo -n true 2>/dev/null; then echo sudo=1; S="sudo -n"; else echo sudo=0; S=""; fi
echo "last_deployed=$($S cat /var/lib/vps-deploy/last-deployed 2>/dev/null)"
echo "held=$($S cat /var/lib/vps-deploy/hold 2>/dev/null)"
echo "site_applied=$($S cat /var/lib/vps-site-applied 2>/dev/null)"
echo "conformance=$($S cat /var/lib/vps-conformance/last.json 2>/dev/null | tr -d '\n')"
echo "deploy_line=$($S journalctl -u auto-deploy.service -n 400 --no-pager -o cat 2>/dev/null | grep -E '^vps-deploy' | tail -n 1 | cut -c1-300)"
echo backbar_probe_end=1`

// SSHBinary is the ssh program: $BACKBAR_SSH when set (the tests' fake ssh),
// otherwise ssh from PATH.
func SSHBinary() string {
	if s := os.Getenv("BACKBAR_SSH"); s != "" {
		return s
	}
	return "ssh"
}

// AliasConfigured reports whether ssh has a configuration for alias, by
// asking "ssh -G" (which reads the configuration and connects to nothing)
// whether the alias resolves to a different host name. An alias with no Host
// block resolves to itself. The resolved address is never returned.
func AliasConfigured(ctx context.Context, alias string) bool {
	out, ok := runx.Output(ctx, "", SSHBinary(), "-G", alias)
	if !ok {
		return false
	}
	s := bufio.NewScanner(strings.NewReader(out))
	for s.Scan() {
		f := strings.Fields(s.Text())
		if len(f) == 2 && f[0] == "hostname" {
			return !strings.EqualFold(f[1], alias)
		}
	}
	return false
}

// Run sends one of the fixed scripts to alias. BatchMode stops ssh from asking
// for a passphrase or a password, so a key that is not loaded fails at once.
func Run(ctx context.Context, alias, script string) runx.Result {
	return runx.Run(ctx, runx.Opts{Timeout: 60 * time.Second}, SSHBinary(),
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=10",
		"--", alias, script)
}

// Parse reads the key=value lines a script prints.
func Parse(out string) map[string]string {
	m := map[string]string{}
	s := bufio.NewScanner(strings.NewReader(out))
	s.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for s.Scan() {
		k, v, ok := strings.Cut(s.Text(), "=")
		if !ok || k == "" || strings.ContainsAny(k, " \t") {
			continue
		}
		m[k] = strings.TrimSpace(v)
	}
	return m
}

// Ping is the result of PingScript.
type Ping struct {
	Reachable  bool `json:"reachable"`
	SudoNoPass bool `json:"sudo_read_without_password"`
}

// DoPing runs PingScript.
func DoPing(ctx context.Context, alias string) (Ping, runx.Result) {
	r := Run(ctx, alias, PingScript)
	m := Parse(r.Output)
	return Ping{Reachable: r.OK() && m["backbar_ping"] == "1", SudoNoPass: m["sudo"] == "1"}, r
}

// AutoDeploy is the auto-deploy unit's last run, from systemd.
type AutoDeploy struct {
	ActiveState string `json:"active_state"`
	Result      string `json:"result"`
	ExitStatus  string `json:"exit_status"`
	FinishedAt  string `json:"finished_at"`
}

// Conformance is the summary of the last conformance check, and the state of
// the timer and unit that run it. vps-conformance writes last.json only on its
// scheduled run (--notify); a run by hand prints and writes nothing.
type Conformance struct {
	TimerLoaded     string   `json:"timer_load_state"`
	TimerActive     string   `json:"timer_active_state"`
	LastTriggered   string   `json:"timer_last_triggered"`
	NextRun         string   `json:"timer_next_run"`
	LastRunResult   string   `json:"service_result"`
	LastRunFinished string   `json:"service_finished_at"`
	Available       bool     `json:"available"`
	Checked         int      `json:"checked"`
	Failed          int      `json:"failed"`
	CheckedAt       string   `json:"checked_at"`
	Failures        []string `json:"failures"`
	Markers         []string `json:"markers"`
}

// State is the deployed state read by ProbeScript.
type State struct {
	ReleaseTree     bool        `json:"release_tree"`
	LiveCommit      string      `json:"live_commit"`
	ReleaseScaffold string      `json:"release_scaffold"`
	ReleaseExported string      `json:"release_exported"`
	LastDeployed    string      `json:"last_deployed"`
	Held            string      `json:"held"`
	HostApplied     string      `json:"host_layer_applied"`
	AutoDeploy      AutoDeploy  `json:"auto_deploy"`
	LastDeployLine  string      `json:"last_deploy_line"`
	LastOutcome     string      `json:"last_deploy_outcome"`
	Conformance     Conformance `json:"conformance"`
	SudoNoPass      bool        `json:"sudo_read_without_password"`
	Unavailable     []string    `json:"unavailable"`
}

func isCommit(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// Outcome classifies the last vps-deploy line in the auto-deploy journal.
func Outcome(line string) string {
	l := strings.ToLower(line)
	switch {
	case line == "":
		return "unknown"
	case strings.Contains(l, "answered as their access rules declare"):
		return "probes_passed"
	case strings.Contains(l, "rolling back") || strings.Contains(l, "rolled back") || strings.Contains(l, "previous release is live again"):
		return "rolled_back"
	case strings.Contains(l, "refusing") || strings.Contains(l, "failed") || strings.Contains(l, "giving up") || strings.Contains(l, "did not come up"):
		return "failed"
	case strings.Contains(l, "is held"):
		return "held"
	}
	return "other"
}

// ParseState turns ProbeScript's output into State. ok is false when the
// output does not come from the probe at all.
func ParseState(out string) (State, bool) {
	m := Parse(out)
	if m["backbar_probe"] != "1" || m["backbar_probe_end"] != "1" {
		return State{}, false
	}
	st := State{Unavailable: []string{}, Conformance: Conformance{Failures: []string{}, Markers: []string{}}}
	st.SudoNoPass = m["sudo"] == "1"
	link := m["deploy_link"]
	if strings.HasPrefix(link, "/opt/deploy-releases/") {
		st.ReleaseTree = true
		base := link[strings.LastIndex(link, "/")+1:]
		if isCommit(base) {
			st.LiveCommit = base
		}
	}
	if c := m["release_commit"]; isCommit(c) {
		st.LiveCommit = c
	}
	st.ReleaseScaffold = m["release_scaffold"]
	st.ReleaseExported = m["release_exported"]
	st.LastDeployed = m["last_deployed"]
	st.Held = m["held"]
	st.HostApplied = m["site_applied"]
	st.AutoDeploy = AutoDeploy{
		ActiveState: m["unit_ActiveState"],
		Result:      m["unit_Result"],
		ExitStatus:  m["unit_ExecMainStatus"],
		FinishedAt:  m["unit_ExecMainExitTimestamp"],
	}
	st.Conformance.TimerLoaded, st.Conformance.TimerActive = m["conf_timer_LoadState"], m["conf_timer_ActiveState"]
	st.Conformance.LastTriggered, st.Conformance.NextRun = m["conf_timer_LastTriggerUSec"], m["conf_timer_NextElapseUSecRealtime"]
	st.Conformance.LastRunResult, st.Conformance.LastRunFinished = m["conf_unit_Result"], m["conf_unit_ExecMainExitTimestamp"]
	st.LastDeployLine = m["deploy_line"]
	st.LastOutcome = Outcome(st.LastDeployLine)
	if !st.ReleaseTree {
		st.Unavailable = append(st.Unavailable, "live_commit: /opt/deploy is not a release-tree link")
	}
	if !st.SudoNoPass {
		st.Unavailable = append(st.Unavailable, "root-readable state (last_deployed, held, journal, conformance): sudo -n is not allowed for this account")
	}
	if raw := m["conformance"]; raw != "" {
		var rep struct {
			Checked int      `json:"checked"`
			Failed  int      `json:"failed"`
			Time    int64    `json:"time"`
			Markers []string `json:"markers"`
			Results []struct {
				Timer  string `json:"timer"`
				Status string `json:"status"`
			} `json:"results"`
		}
		if json.Unmarshal([]byte(raw), &rep) == nil {
			st.Conformance.Available = true
			st.Conformance.Checked, st.Conformance.Failed = rep.Checked, rep.Failed
			if rep.Time > 0 {
				st.Conformance.CheckedAt = time.Unix(rep.Time, 0).UTC().Format(time.RFC3339)
			}
			for _, r := range rep.Results {
				if r.Status == "fail" {
					st.Conformance.Failures = append(st.Conformance.Failures, r.Timer)
				}
			}
			if rep.Markers != nil {
				st.Conformance.Markers = rep.Markers
			}
		}
	} else if st.SudoNoPass {
		why := "the host-apply role is not installed"
		if st.Conformance.TimerLoaded == "loaded" {
			why = fmt.Sprintf("the timer is %s, last triggered %q, next run %q; the service has no finished run recorded (%q), and a run by hand writes nothing",
				st.Conformance.TimerActive, st.Conformance.LastTriggered, st.Conformance.NextRun, st.Conformance.LastRunFinished)
		}
		st.Unavailable = append(st.Unavailable, "conformance: /var/lib/vps-conformance/last.json is absent: "+why)
	}
	return st, true
}

// Probe runs ProbeScript against alias.
func Probe(ctx context.Context, alias string) (State, runx.Result, bool) {
	r := Run(ctx, alias, ProbeScript)
	st, ok := ParseState(r.Output)
	return st, r, ok
}
