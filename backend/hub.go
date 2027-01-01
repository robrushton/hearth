package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// event is every message the server pushes over the WebSocket.
type event struct {
	RequestID  string             `json:"requestId,omitempty"`
	Type       string             `json:"type"` // people are account ids in all of these
	Channel    *Channel           `json:"channel,omitempty"`
	Message    *Message           `json:"message,omitempty"`
	Voice      map[int64][]string `json:"voice,omitempty"`
	Sharing    map[int64][]string `json:"sharing,omitempty"` // who is screen sharing, per voice channel
	Online     []string           `json:"online,omitempty"`
	ChannelID  int64              `json:"channelId,omitempty"`
	MessageID  int64              `json:"messageId,omitempty"`
	User       string             `json:"user,omitempty"`
	To         string             `json:"to,omitempty"` // user_renamed: the new name
	Error      string             `json:"error,omitempty"`
	ServerName string             `json:"serverName,omitempty"` // server_updated
	Avatar     *string            `json:"avatar,omitempty"`     // avatar_changed: new URL, "" when removed
	On         bool               `json:"on,omitempty"`         // server_mute: muted or not
	SoundID    int64              `json:"soundId,omitempty"`    // sound_play
}

// clientMsg is every message a client sends over the WebSocket.
type clientMsg struct {
	SenderID  string `json:"senderId"` // optional assertion, never used as identity
	RequestID string `json:"requestId"`
	Type      string `json:"type"` // send | edit | delete | react | pin | typing | voice_join | voice_leave | voice_share
	ChannelID int64  `json:"channelId"`
	MessageID int64  `json:"messageId"` // for edit / delete / react / pin
	ReplyTo   int64  `json:"replyTo"`   // for send: id of the message being replied to
	Emoji     string `json:"emoji"`     // for react
	On        bool   `json:"on"`        // for react / pin: add (true) or remove
	Content   string `json:"content"`
	ImageURL  string `json:"imageUrl"`
	Sharing   bool   `json:"sharing"`
}

type client struct {
	user    string // account id
	token   string // session cookie this connection signed in with
	close   func() // ends the connection (signed out, password changed, kicked)
	voice   int64  // voice channel id, 0 when not in voice
	sharing bool   // screen sharing in that voice channel
	send    chan []byte
}

// A lost event would leave an apparently connected client with stale state.
// Cancel only that socket so the client reconnects and fetches a fresh snapshot.
func (c *client) enqueue(b []byte) {
	select {
	case c.send <- b:
	default:
		if c.close != nil {
			c.close()
		}
	}
}

type hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	// Who is in a call according to LiveKit, by connection id. callsLive: LiveKit
	// reports to us, so this is what counts. callsSeq goes up with every report.
	calls     map[string]*callMember
	callsLive bool
	callsSeq  int
}

func newHub() *hub { return &hub{clients: map[*client]struct{}{}, calls: map[string]*callMember{}} }

func (h *hub) broadcast(e event) {
	b, _ := json.Marshal(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		c.enqueue(b)
	}
}

// addUnique appends user to m[ch] unless it is already there.
func addUnique(m map[int64][]string, ch int64, user string) {
	for _, n := range m[ch] {
		if n == user {
			return
		}
	}
	m[ch] = append(m[ch], user)
}

// snapshot returns who is in which voice channel, who is screen sharing,
// and who is online.
func (h *hub) snapshot() (voice, sharing map[int64][]string, online []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	voice = map[int64][]string{}
	sharing = map[int64][]string{}
	seen := map[string]bool{}
	online = []string{}
	for c := range h.clients {
		if !seen[c.user] {
			seen[c.user] = true
			online = append(online, c.user)
		}
		if !h.callsLive && c.voice != 0 && c.sharing {
			addUnique(sharing, c.voice, c.user)
		}
	}
	for _, v := range h.inVoice() {
		addUnique(voice, v.channel, v.user)
	}
	if h.callsLive {
		for _, m := range h.calls {
			if len(m.screens) > 0 {
				addUnique(sharing, m.channel, m.user)
			}
		}
	}
	sort.Strings(online)
	for _, m := range []map[int64][]string{voice, sharing} {
		for _, v := range m {
			sort.Strings(v)
		}
	}
	return voice, sharing, online
}

// broadcastIf sends e to the clients ok accepts.
func (h *hub) broadcastIf(e event, ok func(c *client) bool) {
	b, _ := json.Marshal(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if !ok(c) {
			continue
		}
		c.enqueue(b)
	}
}

