package main

import (
	"strconv"
	"testing"
)

func TestThreads(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	carol := register(t, s, h, "Carol")

	root, err := s.insertMessage(Message{ChannelID: 1, AuthorID: idOf(s, "Bob"), Content: "who's up for a game tonight?"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/messages/" + strconv.FormatInt(root.ID, 10) + "/thread"
	code, th := bob.do("POST", path, map[string]string{"name": ""})
	if code != 201 || th["name"] != "who's up for a game tonight?" || th["parentId"] != float64(1) {
		t.Fatalf("start thread: %d %v", code, th)
	}
	tid := int64(th["id"].(float64))
	// Starting it again gives the same thread.
	if code, again := carol.do("POST", path, map[string]string{"name": "other"}); code != 200 || again["id"] != th["id"] {
		t.Fatalf("second start: %d %v", code, again)
	}
	// Messages in it count on the starting message.
	for range 2 {
		if _, err := s.insertMessage(Message{ChannelID: tid, AuthorID: idOf(s, "Carol"), Content: "me!"}); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := s.getMessage(root.ID)
	if m.Thread == nil || m.Thread.ID != tid || m.Thread.Count != 2 || m.Thread.LastAt == 0 {
		t.Fatalf("thread ref %+v", m.Thread)
	}
	if code, one := carol.do("GET", "/api/messages/"+strconv.FormatInt(root.ID, 10), nil); code != 200 || one["thread"] == nil {
		t.Fatalf("get message: %d %v", code, one)
	}
	// No threads inside threads.
	inner, _ := s.insertMessage(Message{ChannelID: tid, AuthorID: idOf(s, "Carol"), Content: "nested?"})
	if code, _ := carol.do("POST", "/api/messages/"+strconv.FormatInt(inner.ID, 10)+"/thread", map[string]string{}); code != 400 {
		t.Fatalf("thread in a thread: %d, want 400", code)
	}
	// Renaming: whoever wrote its first message (Carol here) or Manage channels.
	tpath := "/api/channels/" + strconv.FormatInt(tid, 10) + "/thread"
	if code, _ := bob.do("PATCH", tpath, map[string]string{"name": "Game night"}); code != 403 {
		t.Fatalf("bob renames: %d, want 403", code)
	}
	if code, r := carol.do("PATCH", tpath, map[string]string{"name": "Game night"}); code != 200 || r["name"] != "Game night" {
		t.Fatalf("carol renames: %d %v", code, r)
	}

	// A thread in a private channel is as private as the channel.
	res, _ := s.db.Exec(`INSERT INTO channels(name, kind, private) VALUES ('staff', 'text', 1)`)
	staff, _ := res.LastInsertId()
	s.reloadAuthz()
	secret, _ := s.insertMessage(Message{ChannelID: staff, AuthorID: idOf(s, "Admin"), Content: "plans"})
	code, st := admin.do("POST", "/api/messages/"+strconv.FormatInt(secret.ID, 10)+"/thread", map[string]string{"name": "Plans"})
	if code != 201 {
		t.Fatalf("admin thread: %d", code)
	}
	stid := int64(st["id"].(float64))
	if s.canSee(idOf(s, "Bob"), stid) || !s.canSee(idOf(s, "Admin"), stid) || !s.canSee(idOf(s, "Bob"), tid) {
		t.Fatal("thread visibility should follow the parent channel")
	}
	if code, _ := bob.do("POST", "/api/messages/"+strconv.FormatInt(secret.ID, 10)+"/thread", map[string]string{}); code != 404 {
		t.Fatalf("bob threads a hidden message: %d, want 404", code)
	}
	var list []Channel
	bob.getJSON("/api/channels", &list)
	for _, c := range list {
		if c.ID == stid {
			t.Fatal("bob's channel list has the private thread")
		}
	}

	// Deleting a channel deletes its threads.
	if code, _ := admin.do("DELETE", "/api/channels/"+strconv.FormatInt(staff, 10), nil); code != 204 {
		t.Fatalf("delete channel: %d", code)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM channels WHERE id = ?`, stid).Scan(&n)
	if n != 0 {
		t.Fatal("thread outlived its channel")
	}
	// Same for General and the game-night thread.
	if code, _ := admin.do("DELETE", "/api/channels/1", nil); code != 204 {
		t.Fatalf("delete general: %d", code)
	}
	if s.db.QueryRow(`SELECT COUNT(*) FROM channels WHERE parent_id != 0`).Scan(&n); n != 0 {
		t.Fatalf("%d threads left", n)
	}
}
