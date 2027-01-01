package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestSessionLifetime(t *testing.T) {
	for _, action := range []string{"logout", "expiry", "change", "reset", "kick"} {
		t.Run(action, func(t *testing.T) {
			s, h := authServer(t)
			mux := h.(*http.ServeMux)
			mux.HandleFunc("POST /api/auth/logout", s.logout)
			mux.HandleFunc("GET /ws", s.serveWS)
			ts := httptest.NewServer(h)
			defer ts.Close()
			admin := register(t, s, h, "Owner")
			member := register(t, s, h, "Member")
			uid := idOf(s, "Member")
			device := &tc{t: t, h: h}
			if code, _ := device.do("POST", "/api/auth/login", credentials{Username: "Member", Password: "password123"}); code != 200 {
				t.Fatalf("login %d", code)
			}
			if action == "expiry" {
				if _, err := s.db.Exec(`UPDATE sessions SET expires_at=? WHERE token=?`, time.Now().Add(600*time.Millisecond).UnixMilli(), member.cookie.Value); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			dial := func(c *tc) *websocket.Conn {
				conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {c.cookie.Name + "=" + c.cookie.Value}}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { conn.CloseNow() })
				var e event
				if err := wsjson.Read(ctx, conn, &e); err != nil || e.Type != "state" {
					t.Fatalf("initial state %v %v", e, err)
				}
				return conn
			}
			first, second, other := dial(member), dial(member), dial(device)
			tag := callSession(member.cookie.Value)
			if action == "logout" {
				tag = callSession(device.cookie.Value)
			}
			s.hub.mu.Lock()
			s.hub.callsLive = true
			s.hub.mu.Unlock()
			call := hook("participant_joined", "voice-3", uid, "member-call", 1, nil)
			call.Participant.Metadata = tag
			s.applyWebhook(call)
			if s.hub.voiceChannelOf(uid) != 3 {
				t.Fatal("call never started")
			}
			switch action {
			case "logout":
				if code, _ := member.do("POST", "/api/auth/logout", nil); code != 200 {
					t.Fatal(code)
				}
			case "reset":
				if err := s.setPassword(uid, "replacement", ""); err != nil {
					t.Fatal(err)
				}
			case "change":
				if err := s.setPassword(uid, "replacement", device.cookie.Value); err != nil {
					t.Fatal(err)
				}
			case "kick":
				if code, _ := admin.do("DELETE", "/api/users/"+uid, nil); code != 204 {
					t.Fatal(code)
				}
			}
			closed := func(conn *websocket.Conn) {
				t.Helper()
				for {
					var e event
					if err := wsjson.Read(ctx, conn, &e); err != nil {
						if ctx.Err() != nil {
							t.Fatalf("socket still connected: %v", err)
						}
						return
					}
				}
			}
			closed(first)
			closed(second)
			if action == "reset" || action == "kick" {
				closed(other)
			} else {
				if err := wsjson.Write(ctx, other, clientMsg{Type: "send", ChannelID: 1, Content: "still here", RequestID: "test"}); err != nil {
					t.Fatal(err)
				}
				for {
					var e event
					if err := wsjson.Read(ctx, other, &e); err != nil {
						t.Fatal(err)
					}
					if e.Type == "saved" {
						break
					}
				}
			}
			if action == "logout" {
				if s.hub.voiceChannelOf(uid) != 3 {
					t.Fatal("unrelated device lost its call")
				}
			} else {
				deadline := time.Now().Add(time.Second)
				for s.hub.voiceChannelOf(uid) != 0 && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if s.hub.voiceChannelOf(uid) != 0 {
					t.Fatal("revoked call still present")
				}
			}
		})
	}
}

func TestSlowClientResync(t *testing.T) {
	for _, send := range []func(*hub){
		func(h *hub) { h.broadcast(event{}) },
		func(h *hub) { h.broadcastIf(event{}, func(c *client) bool { return true }) },
		func(h *hub) { h.sendTo("ada", event{}) },
		func(h *hub) { h.sendToVoice(7, event{}) },
	} {
		h := newHub()
		ctx, cancel := context.WithCancel(context.Background())
		slow := &client{user: "ada", voice: 7, send: make(chan []byte, 64), close: cancel}
		fast := &client{user: "ada", voice: 7, send: make(chan []byte, 1), close: func() { t.Fatal("closed healthy client") }}
		h.clients[slow] = struct{}{}
		h.clients[fast] = struct{}{}
		for i := 0; i <= cap(slow.send); i++ {
			if ctx.Err() != nil {
				t.Fatal("disconnected before overflow")
			}
			send(h)
			if len(fast.send) != 1 {
				t.Fatal("missed delivery")
			}
			<-fast.send
		}
		if ctx.Err() == nil {
			cancel()
			t.Fatal("silently lost an event")
		}
		cancel()
	}
}
