package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDirectMessages(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	ann := register(t, s, h, "Ann")
	bob := register(t, s, h, "Bob")
	conn := func(name string) *client {
		c := &client{user: idOf(s, name), send: make(chan []byte, 256)}
		s.hub.clients[c] = struct{}{}
		return c
	}
	cAdmin, cAnn, cBob := conn("Admin"), conn("Ann"), conn("Bob")
	got := func(c *client) string {
		var b strings.Builder
		for {
			select {
			case m := <-c.send:
				b.Write(m)
			default:
				return b.String()
			}
		}
	}
	list := func(c *tc, path string) string {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(c.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return fmt.Sprint(rec.Code, rec.Body.String())
	}

	if st, _ := ann.do("POST", "/api/dms", map[string]string{"user": idOf(s, "Ann")}); st != 400 {
		t.Fatalf("with yourself: %d", st)
	}
	if st, _ := ann.do("POST", "/api/dms", map[string]string{"user": "999"}); st != 404 {
		t.Fatalf("with nobody: %d", st)
	}
	if st, _ := ann.do("POST", "/api/dms", map[string]string{"user": "0" + idOf(s, "Ann")}); st != 400 {
		t.Fatalf("with yourself, written differently: %d", st)
	}
	st, out := ann.do("POST", "/api/dms", map[string]string{"user": idOf(s, "Bob")})
	if st != 201 {
		t.Fatalf("start: %d %v", st, out)
	}
	id := int64(out["id"].(float64))
	if st, out := bob.do("POST", "/api/dms", map[string]string{"user": idOf(s, "Ann")}); st != 200 || int64(out["id"].(float64)) != id {
		t.Fatalf("from the other side it must be the same one: %d %v", st, out)
	}

	s.handleClientMsg(cAnn, clientMsg{Type: "send", ChannelID: id, Content: "secret plans"})
	s.handleClientMsg(cAnn, clientMsg{Type: "typing", ChannelID: id})
	if x := got(cBob); !strings.Contains(x, "secret plans") {
		t.Fatalf("Bob got %s", x)
	}
	if x := got(cAdmin); x != "" {
		t.Fatalf("an admin got %s", x)
	}
	var msg int64
	s.db.QueryRow(`SELECT id FROM messages WHERE channel_id = ?`, id).Scan(&msg)

	// Nothing leads an administrator there.
	p := fmt.Sprintf("/api/channels/%d", id)
	for _, path := range []string{"/api/channels", "/api/search?q=secret", p + "/messages", fmt.Sprintf("/api/search?q=secret&channel=%d", id), fmt.Sprintf("/api/messages/%d", msg)} {
		if x := list(admin, path); strings.Contains(x, "secret") || strings.Contains(x, "dm") {
			t.Fatalf("admin %s: %s", path, x)
		}
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"DELETE", p, nil},
		{"PUT", p + "/access", map[string]any{"private": false}},
		{"PUT", p + "/read", map[string]any{"messageId": msg}},
		{"POST", fmt.Sprintf("/api/messages/%d/thread", msg), map[string]any{}},
		{"PUT", "/api/layout", map[string]any{"channels": []map[string]any{{"id": id, "categoryId": 0}}}},
	} {
		if st, _ := admin.do(c.method, c.path, c.body); st != 404 {
			t.Errorf("admin %s %s: %d", c.method, c.path, st)
		}
	}
	for _, typ := range []string{"send", "edit", "delete", "react", "pin", "typing"} {
		s.handleClientMsg(cAdmin, clientMsg{Type: typ, ChannelID: id, MessageID: msg, Content: "x", Emoji: "👍", On: true})
	}
	if x := got(cBob); x != "" {
		t.Fatalf("an admin changed something: %s", x)
	}

	// Bob's side: unread, and every message counts like a mention.
	var chans []Channel
	body := strings.TrimPrefix(list(bob, "/api/channels"), "200 ")
	body = body[strings.Index(body, "["):]
	if err := json.Unmarshal([]byte(body), &chans); err != nil {
		t.Fatal(err)
	}
	var dm *Channel
	for i := range chans {
		if chans[i].ID == id {
			dm = &chans[i]
		}
	}
	if dm == nil || dm.Mentions != 1 || dm.LastAt == 0 || len(dm.DM) != 2 || dm.DM[0].Name != "Ann" {
		t.Fatalf("Bob's list: %+v", dm)
	}
	if x := list(bob, "/api/search?q=secret"); !strings.Contains(x, "secret plans") {
		t.Fatalf("search: %s", x)
	}
	// Either may pin; neither may delete the other's message.
	s.handleClientMsg(cBob, clientMsg{Type: "pin", MessageID: msg, On: true})
	if x := got(cAnn); !strings.Contains(x, "pinnedBy") {
		t.Fatalf("pin: %s", x)
	}
	s.handleClientMsg(cBob, clientMsg{Type: "delete", MessageID: msg})
	if x := got(cBob); !strings.Contains(x, "your own messages") {
		t.Fatalf("delete: %s", x)
	}

	// It follows a new name.
	if st, _ := ann.do("PUT", "/api/me/name", map[string]string{"name": "Anna"}); st != 200 {
		t.Fatal("rename")
	}
	if !s.canSee(idOf(s, "Anna"), id) || s.canSee(idOf(s, "Admin"), id) {
		t.Fatal("who may see it after a rename")
	}

	// One leaves: the other keeps it, but can't write. Both gone: it's deleted.
	admin.do("DELETE", "/api/users/"+idOf(s, "Anna"), nil)
	got(cBob)
	s.handleClientMsg(cBob, clientMsg{Type: "send", ChannelID: id, Content: "still there?"})
	if x := got(cBob); !strings.Contains(x, "Anna isn't on this server") {
		t.Fatalf("writing to someone gone: %s", x)
	}
	if x := list(bob, p+"/messages"); !strings.Contains(x, "secret plans") {
		t.Fatalf("history: %s", x)
	}
	admin.do("DELETE", "/api/users/"+idOf(s, "Bob"), nil)
	var n int
	s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM channels WHERE dm = 1) + (SELECT COUNT(*) FROM messages) + (SELECT COUNT(*) FROM dm_members)`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows left behind", n)
	}
}

func TestDMDoesntCountAsAServerChannel(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	register(t, s, h, "Ann")
	admin.do("POST", "/api/dms", map[string]string{"user": idOf(s, "Ann")})
	if st, _ := admin.do("DELETE", "/api/channels/2", nil); st != 204 {
		t.Fatalf("second-to-last text channel: %d", st)
	}
	if st, _ := admin.do("DELETE", "/api/channels/1", nil); st != 409 {
		t.Fatalf("last text channel: %d", st)
	}
}
