package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"google.golang.org/protobuf/encoding/protojson"
)

func hook(event, room, name, sid string, joined int64, track *livekit.TrackInfo) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{Event: event, Room: &livekit.Room{Name: room},
		Participant: &livekit.ParticipantInfo{Identity: name, Sid: sid, JoinedAtMs: joined}, Track: track}
}

func TestWebhookSignature(t *testing.T) {
	s, _ := authServer(t)
	s.cfg.LiveKitKey, s.cfg.LiveKitSecret = "key", strings.Repeat("s", 32)
	body, _ := protojson.Marshal(hook("room_started", "voice-2", "", "", 0, nil))
	post := func(key, secret, signed string) int {
		sum := sha256.Sum256([]byte(signed))
		tok, err := auth.NewAccessToken(key, secret).SetValidFor(time.Minute).SetSha256(base64.StdEncoding.EncodeToString(sum[:])).ToJWT()
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/", strings.NewReader(string(body)))
		req.Header.Set("Authorization", tok)
		rec := httptest.NewRecorder()
		s.liveKitWebhook(rec, req)
		return rec.Code
	}
	if c := post("key", strings.Repeat("x", 32), string(body)); c != 401 {
		t.Fatalf("wrong secret: %d", c)
	}
	if c := post("other", s.cfg.LiveKitSecret, string(body)); c != 401 {
		t.Fatalf("wrong key: %d", c)
	}
	if c := post("key", s.cfg.LiveKitSecret, "something else"); c != 401 {
		t.Fatalf("changed body: %d", c)
	}
	if s.hub.callsLive {
		t.Fatal("an unsigned call must not switch presence over")
	}
	if c := post("key", s.cfg.LiveKitSecret, string(body)); c != 200 || !s.hub.callsLive {
		t.Fatalf("signed: %d", c)
	}
}

func TestVoicePresenceFromLiveKit(t *testing.T) {
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	join := func(room, sid string, when int64) {
		ev := hook("participant_joined", room, idOf(s, "Ann"), sid, when, nil)
		ev.Participant.Metadata = callSession(ann.cookie.Value)
		s.applyWebhook(ev)
	}
	register(t, s, h, "Bob")
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM channels WHERE kind = 'voice'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	room := roomName(id)
	s.hub.callsLive = true
	liar := &client{user: idOf(s, "Bob"), voice: id, sharing: true, send: make(chan []byte, 64)}
	s.hub.clients[liar] = struct{}{}

	if v, sh, _ := s.hub.snapshot(); len(v) != 0 || len(sh) != 0 {
		t.Fatalf("an app's own claim counts: %v %v", v, sh)
	}
	join(room, "PA_1", 1)
	// The same person reconnecting: the new one may be reported before the old one leaves.
	join(room, "PA_2", 2)
	s.applyWebhook(hook("participant_left", room, idOf(s, "Ann"), "PA_1", 1, nil))
	screen := &livekit.TrackInfo{Sid: "TR_1", Source: livekit.TrackSource_SCREEN_SHARE}
	s.applyWebhook(hook("track_published", room, idOf(s, "Ann"), "PA_2", 2, screen))
	if v, sh, _ := s.hub.snapshot(); len(v[id]) != 1 || len(sh[id]) != 1 {
		t.Fatalf("joined and sharing: %v %v", v, sh)
	}
	if s.hub.voiceChannelOf(idOf(s, "Ann")) != id {
		t.Fatal("voiceChannelOf")
	}
	s.applyWebhook(hook("track_unpublished", room, idOf(s, "Ann"), "PA_2", 2, screen))
	s.applyWebhook(hook("participant_left", room, idOf(s, "Ann"), "PA_2", 2, nil))
	if v, sh, _ := s.hub.snapshot(); len(v) != 0 || len(sh) != 0 {
		t.Fatalf("left: %v %v", v, sh)
	}
	// Someone kicked, using a pass from before.
	s.applyWebhook(hook("participant_joined", room, idOf(s, "Ghost"), "PA_3", 1, nil))
	// Not one of our rooms.
	join("other-1", "PA_4", 1)
	if v, _, _ := s.hub.snapshot(); len(v) != 0 {
		t.Fatalf("shouldn't be in voice: %v", v)
	}
}

