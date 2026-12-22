package remote

import "testing"

const manifestLive = "0123456789abcdef0123456789abcdef01234567"

func TestParseManifestKnownServices(t *testing.T) {
	raw := `{"schema":"backbar.version-manifest/1","written_at":"2026-12-22T08:00:00Z","host":"private-host","server_repo":{"live":"` + manifestLive + `"},"services":[{"service":"records","container":"/deploy-records-1","state":"running","image":"ghcr.io/private/records:main@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","pinned_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","revision":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","source":"https://private.example/repo","image_id":"secret-id"}],"gateways":[{"service":"auth","state":"running"}]}`
	m, ok := parseManifest(raw, manifestLive)
	if !ok || !m.ServicesKnown || m.WrittenAt != "2026-12-22T08:00:00Z" || len(m.Services) != 1 {
		t.Fatalf("parseManifest() = %#v, %v", m, ok)
	}
	s := m.Services[0]
	if s.Name != "records" || s.Container != "deploy-records-1" || s.Status != "running" || s.PinnedDigest != "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || s.Revision != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("service = %#v", s)
	}
}

func TestParseManifestUnavailableAndEmptyServicesDiffer(t *testing.T) {
	base := `{"schema":"backbar.version-manifest/1","written_at":"2026-12-22T08:00:00Z","server_repo":{"live":"` + manifestLive + `"},"services":`
	unknown, ok := parseManifest(base+`null}`, manifestLive)
	if !ok || unknown.ServicesKnown || unknown.Services != nil {
		t.Fatalf("null services = %#v, %v", unknown, ok)
	}
	empty, ok := parseManifest(base+`[]}`, manifestLive)
	if !ok || !empty.ServicesKnown || len(empty.Services) != 0 {
		t.Fatalf("empty services = %#v, %v", empty, ok)
	}
}

func TestParseManifestMixedMachineServices(t *testing.T) {
	goodDigest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	raw := `{"schema":"backbar.version-manifest/1","written_at":"2026-12-22T08:00:00Z","server_repo":{"live":"` + manifestLive + `"},"services":[` +
		`{"service":"db","container":"/deploy-db-1","state":"running","pinned_digest":null,"revision":null,"image":"hidden"},` +
		`{"service":"records","container":"/deploy-records-1","state":"running","pinned_digest":"` + goodDigest + `","revision":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},` +
		`{"service":"records","container":"/deploy-records-old","state":"exited","pinned_digest":"` + goodDigest + `","revision":"cccccccccccccccccccccccccccccccccccccccc"},` +
		`{"service":null,"state":"running","pinned_digest":null,"revision":null}]}`
	m, ok := parseManifest(raw, manifestLive)
	if !ok || !m.ServicesKnown || !m.ServicesPartial || len(m.Services) != 3 {
		t.Fatalf("parseManifest() = %#v, %v", m, ok)
	}
	if m.Services[0].Name != "db" || m.Services[0].PinnedDigest != "unknown" || m.Services[0].Revision != "unknown" {
		t.Fatalf("unavailable support service = %#v", m.Services[0])
	}
	if m.Services[1].Name != "records" || m.Services[1].Container != "deploy-records-1" || m.Services[1].PinnedDigest != goodDigest || m.Services[1].Revision != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("measured app service = %#v", m.Services[1])
	}
	if m.Services[2].Name != "records" || m.Services[2].Container != "deploy-records-old" || m.Services[2].Status != "exited" || m.Services[2].PinnedDigest != "unknown" {
		t.Fatalf("stopped service = %#v", m.Services[2])
	}
}

func TestParseManifestRejectsWrongReleaseAndMalformedRows(t *testing.T) {
	base := `{"schema":"backbar.version-manifest/1","written_at":"2026-12-22T08:00:00Z","server_repo":{"live":"` + manifestLive + `"},"services":[{"service":"records","state":"running","pinned_digest":"sha256:bad","revision":"r"}]}`
	for _, tc := range []struct{ raw, live string }{
		{base, "1123456789abcdef0123456789abcdef01234567"},
		{base, "bad"},
		{`{"schema":"wrong"}`, manifestLive},
		{`{not-json`, manifestLive},
		{`{"schema":"backbar.version-manifest/1","written_at":"raw text","server_repo":{"live":"` + manifestLive + `"},"services":[]}`, manifestLive},
	} {
		if m, ok := parseManifest(tc.raw, tc.live); ok || m != nil {
			t.Fatalf("parseManifest(%q, %q) = %#v, %v", tc.raw, tc.live, m, ok)
		}
	}
	m, ok := parseManifest(base, manifestLive)
	if !ok || !m.ServicesPartial || len(m.Services) != 1 || m.Services[0].PinnedDigest != "unknown" {
		t.Fatalf("malformed optional fields = %#v, %v", m, ok)
	}
}
