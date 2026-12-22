package main

import "testing"

func TestPasswords(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob") // username "bob", password from register()

	login := func(user, pass string) int {
		c := &tc{t: t, h: h}
		code, _ := c.do("POST", "/api/auth/login", map[string]string{"username": user, "password": pass})
		return code
	}
	// Change your own password: needs the current one.
	if code, _ := bob.do("PUT", "/api/me/password", map[string]string{"current": "wrong-password", "password": "brand-new-pass"}); code != 403 {
		t.Fatalf("wrong current: %d, want 403", code)
	}
	if code, _ := bob.do("PUT", "/api/me/password", map[string]string{"current": "password123", "password": "short"}); code != 400 {
		t.Fatalf("short password: %d, want 400", code)
	}
	if code, _ := bob.do("PUT", "/api/me/password", map[string]string{"current": "password123", "password": "brand-new-pass"}); code != 204 {
		t.Fatalf("change: %d", code)
	}
	if code, _ := bob.do("GET", "/api/me", nil); code != 200 {
		t.Fatalf("the session that changed it should stay signed in: %d", code)
	}
	if login("Bob", "password123") != 401 || login("Bob", "brand-new-pass") != 200 {
		t.Fatal("password didn't change")
	}

	// Reset codes: admins only.
	if code, _ := bob.do("POST", "/api/users/"+idOf(s, "Admin")+"/password-reset", nil); code != 403 {
		t.Fatalf("member reset: %d, want 403", code)
	}
	code, out := admin.do("POST", "/api/users/"+idOf(s, "Bob")+"/password-reset", nil)
	if code != 201 || out["code"] == "" {
		t.Fatalf("make reset: %d %v", code, out)
	}
	anon := &tc{t: t, h: h}
	if code, _ := anon.do("POST", "/api/auth/reset", map[string]string{"code": "AAAA-AAAA", "password": "whatever-123"}); code != 403 {
		t.Fatalf("bad code: %d, want 403", code)
	}
	if code, me := anon.do("POST", "/api/auth/reset", map[string]string{"code": out["code"].(string), "password": "reset-pass-123"}); code != 200 || me["name"] != "Bob" {
		t.Fatalf("reset: %d %v", code, me)
	}
	if code, _ := bob.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("old sessions should be signed out after a reset: %d", code)
	}
	if login("Bob", "reset-pass-123") != 200 {
		t.Fatal("reset password doesn't work")
	}
	if code, _ := anon.do("POST", "/api/auth/reset", map[string]string{"code": out["code"].(string), "password": "again-again"}); code != 403 {
		t.Fatalf("reused code: %d, want 403", code)
	}
}
