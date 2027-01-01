package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/twitchtv/twirp"
	"google.golang.org/protobuf/encoding/protojson"
)

// Who is in voice comes from LiveKit, which tells us when people join, leave
// and share their screen (webhooks), and is asked for the full list now and
// then in case one got lost. What apps say about themselves is only used with
// an external LiveKit that hasn't been set up to call us.

// callMember is one connection to a call, as LiveKit reports it.
type callMember struct {
	channel  int64
	user     string          // account id
	session  string          // public tag, never the session cookie
	joinedAt int64           // unix millis
	screens  map[string]bool // screen share track ids
}

// inCall is someone in a voice channel.
type inCall struct {
	user    string
	channel int64
}

// inVoice lists who is in which voice channel. Call with h.mu held.
func (h *hub) inVoice() []inCall {
	var out []inCall
	seen := map[inCall]bool{}
	add := func(v inCall) {
		if v.channel != 0 && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if h.callsLive {
		for _, m := range h.calls {
			add(inCall{m.user, m.channel})
		}
		return out
	}
	for c := range h.clients {
		add(inCall{c.user, c.voice})
	}
	return out
}

// dropFromCall forgets that user is in channel, ahead of LiveKit saying so.
// Call with h.mu held.
func (h *hub) dropFromCall(user string, channel int64) {
	for sid, m := range h.calls {
		if m.channel == channel && m.user == user {
			delete(h.calls, sid)
		}
	}
	for c := range h.clients {
		if c.voice == channel && c.user == user {
			c.voice, c.sharing = 0, false
		}
	}
}

func channelOfRoom(room string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(room, "voice-"), 10, 64)
	return id, err == nil && roomName(id) == room
}

// ---------- webhooks ----------

// startWebhookListener opens a loopback-only port for the bundled LiveKit to
// call, and returns the URL. (Our main port may use a certificate LiveKit
// wouldn't trust.)
func (s *server) startWebhookListener() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.liveKitWebhook), ReadHeaderTimeout: 10 * time.Second}
	go func() { log.Printf("livekit webhooks: %v", srv.Serve(ln)) }()
	return fmt.Sprintf("http://%s/", ln.Addr()), nil
}

// POST /api/livekit/webhook, signed by LiveKit with our API key.
func (s *server) liveKitWebhook(w http.ResponseWriter, r *http.Request) {
	ev, err := s.readWebhook(http.MaxBytesReader(w, r.Body, 1<<20), r.Header.Get("Authorization"))
	if err != nil {
		httpErr(w, 401, "bad signature")
		return
	}
	s.hub.mu.Lock()
	first := !s.hub.callsLive
	s.hub.callsLive = true
	s.hub.mu.Unlock()
	if first {
		go s.reconcileCalls() // an external LiveKit may have calls going already
	}
	s.applyWebhook(ev)
	w.WriteHeader(200)
}

// readWebhook checks that LiveKit signed the body: the token is made with our
// secret and holds the body's hash.
func (s *server) readWebhook(body io.Reader, token string) (*livekit.WebhookEvent, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	v, err := auth.ParseAPIToken(token)
	if err != nil {
		return nil, err
	}
	if v.APIKey() != s.cfg.LiveKitKey {
		return nil, errors.New("wrong api key")
	}
	_, claims, err := v.Verify(s.cfg.LiveKitSecret)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(b)
	if subtle.ConstantTimeCompare([]byte(claims.Sha256), []byte(base64.StdEncoding.EncodeToString(sum[:]))) != 1 {
		return nil, errors.New("the body doesn't match its signature")
	}
	ev := &livekit.WebhookEvent{}
	return ev, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, ev)
}

func (s *server) applyWebhook(ev *livekit.WebhookEvent) {
	ch, ok := channelOfRoom(ev.GetRoom().GetName())
	p := ev.GetParticipant()
	if !ok || p == nil {
		return
	}
	sid := p.GetSid()
	h := s.hub
	h.mu.Lock()
	h.callsSeq++
	changed := true
	joined := false
	switch ev.Event {
	case "participant_joined":
		if h.calls[sid] == nil {
			h.calls[sid] = &callMember{channel: ch, user: p.Identity, session: p.Metadata, joinedAt: p.JoinedAtMs, screens: map[string]bool{}}
			joined = true
		}
	case "participant_left", "participant_connection_aborted":
		delete(h.calls, sid)
	case "track_published", "track_unpublished":
		m := h.calls[sid]
		if m == nil || ev.GetTrack().GetSource() != livekit.TrackSource_SCREEN_SHARE {
			changed = false
		} else if ev.Event == "track_published" {
			m.screens[ev.Track.Sid] = true
		} else {
			delete(m.screens, ev.Track.Sid)
		}
	default:
		changed = false
	}
	h.mu.Unlock()
	if joined && (!s.mayBeInCall(p.Identity, ch) || !s.validCallSession(p.Identity, p.Metadata)) {
		// A pass from before they were kicked or lost access.
		h.mu.Lock()
		h.dropFromCall(p.Identity, ch)
		h.mu.Unlock()
		go s.lkRemove(ch, p.Identity)
	} else if joined {
		s.oneCallAtATime(p.Identity, sid)
	}
	if changed {
		s.broadcastState()
	}
}

// LiveKit exposes participant metadata to the room. Only include a tag
// derived from the random session, never a credential.
func callSession(token string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("hearth-voice:"+token)))
}

