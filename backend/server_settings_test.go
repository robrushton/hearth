package main

import "testing"

func TestServerName(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Owner")
	member := register(t, s, h, "Guest")

	if _, cfg := (&tc{t: t, h: h}).do("GET", "/api/config", nil); cfg["serverName"] != defaultServerName {
		t.Fatalf("default name = %v", cfg["serverName"])
	}
	if code, _ := member.do("PUT", "/api/server/name", map[string]string{"name": "Mine now"}); code != 403 {
		t.Fatalf("member rename: %d, want 403", code)
	}
	for _, bad := range []string{"", " x ", "bad\x07name", "this name is far too long to fit in the sidebar header"} {
		if code, _ := admin.do("PUT", "/api/server/name", map[string]string{"name": bad}); code != 400 {
			t.Fatalf("rename to %q: %d, want 400", bad, code)
		}
	}
	if code, out := admin.do("PUT", "/api/server/name", map[string]string{"name": "  The   Fireside  "}); code != 200 || out["name"] != "The Fireside" {
		t.Fatalf("rename: %d %v", code, out)
	}
	if _, cfg := member.do("GET", "/api/config", nil); cfg["serverName"] != "The Fireside" {
		t.Fatalf("after rename = %v", cfg["serverName"])
	}
}
