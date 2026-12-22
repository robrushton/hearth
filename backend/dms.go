package main

import (
	"database/sql"
	"log"
	"net/http"
	"slices"
)

// Direct messages: a text channel only its two people can see, so sending,
// editing, reactions, uploads, pins, search, unread marks and the 30-day
// clean-up all work in it unchanged. Being an administrator doesn't help to
// see one (whoever runs the server could still read them in its database).

// DMMember is one of the two people in a direct message.
type DMMember struct {
	ID   string `json:"id"` // account number
	Name string `json:"name"`
	Gone bool   `json:"gone,omitempty"` // no longer on this server
}

func migrateDMs(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channels') WHERE name = 'dm'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := db.Exec(`ALTER TABLE channels ADD COLUMN dm INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS dm_members (
  channel_id INTEGER NOT NULL,
  uid        INTEGER NOT NULL,
  former     TEXT NOT NULL DEFAULT '', -- unused since former_members
  PRIMARY KEY (channel_id, uid)
);
CREATE INDEX IF NOT EXISTS dm_members_by_uid ON dm_members(uid);`)
	return err
}

func (s *server) dmMembers(channelID int64) ([]DMMember, error) {
	rows, err := s.db.Query(`SELECT d.uid, COALESCE(u.name, f.name, 'Someone'), u.name IS NULL
FROM dm_members d LEFT JOIN users u ON u.uid = d.uid LEFT JOIN former_members f ON f.uid = d.uid WHERE d.channel_id = ? ORDER BY d.uid`, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DMMember{}
	for rows.Next() {
		var m DMMember
		if err := rows.Scan(&m.ID, &m.Name, &m.Gone); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// loadDMs reads who is in each direct message, for authz.
func (s *server) loadDMs() (map[int64][]string, error) {
	rows, err := s.db.Query(`SELECT c.id, COALESCE(u.uid, '') FROM channels c
LEFT JOIN dm_members d ON d.channel_id = c.id LEFT JOIN users u ON u.uid = d.uid WHERE c.dm = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var id int64
		var user string
		if err := rows.Scan(&id, &user); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = []string{} // known to be a DM even if nobody is left in it
		}
		if user != "" {
			out[id] = append(out[id], user)
		}
	}
	return out, rows.Err()
}

func (s *server) isDM(channelID int64) bool {
	s.az.mu.RLock()
	defer s.az.mu.RUnlock()
	return s.az.dms[channelID] != nil
}

// POST /api/dms {"user": "<account id>"}: the direct message between you and them,
// started if there isn't one. They see it once it has a message.
func (s *server) openDM(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		User string `json:"user"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	them, ok := s.findUser(in.User)
	if !ok {
		httpErr(w, 404, "no such member")
		return
	}
	if them == user {
		httpErr(w, 400, "that's you")
		return
	}
	id, created, err := s.findOrMakeDM(user, them)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	ch, err := s.getChannel(id)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if created {
		s.broadcastChannel(id, event{Type: "channel_created", Channel: &ch})
		writeJSON(w, 201, ch)
		return
	}
	list := []Channel{ch}
	s.fillReadState(user, list)
	writeJSON(w, 200, list[0])
}

func (s *server) findOrMakeDM(a, b string) (id int64, created bool, err error) {
	// Nobody may see the channel before canSee knows it's a DM: reloads wait
	// until this is done, and it's registered before it's committed.
	s.az.reload.Lock()
	defer s.az.reload.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	err = tx.QueryRow(`SELECT x.channel_id FROM dm_members x JOIN dm_members y ON y.channel_id = x.channel_id
WHERE x.uid = ? AND y.uid = ?`, a, b).Scan(&id)
	if err != sql.ErrNoRows {
		return id, false, err
	}
	res, err := tx.Exec(`INSERT INTO channels(name, kind, dm) VALUES ('Direct message', 'text', 1)`)
	if err != nil {
		return 0, false, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(`INSERT INTO dm_members(channel_id, uid) VALUES (?1, ?2), (?1, ?3)`, id, a, b); err != nil {
		return 0, false, err
	}
	s.az.mu.Lock()
	s.az.dms[id] = []string{a, b}
	s.az.mu.Unlock()
	return id, true, tx.Commit()
}

// inDM says whether user is one of dm's two people.
func inDM(dm []string, user string) bool { return slices.Contains(dm, user) }

// lastMessageAt is when anyone last wrote in a channel (unix millis, 0 for never).
func (s *server) lastMessageAt(channelID int64) (at int64) {
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(created_at), 0) FROM messages WHERE channel_id = ?`, channelID).Scan(&at)
	return at
}

// dropDeadDMs deletes direct messages nobody can open: both people are gone.
func (s *server) dropDeadDMs() {
	rows, err := s.db.Query(`SELECT c.id FROM channels c WHERE c.dm = 1
  AND NOT EXISTS (SELECT 1 FROM dm_members d JOIN users u ON u.uid = d.uid WHERE d.channel_id = c.id)`)
	if err != nil {
		log.Printf("direct messages: %v", err)
		return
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
		tx, err := s.db.Begin()
		if err != nil {
			return
		}
		for _, q := range []string{
			`DELETE FROM reactions WHERE message_id IN (SELECT id FROM messages WHERE channel_id = ?)`,
			`DELETE FROM messages WHERE channel_id = ?`, // upload files go with the next retention pass
			`DELETE FROM channel_reads WHERE channel_id = ?`,
			`DELETE FROM notify_prefs WHERE channel_id = ?`,
			`DELETE FROM dm_members WHERE channel_id = ?`,
			`DELETE FROM channels WHERE id = ?`,
		} {
			if _, err = tx.Exec(q, id); err != nil {
				break
			}
		}
		if err != nil {
			log.Printf("direct messages: %v", err)
			_ = tx.Rollback()
			return
		}
		_ = tx.Commit()
	}
}
