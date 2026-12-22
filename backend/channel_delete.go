package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
)

// deleteChannel removes a channel with all its messages, reactions and access
// rules, and drops anyone in it from voice. Upload files the messages used are
// cleared by the next retention pass. A server always keeps one text channel.
func (s *server) deleteChannel(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !s.canSee(user, id) {
		httpErr(w, 404, "no such channel")
		return
	}
	ch, err := s.getChannel(id)
	if errors.Is(err, sql.ErrNoRows) {
		httpErr(w, 404, "no such channel")
		return
	} else if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if ch.DM != nil {
		httpErr(w, 400, "direct messages can't be deleted; delete your messages instead")
		return
	}
	if ch.Kind == "text" && ch.ParentID == 0 {
		var texts int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM channels WHERE kind = 'text' AND parent_id = 0 AND dm = 0`).Scan(&texts)
		if texts <= 1 {
			httpErr(w, 409, "the server needs at least one text channel")
			return
		}
	}

	// Its threads go with it.
	ids, err := s.threadsOf(id)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	ids = append(ids, id)
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	for _, del := range ids {
		for _, q := range []string{
			`DELETE FROM reactions WHERE message_id IN (SELECT id FROM messages WHERE channel_id = ?)`,
			`DELETE FROM messages WHERE channel_id = ?`,
			`DELETE FROM channel_roles WHERE channel_id = ?`,
			`DELETE FROM channel_reads WHERE channel_id = ?`,
			`DELETE FROM notify_prefs WHERE channel_id = ?`,
			`DELETE FROM channels WHERE id = ?`,
		} {
			if _, err := tx.Exec(q, del); err != nil {
				httpErr(w, 500, err.Error())
				return
			}
		}
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	_ = s.reloadAuthz() // forget its access rules

	var gone []string
	s.hub.mu.Lock()
	for _, v := range s.hub.inVoice() {
		if v.channel == id {
			gone = append(gone, v.user)
			s.hub.dropFromCall(v.user, id)
		}
	}
	s.hub.mu.Unlock()
	for _, name := range gone {
		go s.lkRemove(id, name)
	}
	for _, del := range ids {
		s.hub.broadcast(event{Type: "channel_deleted", ChannelID: del})
	}
	if ch.ParentID != 0 {
		s.refreshThreadRoot(ch) // its starting message loses the thread line
	}
	s.broadcastState()
	w.WriteHeader(http.StatusNoContent)
}
