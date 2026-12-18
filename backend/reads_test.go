package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// unreadOf lists the channels as c sees them and returns lastMessage/lastRead for one.
func unreadOf(t *testing.T, c *tc, id int64) (last, read int64) {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/channels", nil)
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var list []Channel
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for _, ch := range list {
		if ch.ID == id {
			return ch.LastMessage, ch.LastRead
		}
	}
	t.Fatalf("channel %d not listed", id)
	return
}

func TestUnreadChannels(t *testing.T) {
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	bob := register(t, s, h, "Bob")
	post := func(author string) int64 {
		res, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, ?, 'hi', 1)`, author)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return id
	}

	first := post("Ann")
	if last, _ := unreadOf(t, ann, 1); last != 0 {
		t.Fatalf("own message counts as unread: last=%d", last)
	}
	if last, read := unreadOf(t, bob, 1); last != first || read != 0 {
		t.Fatalf("bob: last=%d read=%d, want %d/0", last, read, first)
	}
	second := post("Ann")
	if code, _ := bob.do("PUT", "/api/channels/1/read", map[string]int64{"messageId": second}); code != 204 {
		t.Fatalf("mark read: %d", code)
	}
	// An older position from another window doesn't move it back.
	bob.do("PUT", "/api/channels/1/read", map[string]int64{"messageId": first})
	if last, read := unreadOf(t, bob, 1); last != second || read != second {
		t.Fatalf("after read: last=%d read=%d, want %d/%d", last, read, second, second)
	}
	if code, _ := bob.do("PUT", "/api/channels/999/read", map[string]int64{"messageId": 1}); code != 404 {
		t.Fatalf("unknown channel: %d, want 404", code)
	}
	if code, _ := bob.do("PUT", "/api/me/name", map[string]string{"name": "Robert"}); code != 200 {
		t.Fatalf("rename: %d", code)
	}
	if _, read := unreadOf(t, bob, 1); read != second {
		t.Fatalf("read position lost on rename: %d", read)
	}
}
