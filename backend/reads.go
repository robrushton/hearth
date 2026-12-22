package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
)

// Unread channels: for each person and channel, the newest message they have
// seen. A channel is unread when someone else posted after that.

func migrateReads(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS channel_reads (
  user       TEXT NOT NULL,
  channel_id INTEGER NOT NULL,
  last_read  INTEGER NOT NULL,
  PRIMARY KEY (user, channel_id)
);`)
	return err
}

// fillReadState sets LastMessage (the newest message by someone else),
// LastRead and Mentions (unread messages that mention this person or their
// roles, or reply to them), and Muted, on
// each text channel in the list.
func (s *server) fillReadState(user string, chans []Channel) {
	for i := range chans {
		c := &chans[i]
		c.Muted = s.notifyPrefsOf(user, c.ID).Muted
		if c.Kind != "text" {
			continue
		}
		s.db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM messages WHERE channel_id = ? AND author <> ? COLLATE NOCASE`, c.ID, user).Scan(&c.LastMessage)
		s.db.QueryRow(`SELECT last_read FROM channel_reads WHERE user = ? AND channel_id = ?`, user, c.ID).Scan(&c.LastRead)
		if c.LastMessage > c.LastRead {
			if c.DM != nil { // it's all for you
				s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND id > ? AND author <> ? COLLATE NOCASE`, c.ID, c.LastRead, user).Scan(&c.Mentions)
				continue
			}
			c.Mentions = s.countMentions(user, c.ID, c.LastRead)
		}
	}
}

// PUT /api/channels/{id}/read {"messageId": n}: I've seen up to message n.
func (s *server) markRead(w http.ResponseWriter, r *http.Request, user string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var kind string
	if err == nil {
		err = s.db.QueryRow(`SELECT kind FROM channels WHERE id = ?`, id).Scan(&kind)
	}
	if err != nil || kind != "text" || !s.canSee(user, id) {
		httpErr(w, 404, "no such channel")
		return
	}
	var body struct {
		MessageID int64 `json:"messageId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&body); err != nil || body.MessageID <= 0 {
		httpErr(w, 400, "messageId required")
		return
	}
	// Never move backwards (two windows may report out of order).
	res, err := s.db.Exec(`INSERT INTO channel_reads(user, channel_id, last_read) VALUES (?, ?, ?)
ON CONFLICT(user, channel_id) DO UPDATE SET last_read = excluded.last_read WHERE excluded.last_read > last_read`, user, id, body.MessageID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	// Tell this person's other devices, so the channel stops being unread there too.
	if n, _ := res.RowsAffected(); n > 0 {
		s.hub.sendTo(user, event{Type: "channel_read", ChannelID: id, MessageID: body.MessageID})
	}
	w.WriteHeader(204)
}
