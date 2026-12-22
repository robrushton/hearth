package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Threads: a side conversation started from a message. A thread is a text
// channel with a parent channel and a starting (root) message, so sending,
// editing, reactions, uploads, pins, search and unread markers all work in
// it unchanged. Who may see it follows the parent channel. Threads don't
// show in the channel list's order or categories.

type ThreadRef struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`  // messages in the thread
	LastAt int64  `json:"lastAt"` // newest message, unix millis (0 if none)
}

func migrateThreads(db *sql.DB) error {
	for _, col := range []string{"parent_id", "root_message"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channels') WHERE name = ?`, col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE channels ADD COLUMN ` + col + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
	}
	_, err := db.Exec(`CREATE INDEX IF NOT EXISTS channels_root ON channels(root_message) WHERE root_message != 0`)
	return err
}

// attachThreads adds the thread summary to messages that started one.
func (s *server) attachThreads(msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(msgs))
	ph := make([]string, len(msgs))
	args := make([]any, len(msgs))
	for i, m := range msgs {
		idx[m.ID] = i
		ph[i] = "?"
		args[i] = m.ID
	}
	rows, err := s.db.Query(`SELECT c.id, c.name, c.root_message,
  (SELECT COUNT(*) FROM messages WHERE channel_id = c.id),
  (SELECT COALESCE(MAX(created_at), 0) FROM messages WHERE channel_id = c.id)
FROM channels c WHERE c.root_message IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t ThreadRef
		var root int64
		if err := rows.Scan(&t.ID, &t.Name, &root, &t.Count, &t.LastAt); err != nil {
			return err
		}
		msgs[idx[root]].Thread = &t
	}
	return rows.Err()
}

func cleanThreadName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > 60 {
		name = string([]rune(name)[:60])
	}
	return name
}

// GET /api/messages/{id}: one message, e.g. the start of a thread that's
// older than what's loaded.
func (s *server) getOneMessage(w http.ResponseWriter, r *http.Request, user string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	m, err := s.getMessage(id)
	if err != nil || !s.canSee(user, m.ChannelID) {
		httpErr(w, 404, "no such message")
		return
	}
	writeJSON(w, 200, m)
}

// POST /api/messages/{id}/thread {"name": "..."}: start a thread on a message,
// or get the one it already has.
func (s *server) startThread(w http.ResponseWriter, r *http.Request, user string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	root, err := s.getMessage(id)
	if err != nil || !s.canSee(user, root.ChannelID) {
		httpErr(w, 404, "no such message")
		return
	}
	if root.Thread != nil {
		ch, err := s.getChannel(root.Thread.ID)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, ch)
		return
	}
	parent, err := s.getChannel(root.ChannelID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if parent.DM != nil {
		httpErr(w, 400, "direct messages don't have threads")
		return
	}
	if parent.ParentID != 0 {
		httpErr(w, 400, "threads can't have threads of their own")
		return
	}
	if !s.can(user, PermSendMessages) {
		httpErr(w, 403, "you don't have permission to send messages")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name := cleanThreadName(in.Name)
	if name == "" {
		name = cleanThreadName(snippet(root.Content, 60))
	}
	if name == "" {
		name = "Thread"
	}
	res, err := s.db.Exec(`INSERT INTO channels(name, kind, private, category_id, position, parent_id, root_message)
VALUES (?, 'text', 0, 0, 0, ?, ?)`, name, parent.ID, root.ID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	tid, _ := res.LastInsertId()
	_ = s.reloadAuthz() // learn its parent, for who may see it
	ch, err := s.getChannel(tid)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.broadcastChannel(ch.ID, event{Type: "channel_created", Channel: &ch})
	s.refreshThreadRoot(ch)
	writeJSON(w, 201, ch)
}

// refreshThreadRoot re-sends a thread's starting message, so everyone's
// "N messages" line under it stays current.
func (s *server) refreshThreadRoot(thread Channel) {
	if thread.RootMessage == 0 {
		return
	}
	if m, err := s.getMessage(thread.RootMessage); err == nil {
		s.broadcastChannel(m.ChannelID, event{Type: "message_updated", Message: &m})
	}
}

// PATCH /api/channels/{id}/thread {"name": "..."}: rename a thread. Whoever
// started it (wrote its first message) or someone with Manage channels.
func (s *server) renameThread(w http.ResponseWriter, r *http.Request, user string) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ch, err := s.getChannel(id)
	if err != nil || ch.ParentID == 0 || !s.canSee(user, id) {
		httpErr(w, 404, "no such thread")
		return
	}
	var first string
	_ = s.db.QueryRow(`SELECT author FROM messages WHERE channel_id = ? ORDER BY id LIMIT 1`, id).Scan(&first)
	if !s.can(user, PermManageChannels) && !strings.EqualFold(first, user) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	name := cleanThreadName(in.Name)
	if name == "" {
		httpErr(w, 400, "thread names can't be empty")
		return
	}
	if _, err := s.db.Exec(`UPDATE channels SET name = ? WHERE id = ?`, name, id); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	ch.Name = name
	s.broadcastChannel(id, event{Type: "channel_updated", Channel: &ch})
	s.refreshThreadRoot(ch)
	writeJSON(w, 200, ch)
}

// threadsOf lists the ids of a channel's threads.
func (s *server) threadsOf(channelID int64) ([]int64, error) {
	rows, err := s.db.Query(`SELECT id FROM channels WHERE parent_id = ?`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// dropOrphanThreads deletes threads whose starting message and every message
// in them are gone (after the retention pass).
func (s *server) dropOrphanThreads() error {
	rows, err := s.db.Query(`SELECT id FROM channels c WHERE parent_id != 0
  AND NOT EXISTS (SELECT 1 FROM messages WHERE id = c.root_message)
  AND NOT EXISTS (SELECT 1 FROM messages WHERE channel_id = c.id)`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		for _, q := range []string{
			`DELETE FROM channel_reads WHERE channel_id = ?`,
			`DELETE FROM notify_prefs WHERE channel_id = ?`,
			`DELETE FROM channels WHERE id = ?`,
		} {
			if _, err := s.db.Exec(q, id); err != nil {
				return err
			}
		}
		s.hub.broadcast(event{Type: "channel_deleted", ChannelID: id})
	}
	if len(ids) > 0 {
		return s.reloadAuthz()
	}
	return nil
}
