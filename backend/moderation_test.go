package main

import (
	"fmt"
	"testing"
)

func TestModeration(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	mod := register(t, s, h, "Mod")
	bob := register(t, s, h, "Bob")
	_, role := admin.do("POST", "/api/roles", map[string]any{"name": "Mods", "perms": PermKickMembers | PermMoveMembers})
	if code, _ := admin.do("PUT", fmt.Sprintf("/api/users/"+idOf(s, "Mod")+"/roles/%v", role["id"]), nil); code != 204 && code != 200 {
		t.Fatalf("give role: %d", code)
	}

	// Server mute takes the microphone away.
	if code, _ := bob.do("PUT", "/api/users/"+idOf(s, "Mod")+"/server-mute", map[string]bool{"muted": true}); code != 403 {
		t.Fatalf("member mute: %d, want 403", code)
	}
	if code, _ := mod.do("PUT", "/api/users/"+idOf(s, "Admin")+"/server-mute", map[string]bool{"muted": true}); code != 403 {
		t.Fatalf("mod mutes admin: %d, want 403", code)
	}
	if code, _ := mod.do("PUT", "/api/users/"+idOf(s, "Bob")+"/server-mute", map[string]bool{"muted": true}); code != 204 {
		t.Fatalf("mute: %d", code)
	}
	for _, src := range s.publishSources(idOf(s, "Bob"), 3) {
		if src.String() == "MICROPHONE" {
			t.Fatal("server-muted Bob can still publish his mic")
		}
	}
	mod.do("PUT", "/api/users/"+idOf(s, "Bob")+"/server-mute", map[string]bool{"muted": false})
	if s.serverMuted(idOf(s, "Bob")) {
		t.Fatal("unmute didn't stick")
	}

	// Moving needs the person to be in voice.
	if code, _ := mod.do("POST", "/api/users/"+idOf(s, "Bob")+"/move", map[string]int64{"channelId": 3}); code != 409 {
		t.Fatalf("move when not in voice: %d, want 409", code)
	}
	if code, _ := mod.do("POST", "/api/users/"+idOf(s, "Bob")+"/move", map[string]int64{"channelId": 1}); code != 404 {
		t.Fatalf("move to a text channel: %d, want 404", code)
	}

	// Kick removes the account; messages stay.
	if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'Bob', 'bye', 1)`); err != nil {
		t.Fatal(err)
	}
	if code, _ := mod.do("DELETE", "/api/users/"+idOf(s, "Mod"), nil); code != 400 {
		t.Fatalf("kick yourself: %d, want 400", code)
	}
	if code, _ := bob.do("DELETE", "/api/users/"+idOf(s, "Mod"), nil); code != 403 {
		t.Fatalf("member kicks: %d, want 403", code)
	}
	if code, _ := mod.do("DELETE", "/api/users/"+idOf(s, "Bob"), nil); code != 204 {
		t.Fatalf("kick: %d", code)
	}
	if code, _ := bob.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("kicked member still signed in: %d", code)
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE author = 'Bob'`).Scan(&n)
	if n != 1 {
		t.Fatalf("kicked member's messages: %d, want 1", n)
	}
	if code, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/login", map[string]string{"username": "Bob", "password": "password123"}); code != 401 {
		t.Fatalf("kicked member can sign in: %d", code)
	}
}
