package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Message is a chat message as clients see it, with its reply preview and
// reactions attached.
type Message struct {
	ID        int64      `json:"id"`
	ChannelID int64      `json:"channelId"`
	AuthorID  string     `json:"authorId"` // account id
	Author    string     `json:"author"`   // what they're called
	Content   string     `json:"content"`
	FileName  string     `json:"fileName,omitempty"`
	FileSize  int64      `json:"fileSize,omitempty"`
	ImageURL  string     `json:"imageUrl,omitempty"`
	CreatedAt int64      `json:"createdAt"`          // unix millis
	EditedAt  int64      `json:"editedAt,omitempty"` // unix millis, 0 if never edited
	PinnedAt  int64      `json:"pinnedAt,omitempty"` // unix millis, 0 if not pinned
	PinnedBy  string     `json:"pinnedBy,omitempty"` // account id
	ReplyTo   *ReplyRef  `json:"replyTo,omitempty"`
	Reactions []Reaction `json:"reactions,omitempty"`
	Thread    *ThreadRef `json:"thread,omitempty"` // the thread started from this message
}

// ReplyRef is the small preview of the message being replied to.
type ReplyRef struct {
	ID       int64  `json:"id"`
	AuthorID string `json:"authorId,omitempty"`
	Author   string `json:"author,omitempty"`
	Content  string `json:"content,omitempty"` // shortened
	HasImage bool   `json:"hasImage,omitempty"`
	Deleted  bool   `json:"deleted,omitempty"` // original was deleted
}

// Reaction is one emoji on a message and who added it, in the order they did.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Users []string `json:"users"` // account ids
}

const maxReactionKinds = 20 // distinct emoji per message

func migrateMessages(db *sql.DB) error {
	for _, col := range []struct{ name, def string }{
		{"request_id", "TEXT"},
		{"edited_at", "INTEGER NOT NULL DEFAULT 0"},
		{"reply_to", "INTEGER NOT NULL DEFAULT 0"},
		{"pinned_at", "INTEGER NOT NULL DEFAULT 0"},
		{"pinned_by", "TEXT NOT NULL DEFAULT ''"},
	} {
		var has int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('messages') WHERE name = ?`, col.name).Scan(&has); err != nil {
			return err
		}
		if has == 0 {
			if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN ` + col.name + ` ` + col.def); err != nil {
				return err
			}
		}
	}
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS reactions (
  message_id INTEGER NOT NULL,
  user       TEXT NOT NULL,
  emoji      TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (message_id, user, emoji)
);
CREATE UNIQUE INDEX IF NOT EXISTS messages_by_request ON messages(author, channel_id, request_id);
CREATE INDEX IF NOT EXISTS reactions_by_message ON reactions(message_id, created_at);
CREATE INDEX IF NOT EXISTS messages_by_age ON messages(created_at);`)
	return err
}

const selectMessages = `SELECT m.id, m.channel_id, m.author, m.content, m.image_url, m.created_at, m.edited_at,
  m.pinned_at, m.pinned_by, m.reply_to, r.author, r.content, r.image_url,
  COALESCE(ua.name, fa.name, 'Someone'), COALESCE(ur.name, fr.name, 'Someone'), COALESCE(f.name,''), COALESCE(f.size,0)