// disconnectUser closes user's live connections, except ones signed in
// with keepToken.
func (h *hub) disconnectUser(user, keepToken string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.user == user && (keepToken == "" || c.token != keepToken) && c.close != nil {
			c.close()
		}
	}
}

// broadcastChannel sends a channel's event only to people who can see it.
func (s *server) broadcastChannel(channelID int64, e event) {
	s.hub.broadcastIf(e, func(c *client) bool { return s.canSee(c.user, channelID) })
}

// broadcastState sends each client who is in which voice channel, leaving
// out channels they can't see.
func (s *server) broadcastState() {
	voice, sharing, online := s.hub.snapshot()
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	for c := range s.hub.clients {
		e := event{Type: "state", Voice: map[int64][]string{}, Sharing: map[int64][]string{}, Online: online}
		for ch, names := range voice {
			if s.canSee(c.user, ch) {
				e.Voice[ch] = names
				if sh := sharing[ch]; len(sh) > 0 {
					e.Sharing[ch] = sh
				}
			}
		}
		b, _ := json.Marshal(e)
		c.enqueue(b)
	}
}

// wsOrigins lists other sites whose pages may open the WebSocket. Same-origin
// is always allowed; in development so is Vite's own port.
func (s *server) wsOrigins() []string {
	if s.cfg.Dev {
		return []string{"localhost:*", "127.0.0.1:*"}
	}
	return nil
}

func (s *server) serveWS(w http.ResponseWriter, r *http.Request) {
	user, token, expires := s.requestSession(r)
	if user == "" {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: s.wsOrigins()})
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 10)
	ctx, cancel := context.WithDeadline(r.Context(), expires)
	defer cancel()

	c := &client{user: user, token: token, send: make(chan []byte, 64), close: cancel}
	s.hub.mu.Lock()
	s.hub.clients[c] = struct{}{}
	s.hub.mu.Unlock()
	log.Printf("ws connect: %s", s.nameOf(user))

	defer func() {
		s.hub.mu.Lock()
		delete(s.hub.clients, c)
		s.hub.mu.Unlock()
		s.broadcastState()
		conn.CloseNow()
		if !time.Now().Before(expires) {
			s.checkCallSessions(user)
		}
		log.Printf("ws disconnect: %s", s.nameOf(user))
	}()

	// Close the race between authenticating the upgrade and registering it.
	if s.userFrom(r) != user {
		return
	}

	// writer
	go func() {
		ping := time.NewTicker(25 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-c.send:
				wctx, wc := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				wc()
				if err != nil {
					cancel()
					return
				}
			case <-ping.C:
				pctx, pc := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				pc()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	s.broadcastState()

	for {
		var m clientMsg
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			return
		}
		if ctx.Err() != nil || !time.Now().Before(expires) {
			return
		}
		s.handleClientMsg(c, m)
	}
}

