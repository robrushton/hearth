package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// from sends a sign-in from the given address.
func from(t *testing.T, s *server, addr, username, password string) int {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"`+username+`","password":"`+password+`"}`))
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	s.login(rec, req)
	return rec.Code
}

func TestClientAddress(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.9:1234":          "203.0.113.9",
		"[::ffff:203.0.113.9]:1234": "203.0.113.9",
		"[2001:db8:1:2:3:4:5:6]:99": "2001:db8:1:2::/64",
		"[fe80::1%eth0]:99":         "fe80::/64",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = in
		if got := clientIP(r); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestSignInLimits(t *testing.T) {
	s, h := authServer(t)
	register(t, s, h, "Ann") // from httptest's 192.0.2.1

	// Per address, and it outlives a restart (a new server on the same database).
	for range maxFails {
		if c := from(t, s, "198.51.100.1:1", "ann", "nope"); c != 401 {
			t.Fatalf("wrong password: %d", c)
		}
	}
	again := &server{cfg: s.cfg, db: s.db, hub: newHub()}
	if c := from(t, again, "198.51.100.1:1", "ann", "password123"); c != 429 {
		t.Fatalf("after %d wrong tries and a restart: %d", maxFails, c)
	}
	if c := from(t, s, "198.51.100.2:1", "ann", "password123"); c != 200 {
		t.Fatalf("another address: %d", c)
	}

	// Per account: guesses spread over many addresses.
	for range maxAccountFails {
		s.addFail(accountKey("Ann"))
	}
	if c := from(t, s, "198.51.100.3:1", "ANN", "password123"); c != 429 {
		t.Fatalf("a stranger's address: %d", c)
	}
	if c := from(t, s, "192.0.2.1:5", "ann", "password123"); c != 200 {
		t.Fatalf("an address she used before: %d", c)
	}
	// Old failures stop counting.
	s.db.Exec(`UPDATE auth_fails SET at = ?`, time.Now().Add(-2*time.Hour).UnixMilli())
	if c := from(t, s, "198.51.100.3:1", "ann", "password123"); c != 200 {
		t.Fatalf("later: %d", c)
	}
}

func TestRecoveryCode(t *testing.T) {
	s, h := authServer(t)
	register(t, s, h, "Ann")
	code := newCode()
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES (?, 'test', 0)`, code)
	bob := &tc{t: t, h: h}
	st, out := bob.do("POST", "/api/auth/register", credentials{Username: "bob", Password: "password123", Code: code})
	first, _ := out["recoveryCode"].(string)
	if st != 201 || len(first) != 23 || out["name"] != "bob" || out["recovery"] != true {
		t.Fatalf("sign-up: %d %v", st, out)
	}
	var stored string
	s.db.QueryRow(`SELECT group_concat(hash) FROM recovery_codes`).Scan(&stored)
	if strings.Contains(stored, normalizeCode(first)) {
		t.Fatal("codes must be stored hashed")
	}

	reset := func(code, pw string) (int, string) {
		c := &tc{t: t, h: h}
		st, out := c.do("POST", "/api/auth/reset", map[string]string{"code": code, "password": pw})
		next, _ := out["recoveryCode"].(string)
		return st, next
	}
	if st, _ := reset(first, "short"); st != 400 {
		t.Fatalf("short password: %d", st)
	}
	st, next := reset(strings.ToLower(first), "new password 1")
	if st != 200 || next == "" || next == first {
		t.Fatalf("recover: %d %q", st, next)
	}
	if st, _ := bob.do("GET", "/api/me", nil); st != 401 {
		t.Fatalf("old sessions must end: %d", st)
	}
	if st, _ := reset(first, "new password 2"); st != 403 {
		t.Fatalf("a used code: %d", st)
	}
	if c := from(t, s, "192.0.2.1:5", "bob", "new password 1"); c != 200 {
		t.Fatalf("new password: %d", c)
	}

	// A new one from the account dialog replaces it.
	b2 := &tc{t: t, h: h}
	b2.do("POST", "/api/auth/login", credentials{Username: "bob", Password: "new password 1"})
	if st, _ := b2.do("POST", "/api/me/recovery-code", map[string]string{"current": "wrong"}); st != 403 {
		t.Fatalf("wrong password: %d", st)
	}
	st, out = b2.do("POST", "/api/me/recovery-code", map[string]string{"current": "new password 1"})
	if st != 201 {
		t.Fatalf("new code: %d", st)
	}
	if st, _ := reset(next, "new password 3"); st != 403 {
		t.Fatalf("a replaced code: %d", st)
	}
	if st, _ := reset(out["code"].(string), "new password 3"); st != 200 {
		t.Fatalf("the new code: %d", st)
	}
}

func TestConsoleReset(t *testing.T) {
	s, h := authServer(t)
	register(t, s, h, "Ann")
	if err := s.consoleReset("nobody"); err == nil {
		t.Fatal("unknown username")
	}
	if err := s.consoleReset("ann"); err != nil {
		t.Fatal(err)
	}
	var code string
	s.db.QueryRow(`SELECT code FROM password_resets WHERE user = 'Ann'`).Scan(&code)
	c := &tc{t: t, h: h}
	if st, out := c.do("POST", "/api/auth/reset", map[string]string{"code": formatCode(code), "password": "another password"}); st != 200 || out["recoveryCode"] != nil {
		t.Fatalf("%d %v", st, out)
	}
}

func TestFormerNamesAreReserved(t *testing.T) {
	s, h := authServer(t)
	s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'Owner', 'from before accounts', 1), (1, 'Oldie', 'me too', 1)`)
	owner := register(t, s, h, "Owner") // the first account may have its own history
	register(t, s, h, "Bob")
	bobID := s.uidOf("Bob")
	s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'Bob', 'hi', 1)`)
	if st, _ := owner.do("DELETE", "/api/users/Bob", nil); st != 204 {
		t.Fatalf("kick: %d", st)
	}
	try := func(username, display string) int {
		code := newCode()
		s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES (?, 'test', 0)`, code)
		c := &tc{t: t, h: h}
		st, _ := c.do("POST", "/api/auth/register", credentials{Username: username, Password: "password123", Code: code, DisplayName: display})
		return st
	}
	if st := try("eve", "bob"); st != 409 {
		t.Fatalf("a kicked member's name: %d", st)
	}
	if st := try("eve", "Oldie"); st != 409 {
		t.Fatalf("a name from before accounts: %d", st)
	}
	if st := try("eve", "Eve"); st != 201 {
		t.Fatalf("a free name: %d", st)
	}
	if id := s.uidOf("Eve"); id <= bobID {
		t.Fatalf("Eve got account number %d; old mentions of Bob (%d) would point to her", id, bobID)
	}
	if st, _ := owner.do("PUT", "/api/me/name", map[string]string{"name": "Bob"}); st != 409 {
		t.Fatalf("renaming to it: %d", st)
	}
	if st, _ := owner.do("PUT", "/api/me/name", map[string]string{"name": "Boss"}); st != 200 {
		t.Fatalf("renaming: %d", st)
	}
	s.db.Exec(`DELETE FROM messages WHERE author = 'Bob'`) // as the 30-day clean-up would
	if st := try("bob2", "Bob"); st != 201 {
		t.Fatalf("free again: %d", st)
	}
}