func TestSecondDeviceInAnotherChannel(t *testing.T) {
	defer func(d time.Duration) { twoCallsGrace = d }(twoCallsGrace)
	twoCallsGrace = 20 * time.Millisecond
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	join := func(room, sid string, when int64) {
		ev := hook("participant_joined", room, idOf(s, "Ann"), sid, when, nil)
		ev.Participant.Metadata = callSession(ann.cookie.Value)
		s.applyWebhook(ev)
	}
	res, _ := s.db.Exec(`INSERT INTO channels(name, kind) VALUES ('Two', 'voice')`)
	two, _ := res.LastInsertId()
	var one int64
	s.db.QueryRow(`SELECT MIN(id) FROM channels WHERE kind = 'voice'`).Scan(&one)
	c := &client{user: idOf(s, "Ann"), send: make(chan []byte, 64)}
	s.hub.clients[c] = struct{}{}
	s.hub.callsLive = true
	told := func() bool {
		time.Sleep(60 * time.Millisecond)
		for {
			select {
			case b := <-c.send:
				if strings.Contains(string(b), "voice_elsewhere") {
					return strings.Contains(string(b), `"channelId":`+roomName(one)[len("voice-"):])
				}
			default:
				return false
			}
		}
	}
	// Switching channel on one device: the old call ends within the grace time.
	join(roomName(one), "A", 1)
	join(roomName(two), "B", 2)
	s.applyWebhook(hook("participant_left", roomName(one), idOf(s, "Ann"), "A", 1, nil))
	if told() {
		t.Fatal("moving channel counted as two devices")
	}
	s.applyWebhook(hook("participant_left", roomName(two), idOf(s, "Ann"), "B", 2, nil))
	// Two devices.
	join(roomName(one), "C", 3)
	join(roomName(two), "D", 4)
	if !told() {
		t.Fatal("the older device wasn't told")
	}
}

func TestWebSocketOriginAndReadSync(t *testing.T) {
	s, h := authServer(t)
	ann := register(t, s, h, "Ann")
	register(t, s, h, "Bob")
	h.(*http.ServeMux).HandleFunc("GET /ws", s.serveWS)
	ts := httptest.NewServer(h)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dial := func(origin string) (*websocket.Conn, error) {
		hd := http.Header{"Cookie": {ann.cookie.Name + "=" + ann.cookie.Value}}
		if origin != "" {
			hd.Set("Origin", origin)
		}
		c, _, err := websocket.Dial(ctx, ts.URL+"/ws", &websocket.DialOptions{HTTPHeader: hd})
		return c, err
	}
	for _, o := range []string{"http://localhost:5173", "https://evil.example"} {
		if c, err := dial(o); err == nil {
			c.CloseNow()
			t.Fatalf("origin %s let in", o)
		}
	}
	s.cfg.Dev = true
	c, err := dial("http://localhost:5173")
	if err != nil {
		t.Fatalf("dev: %v", err)
	}
	c.CloseNow()
	s.cfg.Dev = false

	c, err = dial(ts.URL)
	if err != nil {
		t.Fatalf("own origin: %v", err)
	}
	defer c.CloseNow()
	res, _ := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'Bob', 'hi', 1)`)
	msg, _ := res.LastInsertId()
	ann.do("PUT", "/api/channels/1/read", map[string]int64{"messageId": msg})
	for {
		var e event
		if err := wsjson.Read(ctx, c, &e); err != nil {
			t.Fatalf("no channel_read: %v", err)
		}
		if e.Type == "channel_read" {
			if e.ChannelID != 1 || e.MessageID != msg {
				t.Fatalf("%+v", e)
			}
			return
		}
	}
}