FROM messages m LEFT JOIN messages r ON r.id = m.reply_to
LEFT JOIN upload_files f ON f.url = m.image_url
LEFT JOIN users ua ON ua.uid = m.author LEFT JOIN former_members fa ON fa.uid = m.author
LEFT JOIN users ur ON ur.uid = r.author LEFT JOIN former_members fr ON fr.uid = r.author `

// queryMessages runs selectMessages with the given WHERE/ORDER clause and
// attaches reply previews and reactions.
func (s *server) queryMessages(clause string, args ...any) ([]Message, error) {
	rows, err := s.db.Query(selectMessages+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		var replyTo int64
		var rAuthorID, rContent, rImage sql.NullString
		var rAuthor string
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.AuthorID, &m.Content, &m.ImageURL, &m.CreatedAt, &m.EditedAt,
			&m.PinnedAt, &m.PinnedBy, &replyTo, &rAuthorID, &rContent, &rImage, &m.Author, &rAuthor, &m.FileName, &m.FileSize); err != nil {
			return nil, err
		}
		if replyTo != 0 {
			ref := &ReplyRef{ID: replyTo}
			if rAuthorID.Valid {
				ref.AuthorID = rAuthorID.String
				ref.Author = rAuthor
				ref.Content = snippet(rContent.String, 140)
				ref.HasImage = rImage.String != ""
			} else {
				ref.Deleted = true
			}
			m.ReplyTo = ref
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachReactions(out); err != nil {
		return nil, err
	}
	return out, s.attachThreads(out)
}

func (s *server) attachReactions(msgs []Message) error {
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
	rows, err := s.db.Query(`SELECT message_id, emoji, user FROM reactions WHERE message_id IN (`+
		strings.Join(ph, ",")+`) ORDER BY created_at, rowid`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var emoji, user string
		if err := rows.Scan(&id, &emoji, &user); err != nil {
			return err
		}
		m := &msgs[idx[id]]
		found := false
		for i := range m.Reactions {
			if m.Reactions[i].Emoji == emoji {
				m.Reactions[i].Users = append(m.Reactions[i].Users, user)
				found = true
				break
			}
		}
		if !found {
			m.Reactions = append(m.Reactions, Reaction{Emoji: emoji, Users: []string{user}})
		}
	}
	return rows.Err()
}

func (s *server) getMessage(id int64) (Message, error) {
	ms, err := s.queryMessages(`WHERE m.id = ?`, id)
	if err != nil {
		return Message{}, err
	}
	if len(ms) == 0 {
		return Message{}, errors.New("message not found")
	}
	return ms[0], nil
}

// insertMessage saves m (ReplyTo.ID, if set, must be in the same channel)
// and returns the stored message with its reply preview filled in.
func (s *server) insertMessage(m Message) (Message, error) {
	saved, _, err := s.saveMessage(m, "")
	return saved, err
}

// A lost acknowledgement can cause a retry on a different connection.
// SQLite enforces uniqueness across restarts. Legacy sends use NULL.
func (s *server) saveMessage(m Message, requestID string) (Message, bool, error) {
	var replyTo int64
	if m.ReplyTo != nil {
		orig, err := s.getMessage(m.ReplyTo.ID)
		if err != nil || orig.ChannelID != m.ChannelID {
			return m, false, errors.New("the message you replied to no longer exists")
		}
		replyTo = orig.ID
	}
	var id int64
	err := s.db.QueryRow(`INSERT INTO messages(channel_id, author, content, image_url, created_at, reply_to, request_id)
VALUES (?,?,?,?,?,?,NULLIF(?, '')) ON CONFLICT(author, channel_id, request_id) DO NOTHING RETURNING id`,
		m.ChannelID, m.AuthorID, m.Content, m.ImageURL, time.Now().UnixMilli(), replyTo, requestID).Scan(&id)
	fresh := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRow(`SELECT id FROM messages WHERE author = ? AND channel_id = ? AND request_id = ?`,
			m.AuthorID, m.ChannelID, requestID).Scan(&id)
	}
	if err != nil {
		return m, false, err
	}
	saved, err := s.getMessage(id)
	return saved, fresh, err
}

var errNotAuthor = errors.New("you can only change your own messages")

// editMessage replaces the text of one of author's messages.
func (s *server) editMessage(id int64, author, content string) (Message, error) {
	m, err := s.getMessage(id)
	if err != nil {
		return m, err
	}
	if m.AuthorID != author {
		return m, errNotAuthor
	}
	if content == "" && m.ImageURL == "" {
		return m, errors.New("a message needs text or an attachment; delete it instead")
	}
	if _, err := s.db.Exec(`UPDATE messages SET content = ?, edited_at = ? WHERE id = ?`,
		content, time.Now().UnixMilli(), m.ID); err != nil {
		return m, err
	}
	return s.getMessage(id)
}

// deleteMessage removes one of author's messages with its reactions, and its
// image file if no other message uses it. Replies to it stay, and show the
// original as deleted.
func (s *server) deleteMessage(id int64, author string, anyAuthor bool) (Message, error) {
	m, err := s.getMessage(id)
	if err != nil {
		return m, err
	}
	if m.AuthorID != author && !anyAuthor {
		return m, errNotAuthor
	}
	if _, err := s.db.Exec(`DELETE FROM messages WHERE id = ?`, m.ID); err != nil {
		return m, err
	}
	if _, err := s.db.Exec(`DELETE FROM reactions WHERE message_id = ?`, m.ID); err != nil {
		log.Printf("delete reactions of %d: %v", m.ID, err)
	}
	if m.ImageURL != "" {
		var others int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE image_url = ?`, m.ImageURL).Scan(&others)
		if others == 0 {
			name := filepath.Base(strings.TrimPrefix(m.ImageURL, "/uploads/"))
			if err := os.Remove(filepath.Join(s.cfg.DataDir, "uploads", name)); err != nil && !os.IsNotExist(err) {
				log.Printf("delete upload %s: %v", name, err)
			}
		}
	}
	return m, nil
}

