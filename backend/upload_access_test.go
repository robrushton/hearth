package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestUploadAccess(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	eve := register(t, s, h, "Eve")
	get := func(c *tc, path string) int {
		req := httptest.NewRequest("GET", path, nil)
		if c != nil {
			req.AddCookie(c.cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	file := func(letter string) string {
		name := ""
		for len(name) < 24 {
			name += letter
		}
		name += ".png"
		if err := os.WriteFile(filepath.Join(s.cfg.DataDir, "uploads", name), []byte("img"), 0o644); err != nil {
			t.Fatal(err)
		}
		return "/uploads/" + name
	}
	post := func(channel int64, url string) {
		t.Helper()
		if _, err := s.insertMessage(Message{ChannelID: channel, AuthorID: idOf(s, "Bob"), ImageURL: url}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(what, url string, wantAdmin, wantBob, wantEve int) {
		t.Helper()
		if a, b, e, none := get(admin, url), get(bob, url), get(eve, url), get(nil, url); a != wantAdmin || b != wantBob || e != wantEve || none != 401 {
			t.Errorf("%s: admin %d bob %d eve %d signed out %d", what, a, b, e, none)
		}
	}

	public := file("a")
	post(1, public)
	check("public channel", public, 200, 200, 200)

	// Not in a message yet: only the uploader.
	fresh := file("b")
	if err := s.rememberUpload(fresh, idOf(s, "Bob")); err != nil {
		t.Fatal(err)
	}
	check("not posted yet", fresh, 404, 200, 404)

	if code, _ := admin.do("PUT", "/api/channels/2/access", map[string]any{"private": true, "roles": []int64{}}); code >= 300 {
		t.Fatalf("private: %d", code)
	}
	private := file("c")
	post(2, private)
	check("private channel", private, 200, 404, 404)

	code, dm := bob.do("POST", "/api/dms", map[string]any{"user": idOf(s, "Eve")})
	if code >= 300 {
		t.Fatalf("dm: %d %v", code, dm)
	}
	direct := file("d")
	post(int64(dm["id"].(float64)), direct)
	check("direct message, not even admins", direct, 404, 200, 200)

	avatar := file("e")
	s.db.Exec(`UPDATE users SET avatar = ? WHERE uid = ?`, avatar, idOf(s, "Bob"))
	check("profile picture", avatar, 200, 200, 200)

	// Posting a file you can't open doesn't open it, and avatars aren't yours to post.
	for url, want := range map[string]bool{fresh: false, private: false, direct: true, public: true, avatar: false,
		"/uploads/../chat.db": false, "/uploads/": false, "": false, "https://example.com/a.png": false} {
		if got := s.mayPost(idOf(s, "Eve"), url); got != want {
			t.Errorf("Eve may post %q: %v, want %v", url, got, want)
		}
	}

	// Nothing but the files themselves: no list, no way out of the folder, even
	// with a message (from an older version) that points there.
	post(1, "/uploads/../chat.db")
	for _, p := range []string{"/uploads/", "/uploads/..%2Fchat.db", "/uploads/%2e%2e%5cchat.db", "/uploads/ffffffffffffffffffffffff.png"} {
		if code := get(admin, p); code != 404 {
			t.Errorf("%s: %d, want 404", p, code)
		}
	}
}
