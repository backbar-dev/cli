package remote

import (
	"regexp"
	"strings"
	"testing"
)

// The programs a script sent to a server may start. Each reads only.
var readOnly = map[string]bool{
	"echo": true, "readlink": true, "sed": true, "systemctl": true, "cat": true,
	"tr": true, "journalctl": true, "grep": true, "tail": true, "cut": true,
	"true": true, "[": true, "if": true, "then": true, "else": true, "fi": true,
}

var (
	segment = regexp.MustCompile(`\$\(|\||;|&&|\n`)
	quoted  = regexp.MustCompile(`'[^']*'`)
)

// TestScriptsAreReadOnly checks every command word in the fixed scripts, and
// that sudo appears only as "sudo -n" (or "$S", which is "sudo -n") before a
// reading program.
func TestScriptsAreReadOnly(t *testing.T) {
	for name, script := range map[string]string{"ping": PingScript, "probe": ProbeScript} {
		// Single-quoted text is data (sed and grep patterns), never a command.
		script = quoted.ReplaceAllString(script, "'Q'")
		for _, seg := range segment.Split(script, -1) {
			words := strings.Fields(strings.Trim(strings.TrimSpace(seg), ")\""))
			for len(words) > 0 && (words[0] == "if" || words[0] == "then" || words[0] == "else") {
				words = words[1:]
			}
			if len(words) == 0 {
				continue
			}
			w := words[0]
			if strings.Contains(w, "=") && !strings.HasPrefix(w, "\"") { // S="sudo -n"
				if !strings.HasPrefix(w, `S=`) {
					t.Errorf("%s: unexpected assignment %q", name, seg)
				}
				continue
			}
			if w == "sudo" || w == "$S" {
				if w == "sudo" && (len(words) < 2 || words[1] != "-n") {
					t.Errorf("%s: sudo without -n: %q", name, seg)
				}
				rest := words[1:]
				if w == "sudo" {
					rest = words[2:]
				}
				if len(rest) == 0 || !map[string]bool{"cat": true, "journalctl": true, "true": true}[rest[0]] {
					t.Errorf("%s: sudo before something other than cat, journalctl or true: %q", name, seg)
				}
				continue
			}
			if !readOnly[w] {
				t.Errorf("%s: %q is not on the read-only list (in %q)", name, w, seg)
			}
		}
		for _, bad := range []string{">", "rm ", "mv ", "tee", "docker", "systemctl start", "systemctl restart", "--force"} {
			if strings.Contains(strings.ReplaceAll(script, "2>/dev/null", ""), bad) {
				t.Errorf("%s script contains %q", name, bad)
			}
		}
	}
}

func TestParseState(t *testing.T) {
	c := strings.Repeat("ab", 20)
	out := "backbar_probe=1\ndeploy_link=/opt/deploy-releases/" + c + "\nunit_ActiveState=inactive\nunit_Result=success\nsudo=0\nconformance=\ndeploy_line=vps-deploy: the probes failed and the deploy changed no image or hook; rolling back to the previous release abc.\nbackbar_probe_end=1\n"
	st, ok := ParseState(out)
	if !ok || !st.ReleaseTree || st.LiveCommit != c || st.LastOutcome != "rolled_back" || st.SudoNoPass {
		t.Fatalf("%+v", st)
	}
	if len(st.Unavailable) == 0 {
		t.Error("sudo refused, but nothing is reported unavailable")
	}
	if _, ok := ParseState("Welcome to Ubuntu\n"); ok {
		t.Error("a banner parsed as a probe")
	}
	st, _ = ParseState("backbar_probe=1\ndeploy_link=\nbackbar_probe_end=1\n")
	if st.ReleaseTree {
		t.Error("an empty link read as a release tree")
	}
}

func TestOutcome(t *testing.T) {
	for line, want := range map[string]string{
		"vps-deploy-probes: 9 site(s) answered as their access rules declare.":   "probes_passed",
		"vps-deploy: HEAD is not a verified signed commit — refusing to deploy.": "failed",
		"vps-deploy: abc is held after a rollback; not deploying it.":            "held",
		"": "unknown",
	} {
		if got := Outcome(line); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

func TestConformanceAbsentExplainsTheTimer(t *testing.T) {
	out := "backbar_probe=1\nsudo=1\nconf_timer_LoadState=loaded\nconf_timer_ActiveState=active\nconf_timer_LastTriggerUSec=Sat 2026-12-05 13:05:23 UTC\nconf_timer_NextElapseUSecRealtime=Mon 2026-12-07 07:36:19 UTC\nconf_unit_ExecMainExitTimestamp=\nbackbar_probe_end=1\n"
	st, _ := ParseState(out)
	if st.Conformance.Available || st.Conformance.TimerActive != "active" || st.Conformance.NextRun == "" {
		t.Fatalf("%+v", st.Conformance)
	}
	joined := strings.Join(st.Unavailable, "\n")
	if !strings.Contains(joined, "next run") || strings.Contains(joined, "not installed") {
		t.Errorf("unavailable does not explain the timer: %s", joined)
	}
}