func (s *server) handleClientMsg(c *client, m clientMsg) {
	respond := func(e event) {
		e.RequestID = m.RequestID
		b, _ := json.Marshal(e)
		c.enqueue(b)
	}
	reply := func(msg string) { respond(event{Type: "error", Error: msg}) }
	if len(m.RequestID) > 64 {
		reply("invalid request id")
		return
	}
	user := c.user

	// msgIn loads a message the user can see (for pin / react / edit / delete).
	msgIn := func(id int64) (Message, bool) {
		msg, err := s.getMessage(id)
		if err != nil || !s.canSee(user, msg.ChannelID) {
			reply("that message no longer exists")
			return msg, false
		}
		return msg, true
	}

	switch m.Type {
	case "send":
		if m.SenderID != "" && m.SenderID != user {
			reply("account changed, message not sent")
			return
		}
		content := s.checkMentions(user, strings.TrimSpace(m.Content))
		if len(content) > 4000 {
			reply("message too long")
			return
		}
		// Only files uploaded to this server that this person can open.
		if m.ImageURL != "" && !s.mayPost(user, m.ImageURL) {
			reply("Attachment unavailable. Remove it and attach the file again.")
			return
		}
		if content == "" && m.ImageURL == "" {
			reply("empty message")
			return
		}
		ch, err := s.getChannel(m.ChannelID)
		if err != nil || ch.Kind != "text" || !s.canSee(user, ch.ID) {
			reply("unknown text channel")
			return
		}
		for _, p := range ch.DM {
			if p.Gone {
				reply(p.Name + " isn't on this server any more")
				return
			}
		}
		if !s.can(user, PermSendMessages) {
			reply("you don't have permission to send messages")
			return
		}
		if m.ImageURL != "" && !s.can(user, PermUploadImages) {
			reply("you don't have permission to post attachments")
			return
		}
		msg := Message{ChannelID: ch.ID, AuthorID: user, Content: content, ImageURL: m.ImageURL}
		if m.ReplyTo != 0 {
			msg.ReplyTo = &ReplyRef{ID: m.ReplyTo}
		}
		saved, fresh, err := s.saveMessage(msg, m.RequestID)
		if err != nil {
			reply("could not send: " + err.Error())
			return
		}
		if m.RequestID != "" {
			respond(event{Type: "saved", Message: &saved})
		}
		if !fresh {
			return
		}
		s.broadcastChannel(saved.ChannelID, event{Type: "message", Message: &saved})
		if ch.ParentID != 0 {
			s.refreshThreadRoot(ch) // its message count under the starting message
		}

	case "pin":
		old, ok := msgIn(m.MessageID)
		if !ok {
			return
		}
		if !s.isDM(old.ChannelID) && !s.can(user, PermPinMessages) && !s.can(user, PermManageMessages) {
			reply("you don't have permission to pin messages")
			return
		}
		msg, err := s.setPin(m.MessageID, user, m.On)
		if err != nil {
			reply("pin failed: " + err.Error())
			return
		}
		s.broadcastChannel(msg.ChannelID, event{Type: "message_updated", Message: &msg})

	case "react":
		if _, ok := msgIn(m.MessageID); !ok {
			return
		}
		if m.On && !s.can(user, PermAddReactions) { // taking yours back is always allowed
			reply("you don't have permission to add reactions")
			return
		}
		msg, err := s.setReaction(m.MessageID, user, strings.TrimSpace(m.Emoji), m.On)
		if err != nil {
			reply("reaction failed: " + err.Error())
			return
		}
		s.broadcastChannel(msg.ChannelID, event{Type: "message_updated", Message: &msg})

	case "edit":
		if _, ok := msgIn(m.MessageID); !ok {
			return
		}
		content := s.checkMentions(user, strings.TrimSpace(m.Content))
		if len(content) > 4000 {
			reply("message too long")
			return
		}
		msg, err := s.editMessage(m.MessageID, user, content)
		if err != nil {
			reply("edit failed: " + err.Error())
			return
		}
		if m.RequestID != "" {
			respond(event{Type: "saved", Message: &msg})
		}
		s.broadcastChannel(msg.ChannelID, event{Type: "message_updated", Message: &msg})

	case "delete":
		old, ok := msgIn(m.MessageID)
		if !ok {
			return
		}
		msg, err := s.deleteMessage(m.MessageID, user, s.can(user, PermManageMessages) && !s.isDM(old.ChannelID))
		if err != nil {
			reply("delete failed: " + err.Error())
			return
		}
		s.broadcastChannel(msg.ChannelID, event{Type: "message_deleted", ChannelID: msg.ChannelID, MessageID: msg.ID})

	case "typing":
		if s.canSee(user, m.ChannelID) {
			s.broadcastChannel(m.ChannelID, event{Type: "typing", ChannelID: m.ChannelID, User: user})
		}

	case "voice_join":
		ch, err := s.getChannel(m.ChannelID)
		if err != nil || ch.Kind != "voice" || !s.canSee(user, ch.ID) || !s.can(user, PermConnect) {
			reply("unknown voice channel")
			return
		}
		s.hub.mu.Lock()
		c.voice = ch.ID
		c.sharing = m.Sharing && s.can(user, PermStream) // lets a reconnecting client restore its state
		s.hub.mu.Unlock()
		s.broadcastState()

	case "voice_leave":
		s.hub.mu.Lock()
		c.voice = 0
		c.sharing = false
		s.hub.mu.Unlock()
		s.broadcastState()

	case "voice_share":
		if m.Sharing && !s.can(user, PermStream) {
			reply("you don't have permission to share your screen")
			return
		}
		s.hub.mu.Lock()
		changed := c.voice != 0 && c.sharing != m.Sharing
		if changed {
			c.sharing = m.Sharing
		}
		s.hub.mu.Unlock()
		if changed {
			s.broadcastState()
		}
	}
}
