package main

import (
	"fmt"
	"testing"
)

func TestStarterChannels(t *testing.T) {
	db, err := openDB(t.TempDir() + "/chat.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name, kind FROM channels ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var n, k string
		_ = rows.Scan(&n, &k)
		got = append(got, k+":"+n)
	}
	if fmt.Sprint(got) != "[text:general voice:General]" {
		t.Fatalf("starter channels = %v", got)
	}
}

func TestCreateAndDeleteChannels(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	member := register(t, s, h, "Guest")

	code, made := owner.do("POST", "/api/channels", map[string]string{"name": "Movie Night", "kind": "text"})
	if code != 201 || made["name"] != "movie-night" {
		t.Fatalf("create text: %d %v", code, made)
	}
	if code, _ := owner.do("POST", "/api/channels", map[string]string{"name": "Chill", "kind": "voice"}); code != 201 {
		t.Fatalf("create voice: %d", code)
	}
	if code, _ := member.do("POST", "/api/channels", map[string]string{"name": "nope", "kind": "text"}); code != 403 {
		t.Fatalf("member create: %d, want 403", code)
	}

	id := int64(made["id"].(float64))
	if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (?, 'Owner', 'hi', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if code, _ := member.do("DELETE", fmt.Sprintf("/api/channels/%d", id), nil); code != 403 {
		t.Fatalf("member delete: %d, want 403", code)
	}
	if code, _ := owner.do("DELETE", fmt.Sprintf("/api/channels/%d", id), nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var left int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ?`, id).Scan(&left)
	if left != 0 {
		t.Fatalf("%d messages left in deleted channel", left)
	}
	if code, _ := owner.do("DELETE", fmt.Sprintf("/api/channels/%d", id), nil); code != 404 {
		t.Fatalf("delete again: %d, want 404", code)
	}
	// Starter and voice channels can go too, but never the last text channel.
	for _, chID := range []int64{1, 3, 4} {
		if code, _ := owner.do("DELETE", fmt.Sprintf("/api/channels/%d", chID), nil); code != 204 {
			t.Fatalf("delete channel %d: %d", chID, code)
		}
	}
	if code, _ := owner.do("DELETE", "/api/channels/2", nil); code != 409 {
		t.Fatalf("delete last text channel: %d, want 409", code)
	}
}