// setReaction adds (on) or removes user's emoji on a message.
func (s *server) setReaction(id int64, user, emoji string, on bool) (Message, error) {
	m, err := s.getMessage(id)
	if err != nil {
		return m, err
	}
	if !on {
		_, err = s.db.Exec(`DELETE FROM reactions WHERE message_id = ? AND user = ? AND emoji = ?`, id, user, emoji)
	} else {
		if !validEmoji(emoji) {
			return m, errors.New("that isn't an emoji")
		}
		exists := false
		for _, r := range m.Reactions {
			if r.Emoji == emoji {
				exists = true
			}
		}
		if !exists && len(m.Reactions) >= maxReactionKinds {
			return m, errors.New("this message has too many different reactions")
		}
		_, err = s.db.Exec(`INSERT OR IGNORE INTO reactions(message_id, user, emoji, created_at) VALUES (?,?,?,?)`,
			id, user, emoji, time.Now().UnixMilli())
	}
	if err != nil {
		return m, err
	}
	return s.getMessage(id)
}

// validEmoji accepts short strings that contain at least one non-ASCII symbol
// and no spaces or markup: enough to keep reactions emoji-like (including
// keycaps such as 1️⃣ and ZWJ sequences) without a full emoji table.
func validEmoji(s string) bool {
	if s == "" || len(s) > 32 || !utf8.ValidString(s) {
		return false
	}
	nonASCII := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || r == '<' || r == '>':
			return false
		case unicode.IsLetter(r):
			return false // words in any alphabet
		case r > unicode.MaxASCII:
			nonASCII = true
		}
	}
	return nonASCII
}

// snippet shortens s to n runes on one line, for reply previews.
func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

