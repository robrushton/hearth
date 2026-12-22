package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Moderation: kick someone off the server, server-mute them in voice, and
// move them to another voice channel.

func migrateModeration(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'server_muted'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		_, err := db.Exec(`ALTER TABLE users ADD COLUMN server_muted INTEGER NOT NULL DEFAULT 0`)
		return err
	}
	return nil
}

func (s *server) serverMuted(user string) bool {
	var m int
	_ = s.db.QueryRow(`SELECT server_muted FROM users WHERE name = ?`, user).Scan(&m)
	return m != 0
}

// sendTo delivers an event to every connection of one user.
func (h *hub) sendTo(user string, e event) {
	b, _ := json.Marshal(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if strings.EqualFold(c.name, user) {
			select {
			case c.send <- b:
			default:
			}
		}
	}
}

// voiceChannelOf is the voice channel user is in (0 if none).
func (h *hub) voiceChannelOf(user string) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, v := range h.inVoice() {
		if strings.EqualFold(v.name, user) {
			return v.channel
		}
	}
	return 0
}

// targetMember resolves {name} in the path to an existing member, checking
// the caller has perm and may act on them (only admins act on admins, and
// nobody on themselves).
func (s *server) targetMember(w http.ResponseWriter, r *http.Request, user string, perm int64) (string, bool) {
	if !s.can(user, perm) {
		httpErr(w, 403, errForbidden.Error())
		return "", false
	}
	var target string
	if err := s.db.QueryRow(`SELECT name FROM users WHERE name = ?`, r.PathValue("name")).Scan(&target); err != nil {
		httpErr(w, 404, "no such member")
		return "", false
	}
	if strings.EqualFold(target, user) {
		httpErr(w, 400, "you can't do that to yourself")
		return "", false
	}
	if s.can(target, PermAdmin) && !s.can(user, PermAdmin) {
		httpErr(w, 403, "only administrators can do that to an administrator")
		return "", false
	}
	return target, true
}

// DELETE /api/users/{name}: kick. The account is removed (their messages
// stay); they'd need a new invite to come back.
func (s *server) kickMember(w http.ResponseWriter, r *http.Request, user string) {
	target, ok := s.targetMember(w, r, user, PermKickMembers)
	if !ok {
		return
	}
	voiceCh := s.hub.voiceChannelOf(target)
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	for _, q := range []string{
		`UPDATE dm_members SET former = ?1 WHERE uid = (SELECT uid FROM users WHERE name = ?1)`,
		`DELETE FROM known_addrs WHERE uid = (SELECT uid FROM users WHERE name = ?)`,
		`DELETE FROM recovery_codes WHERE uid = (SELECT uid FROM users WHERE name = ?)`,
		`DELETE FROM sessions WHERE user = ?`,
		`DELETE FROM user_roles WHERE user = ?`,
		`DELETE FROM notify_prefs WHERE user = ?`,
		`DELETE FROM channel_reads WHERE user = ?`,
		`DELETE FROM password_resets WHERE user = ?`,
		`DELETE FROM user_volumes WHERE owner = ? COLLATE NOCASE`,
		`DELETE FROM users WHERE name = ?`,
	} {
		if _, err := tx.Exec(q, target); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.dropDeadDMs()
	if err := s.reloadAuthz(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.sendTo(target, event{Type: "kicked"})
	// Give the "kicked" notice a moment to arrive; their sessions are gone
	// already, so they can't reconnect in the meantime.
	time.AfterFunc(500*time.Millisecond, func() { s.hub.disconnectUser(target, "") })
	if voiceCh != 0 {
		go s.lkRemove(voiceCh, target)
	}
	s.hub.broadcast(event{Type: "member_removed", User: target})
	s.broadcastState()
	w.WriteHeader(204)
}

// PUT /api/users/{name}/server-mute {"muted": bool}: no microphone in any
// voice channel until unmuted.
func (s *server) setServerMute(w http.ResponseWriter, r *http.Request, user string) {
	target, ok := s.targetMember(w, r, user, PermMoveMembers)
	if !ok {
		return
	}
	var in struct {
		Muted bool `json:"muted"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	v := 0
	if in.Muted {
		v = 1
	}
	if _, err := s.db.Exec(`UPDATE users SET server_muted = ? WHERE name = ?`, v, target); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if ch := s.hub.voiceChannelOf(target); ch != 0 {
		go s.lkUpdatePerms(ch, target)
	}
	s.hub.broadcast(event{Type: "server_mute", User: target, On: in.Muted})
	w.WriteHeader(204)
}

// POST /api/users/{name}/move {"channelId": n}: move someone who's in voice
// to another voice channel (their app switches over).
func (s *server) moveMember(w http.ResponseWriter, r *http.Request, user string) {
	target, ok := s.targetMember(w, r, user, PermMoveMembers)
	if !ok {
		return
	}
	var in struct {
		ChannelID int64 `json:"channelId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var kind string
	if err := s.db.QueryRow(`SELECT kind FROM channels WHERE id = ?`, in.ChannelID).Scan(&kind); err != nil || kind != "voice" {
		httpErr(w, 404, "no such voice channel")
		return
	}
	if !s.canSee(user, in.ChannelID) {
		httpErr(w, 404, "no such voice channel")
		return
	}
	if !s.canSee(target, in.ChannelID) || !s.can(target, PermConnect) {
		httpErr(w, 403, target+" can't join that channel")
		return
	}
	if s.hub.voiceChannelOf(target) == 0 {
		httpErr(w, 409, target+" isn't in voice")
		return
	}
	s.hub.sendTo(target, event{Type: "voice_move", ChannelID: in.ChannelID, User: user})
	w.WriteHeader(204)
}
