package main

import "testing"

func TestAFKChannel(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	hasMic := func(ch int64) bool {
		for _, src := range s.publishSources(idOf(s, "Bob"), ch) {
			if src.String() == "MICROPHONE" {
				return true
			}
		}
		return false
	}
	if s.afkChannel() != 0 || s.afkMinutes() != defaultAFKMinutes {
		t.Fatal("AFK should start off")
	}
	if code, _ := bob.do("PUT", "/api/server/afk", map[string]int64{"channelId": 4, "minutes": 5}); code != 403 {
		t.Fatalf("member sets AFK: %d, want 403", code)
	}
	if code, _ := admin.do("PUT", "/api/server/afk", map[string]int64{"channelId": 1, "minutes": 5}); code != 400 {
		t.Fatalf("text channel as AFK: %d, want 400", code)
	}
	if code, _ := admin.do("PUT", "/api/server/afk", map[string]int64{"channelId": 4, "minutes": 0}); code != 400 {
		t.Fatalf("0 minutes: %d, want 400", code)
	}
	if code, _ := admin.do("PUT", "/api/server/afk", map[string]int64{"channelId": 4, "minutes": 5}); code != 204 {
		t.Fatalf("set AFK: %d", code)
	}
	if s.afkChannel() != 4 || s.afkMinutes() != 5 {
		t.Fatalf("afk = %d / %d", s.afkChannel(), s.afkMinutes())
	}
	if hasMic(4) || !hasMic(3) {
		t.Fatal("mic should be off in the AFK channel only")
	}
	// Deleting the channel turns AFK off.
	if _, err := s.db.Exec(`DELETE FROM channels WHERE id = 4`); err != nil {
		t.Fatal(err)
	}
	if s.afkChannel() != 0 {
		t.Fatal("deleted AFK channel still set")
	}
}