// setPin pins (on) or unpins a message. Anyone can pin: there are no roles yet.
func (s *server) setPin(id int64, user string, on bool) (Message, error) {
	m, err := s.getMessage(id)
	if err != nil {
		return m, err
	}
	if on && m.PinnedAt == 0 {
		var n int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND pinned_at > 0`, m.ChannelID).Scan(&n)
		if n >= maxPinsPerChannel {
			return m, fmt.Errorf("a channel can have at most %d pins; unpin one first", maxPinsPerChannel)
		}
		_, err = s.db.Exec(`UPDATE messages SET pinned_at = ?, pinned_by = ? WHERE id = ?`, time.Now().UnixMilli(), user, id)
	} else if !on {
		_, err = s.db.Exec(`UPDATE messages SET pinned_at = 0, pinned_by = '' WHERE id = ?`, id)
	}
	if err != nil {
		return m, err
	}
	return s.getMessage(id)
}

const maxPinsPerChannel = 50

// listPins returns a channel's pinned messages, most recently pinned first.
func (s *server) listPins(w http.ResponseWriter, r *http.Request, user string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !s.canSee(user, id) {
		httpErr(w, 400, "bad channel id")
		return
	}
	out, err := s.queryMessages(`WHERE m.channel_id = ? AND m.pinned_at > 0 ORDER BY m.pinned_at DESC`, id)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// clientConfig tells the web app server settings it shows to people.
func (s *server) clientConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"retentionDays": s.cfg.RetentionDays,
		"maxUploadMB":   s.cfg.MaxUploadBytes >> 20,
		"maxVideoMB":    s.cfg.MaxVideoBytes >> 20,
		"afkChannelId":  s.afkChannel(),
		"afkMinutes":    s.afkMinutes(),
		"serverName":    s.serverName(),
		// For invite links: where friends connect, and the certificate to expect.
		"publicAddress":   s.cfg.PublicAddress,
		"certFingerprint": s.certFP,
		"setupNeeded":     s.userCount() == 0, // sign-up wants the setup code from the server log
	})
}

// ---------- retention ----------

const uploadReferences = `SELECT DISTINCT image_url FROM messages WHERE image_url != ''
UNION SELECT avatar FROM users WHERE avatar != ''
UNION SELECT url FROM sounds`

// runRetention deletes old unpinned messages now and then every hour.
func (s *server) runRetention() {
	if s.cfg.RetentionDays <= 0 {
		log.Printf("retention: off, keeping all messages")
		return
	}
	for {
		cutoff := time.Now().Add(-time.Duration(s.cfg.RetentionDays) * 24 * time.Hour).UnixMilli()
		if n, files, err := s.purgeBefore(cutoff); err != nil {
			log.Printf("retention: %v", err)
		} else if n > 0 || files > 0 {
			log.Printf("retention: deleted %d messages and %d files older than %d days", n, files, s.cfg.RetentionDays)
		}
		time.Sleep(time.Hour)
	}
}

// purgeBefore hard-deletes unpinned messages created before cutoff (unix
// millis) with their reactions, then any upload no message uses any more.
// Uploads younger than an hour are left alone: they may be about to be sent.
func (s *server) purgeBefore(cutoff int64) (messages, files int, err error) {
	rows, err := s.db.Query(`SELECT id, channel_id FROM messages WHERE created_at < ? AND pinned_at = 0`, cutoff)
	if err != nil {
		return 0, 0, err
	}
	type gone struct{ id, channel int64 }
	var del []gone
	for rows.Next() {
		var g gone
		if err := rows.Scan(&g.id, &g.channel); err != nil {
			rows.Close()
			return 0, 0, err
		}
		del = append(del, g)
	}
	rows.Close()
	if len(del) > 0 {
		tx, err := s.db.Begin()
		if err != nil {
			return 0, 0, err
		}
		for _, g := range del {
			if _, err := tx.Exec(`DELETE FROM reactions WHERE message_id = ?`, g.id); err != nil {
				tx.Rollback()
				return 0, 0, err
			}
			if _, err := tx.Exec(`DELETE FROM messages WHERE id = ?`, g.id); err != nil {
				tx.Rollback()
				return 0, 0, err
			}
		}
		if err := tx.Commit(); err != nil {
			return 0, 0, err
		}
		// Tell open clients, so they drop what they have loaded.
		for _, g := range del {
			s.broadcastChannel(g.channel, event{Type: "message_deleted", ChannelID: g.channel, MessageID: g.id})
		}
	}

	// Remove upload files that no remaining message points at.
	used := map[string]bool{}
	urows, err := s.db.Query(uploadReferences)
	if err != nil {
		return len(del), 0, err
	}
	for urows.Next() {
		var u string
		if urows.Scan(&u) == nil {
			used[filepath.Base(strings.TrimPrefix(u, "/uploads/"))] = true
		}
	}
	urows.Close()
	dir := filepath.Join(s.cfg.DataDir, "uploads")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return len(del), 0, err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || used[e.Name()] || time.Since(info.ModTime()) < time.Hour {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
			files++
			url := "/uploads/" + e.Name()
			s.db.Exec(`DELETE FROM pending_uploads WHERE url=?`, url)
			s.db.Exec(`DELETE FROM upload_files WHERE url=?`, url)
		}
	}
	if err := s.forgetFormerMembers(); err != nil {
		return len(del), files, err
	}
	return len(del), files, s.dropOrphanThreads()
}
