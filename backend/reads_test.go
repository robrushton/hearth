package main

import (
	"encoding/json"
	"fmt"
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

func mentionsOf(t *testing.T, c *tc, id int64) int {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/channels", nil)
	req.AddCookie(c.cookie)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	var list []Channel
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, ch := range list {
		if ch.ID == id {
			return ch.Mentions
		}
	}
	return -1
}

func TestUnreadChannels(t *testing.T) {
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	bob := register(t, s, h, "Bob")
	post := func(author string) int64 {
		res, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, ?, 'hi', 1)`, idOf(s, author))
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
	// Mentions are stored by account id: <@uid> for a person, <@&id> for a role.
	mention := func(content string) {
		if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, ?, ?, 1)`, idOf(s, "Ann"), content); err != nil {
			t.Fatal(err)
		}
	}
	bobID, annID := idOf(s, "Bob"), idOf(s, "Ann")
	if bobID == "" || annID == "" || bobID == annID {
		t.Fatalf("account ids: ann=%v bob=%v", annID, bobID)
	}
	mention(fmt.Sprintf("hey <@%v> look", bobID))
	mention(fmt.Sprintf("not you <@%v>", annID))
	mention("<@&2> admins only") // bob isn't an admin
	mention(everyoneMention + " all of you")
	// A reply to one of bob's messages counts too.
	bobsMsg, _ := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, ?, 'mine', 1)`, bobID)
	bobsID, _ := bobsMsg.LastInsertId()
	if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at, reply_to) VALUES (1, ?, 're', 1, ?)`, annID, bobsID); err != nil {
		t.Fatal(err)
	}
	if n := mentionsOf(t, bob, 1); n != 3 {
		t.Fatalf("mentions = %v, want 3 (own, @everyone, reply)", n)
	}
	if code, _ := bob.do("PUT", "/api/me/name", map[string]string{"name": "Robert"}); code != 200 {
		t.Fatalf("rename: %v", code)
	}
	if _, read := unreadOf(t, bob, 1); read != second {
		t.Fatalf("read position lost on rename: %v", read)
	}
	if n := mentionsOf(t, bob, 1); n != 3 || idOf(s, "Robert") != bobID {
		t.Fatalf("after rename: mentions = %v, id %v", n, idOf(s, "Robert"))
	}
	// Only people with Manage messages may ping @everyone.
	if got := s.checkMentions(bobID, "hi "+everyoneMention); got != "hi @everyone" {
		t.Fatalf("member @everyone: %q", got)
	}
	if got := s.checkMentions(idOf(s, "Ann"), "hi "+everyoneMention); got != "hi "+everyoneMention {
		t.Fatalf("admin @everyone: %q", got)
	}

}

func TestNotifyPrefs(t *testing.T) {
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	if p := s.notifyPrefsOf(idOf(s, "Ann"), 0); p.Muted || p.Level != "mentions" {
		t.Fatalf("defaults: %+v", p)
	}
	if code, _ := ann.do("PUT", "/api/me/notify", map[string]any{"channelId": 0, "level": "all"}); code != 200 {
		t.Fatalf("server level: %d", code)
	}
	if code, _ := ann.do("PUT", "/api/me/notify", map[string]any{"channelId": 1, "muted": true}); code != 200 {
		t.Fatalf("mute channel: %d", code)
	}
	if code, _ := ann.do("PUT", "/api/me/notify", map[string]any{"channelId": 1, "level": "all"}); code != 400 {
		t.Fatalf("channel level: %d, want 400", code)
	}
	if code, _ := ann.do("PUT", "/api/me/notify", map[string]any{"channelId": 0, "level": "loud"}); code != 400 {
		t.Fatalf("bad level: %d, want 400", code)
	}
	if p := s.notifyPrefsOf(idOf(s, "Ann"), 0); p.Level != "all" || p.Muted {
		t.Fatalf("server prefs: %+v", p)
	}
	_, me := ann.do("GET", "/api/me", nil)
	if n := me["notify"].(map[string]any); n["level"] != "all" || me["id"] != idOf(s, "Ann") {
		t.Fatalf("me: %v", me)
	}
	req := httptest.NewRequest("GET", "/api/channels", nil)
	req.AddCookie(ann.cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var list []Channel
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) == 0 || !list[0].Muted {
		t.Fatalf("channel 1 not muted: %+v", list)
	}
}

func TestOldMentionsMoveToIDs(t *testing.T) {
	dir := t.TempDir()
	db, err := openDB(dir + "/chat.db")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users(name, username, pass_hash, salt, created_at) VALUES ('Ada Lovelace', 'ada', x'00', x'00', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'x', 'hi <@Ada Lovelace>!', 1);
DELETE FROM settings WHERE key = 'mentions_by_id'`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openDB(dir + "/chat.db") // runs the migration again
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var uid int64
	var content string
	_ = db.QueryRow(`SELECT uid FROM users WHERE username = 'ada'`).Scan(&uid)
	_ = db.QueryRow(`SELECT content FROM messages`).Scan(&content)
	if uid == 0 || content != fmt.Sprintf("hi <@%d>!", uid) {
		t.Fatalf("uid %d, content %q", uid, content)
	}
}