func (s *server) validCallSession(user, tag string) bool {
	rows, err := s.db.Query(`SELECT token FROM sessions WHERE user = ? AND expires_at > ?`, user, time.Now().UnixMilli())
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var token string
		if rows.Scan(&token) == nil && callSession(token) == tag {
			return true
		}
	}
	return false
}

// Check outside the hub lock. A logout on one device must not end the
// same account's call on another device.
func (s *server) checkCallSessions(user string) {
	s.hub.mu.Lock()
	calls := map[string]*callMember{}
	for sid, m := range s.hub.calls {
		if user == "" || user == m.user {
			calls[sid] = m
		}
	}
	s.hub.mu.Unlock()
	for sid, m := range calls {
		if s.validCallSession(m.user, m.session) {
			continue
		}
		s.hub.mu.Lock()
		current := s.hub.calls[sid] == m
		if current {
			delete(s.hub.calls, sid)
			s.hub.callsSeq++
		}
		s.hub.mu.Unlock()
		if current {
			go s.lkRemove(m.channel, m.user)
			s.broadcastState()
		}
	}
}

func (s *server) mayBeInCall(user string, channel int64) bool {
	_, ok := s.findUser(user)
	return ok && s.canSee(user, channel) && s.can(user, PermConnect)
}

// How long moving between channels may take before being in two of them counts
// as being on two devices.
var twoCallsGrace = 2 * time.Second

// oneCallAtATime ends user's call in any other channel once they've joined one
// on another device. (In the same channel, LiveKit replaces the older one.)
func (s *server) oneCallAtATime(user, sid string) {
	time.AfterFunc(twoCallsGrace, func() {
		s.hub.mu.Lock()
		var old []int64
		if now := s.hub.calls[sid]; now != nil {
			for _, m := range s.hub.calls {
				if m.user == user && m.channel != now.channel && m.joinedAt < now.joinedAt {
					old = append(old, m.channel)
				}
			}
		}
		s.hub.mu.Unlock()
		for _, ch := range old {
			s.hub.sendTo(user, event{Type: "voice_elsewhere", ChannelID: ch}) // that app leaves by itself
			time.AfterFunc(twoCallsGrace, func() {
				s.hub.mu.Lock()
				still := false
				for _, m := range s.hub.calls {
					still = still || (m.channel == ch && m.user == user)
				}
				_, here := s.hub.calls[sid]
				s.hub.mu.Unlock()
				if still && here {
					s.lkRemove(ch, user)
				}
			})
		}
	})
}

// ---------- the full list ----------

// resetCalls empties the list, for when the bundled LiveKit stops.
func (s *server) resetCalls() {
	s.hub.mu.Lock()
	s.hub.calls = map[string]*callMember{}
	s.hub.callsSeq++
	s.hub.mu.Unlock()
	s.broadcastState()
}

func (s *server) runCallReconcile() {
	for range time.Tick(30 * time.Second) {
		s.hub.mu.Lock()
		live := s.hub.callsLive
		s.hub.mu.Unlock()
		if live {
			s.reconcileCalls()
		}
	}
}

// reconcileCalls replaces the list with LiveKit's own, unless something
// changed while we were asking (the next round will catch up).
func (s *server) reconcileCalls() {
	s.hub.mu.Lock()
	seq := s.hub.callsSeq
	s.hub.mu.Unlock()
	calls, err := s.fetchCalls()
	if err != nil {
		return // LiveKit is down or restarting
	}
	s.hub.mu.Lock()
	if s.hub.callsSeq != seq {
		s.hub.mu.Unlock()
		return
	}
	changed := len(calls) != len(s.hub.calls)
	for sid, m := range calls {
		old := s.hub.calls[sid]
		changed = changed || old == nil || len(old.screens) != len(m.screens)
	}
	s.hub.calls = calls
	s.hub.mu.Unlock()
	s.checkCallSessions("")
	if changed {
		s.broadcastState()
	}
}

func (s *server) fetchCalls() (map[string]*callMember, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rs, ctx, err := s.lkClient(ctx, &auth.VideoGrant{RoomList: true})
	if err != nil {
		return nil, err
	}
	rooms, err := rs.ListRooms(ctx, &livekit.ListRoomsRequest{})
	if err != nil {
		return nil, err
	}
	calls := map[string]*callMember{}
	for _, room := range rooms.Rooms {
		ch, ok := channelOfRoom(room.Name)
		if !ok {
			continue
		}
		rs, rctx, err := s.lkClient(ctx, &auth.VideoGrant{RoomAdmin: true, Room: room.Name})
		if err != nil {
			return nil, err
		}
		list, err := rs.ListParticipants(rctx, &livekit.ListParticipantsRequest{Room: room.Name})
		if err != nil {
			if te, ok := err.(twirp.Error); ok && te.Code() == twirp.NotFound {
				continue // it just ended
			}
			return nil, err
		}
		for _, p := range list.Participants {
			m := &callMember{channel: ch, user: p.Identity, session: p.Metadata, joinedAt: p.JoinedAtMs, screens: map[string]bool{}}
			for _, t := range p.Tracks {
				if t.Source == livekit.TrackSource_SCREEN_SHARE {
					m.screens[t.Sid] = true
				}
			}
			calls[p.Sid] = m
		}
	}
	return calls, nil
}
