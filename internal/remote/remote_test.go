package remote

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The programs a script sent to a server may start. Each reads only.
var readOnly = map[string]bool{
	"printf": true, "echo": true, "readlink": true, "sed": true, "systemctl": true, "cat": true,
	"tr": true, "head": true, "journalctl": true, "grep": true, "tail": true, "cut": true,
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
	for name, script := range map[string]string{"ping": PingScript, "probe": ProbeScript, "status": StatusScript} {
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
			if name == "status" && strings.TrimSpace(seg) == "elif summary=" {
				continue // exit status and output of the exact summary read below
			}
			if strings.Contains(w, "=") && !strings.HasPrefix(w, "\"") { // S="sudo -n"
				if !strings.HasPrefix(w, `S=`) {
					t.Errorf("%s: unexpected assignment %q", name, seg)
				}
				continue
			}
			// Plain deployd status can change the journal. Only this exact read is allowed.
			if name == "status" && strings.TrimSpace(seg) == "sudo -n /usr/local/sbin/vps-deployd status --summary 2>/dev/null)" {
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

func TestSummaryReadExit(t *testing.T) {
	// Run the fixed suffix with an ordinary file in place of the installed
	// binary. The stub never starts deployd or reads a real service file.
	const stub = `S="sudo -n"
sudo() {
    [ "$2" = /usr/local/sbin/vps-deployd ] || return 1
    [ "$SUMMARY_EXIT" != 0 ] || printf '{}\n'
    return "$SUMMARY_EXIT"
}
`
	suffix := strings.Replace(strings.TrimPrefix(StatusScript, probeStart),
		"[ ! -f /usr/local/sbin/vps-deployd ]", `[ ! -f "$FIXTURE" ]`, 1)
	for _, exit := range []string{"missing", "0", "1", "2"} {
		path := filepath.Join(t.TempDir(), "fixture")
		if exit != "missing" {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("sh", "-c", stub+suffix)
		cmd.Env = append(os.Environ(), "FIXTURE="+path, "SUMMARY_EXIT="+exit)
		raw, err := cmd.Output()
		fields := Parse(string(raw))
		if err != nil || fields["attempt_exit"] != exit || (fields["attempt"] == "{}") != (exit == "0") || fields["backbar_probe_end"] != "1" {
			t.Fatalf("summary %s: %q %v", exit, raw, err)
		}
	}
}

func TestStatusScriptBoundsEachJSONRead(t *testing.T) {
	const prefix = `{"padding":"`
	const suffix = `"}`
	exact := prefix + "é" + strings.Repeat("x", statusJSONLimit-len(prefix+"é"+suffix)) + suffix
	const fixture = `S="sudo -n"
sudo() {
    if [ "$#" = 4 ] && [ "$1" = -n ] && [ "$2" = /usr/local/sbin/vps-deployd ] && [ "$3" = status ] && [ "$4" = --summary ]; then
        cat "$FIXTURE_DIR/attempt"
        return
    fi
    [ "$#" = 3 ] && [ "$1" = -n ] && [ "$2" = cat ] || return 1
    case "$3" in
        /var/lib/vps-deploy/version-manifest.json) cat "$FIXTURE_DIR/manifest" ;;
        /var/lib/vps-deploy/decision-report.json) cat "$FIXTURE_DIR/decisions" ;;
        /var/lib/vps-notify/job-results/freshness.json) cat "$FIXTURE_DIR/freshness" ;;
        *) return 1 ;;
    esac
}
`
	keys := []string{"manifest", "decisions", "freshness", "attempt"}
	for _, overflow := range keys {
		t.Run(overflow, func(t *testing.T) {
			dir := t.TempDir()
			for _, key := range keys {
				payload := "\r\n" + exact
				if key == overflow {
					payload += "\t "
				}
				if err := os.WriteFile(filepath.Join(dir, key), []byte(payload+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// Only run the status suffix. The fixture intercepts every sudo read.
			suffix := strings.Replace(strings.TrimPrefix(StatusScript, probeStart),
				"[ ! -f /usr/local/sbin/vps-deployd ]", `[ ! -f "$FIXTURE_DIR/attempt" ]`, 1)
			cmd := exec.Command("sh", "-c", fixture+suffix)
			cmd.Env = append(os.Environ(), "FIXTURE_DIR="+dir)
			raw, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			_, line, found := strings.Cut(string(raw), overflow+"=")
			if !found {
				t.Fatalf("%s field missing from script output", overflow)
			}
			payload, _, _ := strings.Cut(line, "\n")
			valid := json.Valid([]byte(payload))
			if len(payload) != statusJSONLimit+1 || !valid {
				t.Fatalf("%s overflow: length %d, valid JSON %v", overflow, len(payload), valid)
			}
			fields := Parse(string(raw))
			if fields["attempt_exit"] != "0" {
				t.Fatalf("missing summary read result %q", fields["attempt_exit"])
			}
			if fields["backbar_probe_end"] != "1" {
				t.Fatal("an overlong read prevented the probe from finishing")
			}
			for _, key := range keys {
				payload, ok := fields[key]
				if key == overflow {
					if ok {
						t.Errorf("overlong %s was accepted", key)
					}
				} else if !ok || payload != exact {
					t.Errorf("%s at the limit: length %d, present %v", key, len(payload), ok)
				}
			}
		})
	}
}

func TestParseDropsOverlongStatusLineAndKeepsFollowingFields(t *testing.T) {
	out := "manifest={}" + strings.Repeat(" ", 4<<20) + "\n" +
		"decisions={}\nfreshness={}\nbackbar_probe_end=1\n"
	fields := Parse(out)
	if _, ok := fields["manifest"]; ok || fields["decisions"] != "{}" ||
		fields["freshness"] != "{}" || fields["backbar_probe_end"] != "1" {
		t.Fatal("the oversized manifest should be absent and the other fields should remain")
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

func TestOutcomeAfterFailedChecks(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"vps-deployd: verification failed (external HTTPS). The deploy is live and has not been rolled back, because the local probes passed and only they roll a deploy back.", "failed"},
		{"vps-deployd: verification failed (local). The deploy is live and has not been rolled back, because the results of the checks after it could not be recorded.", "failed"},
		{"vps-deployd: the new release 064d4ec failed (health), so vps-deploy rolled it back and the previous release 7759648 is live again.", "rolled_back"},
	} {
		if got := Outcome(tc.line); got != tc.want {
			t.Errorf("%q gave %q, want %q", tc.line, got, tc.want)
		}
	}
}
