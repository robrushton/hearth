package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateCheck(t *testing.T) {
	tag, status, asked := "v0.10.0", 200, ""
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"tag_name": %q}`, tag)
	}))
	defer gh.Close()
	v, repo, api := version, updateRepo, updateAPI
	defer func() { version, updateRepo, updateAPI = v, repo, api }()
	version, updateRepo, updateAPI = "0.9.2", "someone/hearth", gh.URL

	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	conn := func(name string) *client {
		c := &client{user: idOf(s, name), send: make(chan []byte, 8)}
		s.hub.clients[c] = struct{}{}
		return c
	}
	cAdmin, cBob := conn("Admin"), conn("Bob")
	told := func(c *tc) any {
		_, me := c.do("GET", "/api/me", nil)
		return me["serverUpdate"]
	}

	if err := s.checkForUpdate(); err != nil {
		t.Fatal(err)
	}
	if asked != "/repos/someone/hearth/releases/latest" {
		t.Fatalf("asked for %s", asked)
	}
	up, _ := told(admin).(map[string]any)
	if up["version"] != "0.10.0" || up["current"] != "0.9.2" || up["url"] != "https://github.com/someone/hearth/releases/tag/v0.10.0" {
		t.Fatalf("admin is told %v", up)
	}
	if x := told(bob); x != nil {
		t.Fatalf("Bob is told %v", x)
	}
	if len(cAdmin.send) != 1 || len(cBob.send) != 0 || !strings.Contains(string(<-cAdmin.send), "server_update") {
		t.Fatal("only admins' apps should hear about it")
	}
	if _ = s.checkForUpdate(); len(cAdmin.send) != 0 {
		t.Fatal("told twice about the same version")
	}

	// GitHub being unreachable or odd keeps what we knew.
	status = 500
	if s.checkForUpdate() == nil || told(admin) == nil {
		t.Fatal("after an error")
	}
	status, tag = 200, "nightly<script>"
	if s.checkForUpdate() == nil || told(admin) == nil {
		t.Fatal("after a release that isn't a version")
	}
	for _, same := range []string{"v0.9.2", "v0.9.1", "v0.8.9"} {
		tag = same
		if err := s.checkForUpdate(); err != nil || told(admin) != nil {
			t.Fatalf("%s isn't newer than 0.9.2: %v", same, err)
		}
	}

	// When not to look at all.
	s.cfg.CheckForUpdates = true
	if !s.checksForUpdates() {
		t.Fatal("a released build should look")
	}
	s.cfg.CheckForUpdates = false
	if s.checksForUpdates() {
		t.Fatal("turned off in hearth.json")
	}
	s.cfg.CheckForUpdates, version = true, "dev"
	if s.checksForUpdates() {
		t.Fatal("dev build")
	}
	version, updateRepo = "0.9.2", ""
	if s.checksForUpdates() {
		t.Fatal("no repo")
	}
	if !defaultFileConfig().CheckForUpdates {
		t.Fatal("on unless hearth.json says otherwise")
	}
}
