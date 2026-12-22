package remote

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const retryLive = "775964858ad00ee2babc78ff732430bfec9acb0a"
const retryOther = "064d4ecd88ce6c7712ad0c4dee2c63e7e6816b74"

func retryProbe(manifestLive, decisionsLive, manifestTime, decisionsTime string, sudo string) string {
	return fmt.Sprintf(`backbar_probe=1
release_commit=%s
sudo=%s
manifest={"schema":"backbar.version-manifest/1","written_at":"%s","server_repo":{"live":"%s"},"services":[]}
decisions={"schema":1,"commit":"%s","written_at":"%s","copies":[]}
backbar_probe_end=1
`, retryLive, sudo, manifestTime, manifestLive, decisionsLive, decisionsTime)

}

func TestRunStatusRetriesOnlyCompleteMismatch(t *testing.T) {
	tests := []struct {
		name          string
		first, second string
		wantCalls     int
		wantOutput    string
	}{
		{"consecutive writes", retryProbe(retryLive, retryLive, "2026-12-22T08:00:00Z", "2026-12-22T07:59:00Z", "1"), retryProbe(retryLive, retryLive, "2026-12-22T08:00:00Z", "2026-12-22T08:00:00Z", "1"), 2, `"written_at":"2026-12-22T08:00:00Z","copies":[]`},
		{"capture mismatch fixed", retryProbe(retryOther, retryOther, "2026-12-22T08:00:00Z", "2026-12-22T08:00:00Z", "1"), retryProbe(retryLive, retryLive, "2026-12-22T08:01:00Z", "2026-12-22T08:01:00Z", "1"), 2, "2026-12-22T08:01:00Z"},
		{"retry failure preserves first", retryProbe(retryLive, retryOther, "2026-12-22T08:00:00Z", "2026-12-22T08:00:00Z", "1"), "", 2, "2026-12-22T08:00:00Z"},
		{"no sudo does not retry", retryProbe(retryOther, retryOther, "2026-12-22T08:00:00Z", "2026-12-22T08:00:00Z", "0"), "unused", 1, ""},
		{"missing report does not retry", "backbar_probe=1\nrelease_commit=" + retryLive + "\nsudo=1\nbackbar_probe_end=1\n", "unused", 1, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("1", tc.first)
			write("2", tc.second)
			stub := filepath.Join(dir, "ssh")
			write("ssh", `#!/bin/sh
n=$(cat "$COUNT" 2>/dev/null || echo 0)
n=$((n+1))
echo "$n" > "$COUNT"
if [ "$n" = 2 ] && [ "$FAIL_SECOND" = 1 ]; then exit 255; fi
cat "$DIR/$n"
`)
			if err := os.Chmod(stub, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("BACKBAR_SSH", stub)
			t.Setenv("COUNT", filepath.Join(dir, "count"))
			t.Setenv("DIR", dir)
			if tc.name == "retry failure preserves first" {
				t.Setenv("FAIL_SECOND", "1")
			}
			r := RunStatus(context.Background(), "fixture-admin")
			count, _ := os.ReadFile(filepath.Join(dir, "count"))
			if strings.TrimSpace(string(count)) != strconv.Itoa(tc.wantCalls) {
				t.Fatalf("calls = %q, want %d", count, tc.wantCalls)
			}
			if tc.wantOutput != "" && !strings.Contains(r.Output, tc.wantOutput) {
				t.Fatalf("returned output did not preserve/select expected capture: %s", r.Output)
			}
		})
	}
}
