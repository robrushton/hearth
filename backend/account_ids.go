package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Accounts are told apart by a permanent number (users.uid), never by name:
// display names can be changed at any time and two people may have the same
// one. Everywhere in the server, "user" is that number as text, and that's
// what messages, roles, reactions, calls and so on are stored under. Numbers
// are never given out twice.
//
// former_members remembers what removed accounts were called, for as long as
// something they left behind still shows it.

// nameColumns is everything that was stored by display name before account
// ids. The rows in dropUnknown only matter to an account that still exists.
var nameColumns = []struct {
	table, column string
	dropUnknown   bool
}{
	{"messages", "author", false},
	{"messages", "pinned_by", false},
	{"reactions", "user", false},
	{"sounds", "uploader", false},
	{"invites", "created_by", false},
	{"users", "invited_by", false},
	{"password_resets", "created_by", false},
	{"password_resets", "user", true},
	{"sessions", "user", true},
	{"user_roles", "user", true},
	{"notify_prefs", "user", true},
	{"channel_reads", "user", true},
	{"user_volumes", "owner", true},
	{"user_volumes", "target", true},
}

// migrateAccountIDs switches a database from display names to account ids,
// once. The old database is kept beside it.
func migrateAccountIDs(db *sql.DB, path string) error {
	var done string
	if db.QueryRow(`SELECT value FROM settings WHERE key = 'account_ids'`).Scan(&done) == nil {
		return nil
	}
	var used bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM users) OR EXISTS(SELECT 1 FROM messages)`).Scan(&used); err != nil {
		return err
	}
	if used {
		old := filepath.Join(filepath.Dir(path), "chat-before-account-ids.db")
		if _, err := os.Stat(old); os.IsNotExist(err) {
			if _, err := db.Exec(`VACUUM INTO ?`, old); err != nil {
				return fmt.Errorf("copying the database before changing it: %w", err)
			}
			log.Printf("database: switching to account ids; the old one is kept as %s", old)
		}
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	run := func(q string, args ...any) error {
		if _, err := tx.Exec(q, args...); err != nil {
			return fmt.Errorf("account ids: %w (in %s)", err, strings.SplitN(q, "\n", 2)[0])
		}
		return nil
	}

	var last int64
	if err := tx.QueryRow(`SELECT MAX((SELECT COALESCE(MAX(uid), 0) FROM users), (SELECT COALESCE(MAX(uid), 0) FROM dm_members))`).Scan(&last); err != nil {
		return err
	}
	var hasSeq bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'uid_seq')`).Scan(&hasSeq); err != nil {
		return err
	}
	if hasSeq {
		if err := tx.QueryRow(`SELECT MAX(?, (SELECT COALESCE(MAX(last), 0) FROM uid_seq))`, last).Scan(&last); err != nil {
			return err
		}
	}

	// Whose number each name is. Names left behind by removed accounts get one too.
	if err := run(`CREATE TABLE name_ids (name TEXT PRIMARY KEY COLLATE NOCASE, uid INTEGER NOT NULL)`); err != nil {
		return err
	}
	if err := run(`INSERT INTO name_ids SELECT name, uid FROM users`); err != nil {
		return err
	}
	if err := run(`INSERT INTO former_members(uid, name) SELECT uid, MAX(former) FROM dm_members
WHERE former != '' AND uid NOT IN (SELECT uid FROM users) GROUP BY uid`); err != nil {
		return err
	}
	if err := run(`INSERT OR IGNORE INTO name_ids SELECT name, uid FROM former_members ORDER BY uid DESC`); err != nil {
		return err
	}
	var left []string
	for _, c := range nameColumns {
		if c.dropUnknown {
			continue
		}
		rows, err := tx.Query(`SELECT DISTINCT ` + c.column + ` FROM ` + c.table + ` WHERE ` + c.column + ` != ''`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return err
			}
			left = append(left, n)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, n := range left {
		var known bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM name_ids WHERE name = ?)`, n).Scan(&known); err != nil {
			return err
		}
		if known {
			continue
		}
		last++
		if err := run(`INSERT INTO name_ids(name, uid) VALUES (?, ?)`, n, last); err != nil {
			return err
		}
		if err := run(`INSERT INTO former_members(uid, name) VALUES (?, ?)`, last, n); err != nil {
			return err
		}
	}

	// In two steps, because a name can itself be a number: "#12" can't be
	// anybody's name, so nothing is mistaken for something already switched.
	for _, c := range nameColumns {
		if c.dropUnknown {
			if err := run(`DELETE FROM ` + c.table + ` WHERE NOT EXISTS (SELECT 1 FROM name_ids n JOIN users u ON u.uid = n.uid WHERE n.name = ` + c.table + `.` + c.column + `)`); err != nil {
				return err
			}
		}
		if err := run(`UPDATE OR REPLACE ` + c.table + ` SET ` + c.column + ` = '#' || (SELECT uid FROM name_ids WHERE name = ` + c.table + `.` + c.column + `) WHERE ` + c.column + ` != ''`); err != nil {
			return err
		}
	}
	for _, c := range nameColumns {
		if err := run(`UPDATE ` + c.table + ` SET ` + c.column + ` = substr(` + c.column + `, 2) WHERE ` + c.column + ` LIKE '#%'`); err != nil {
			return err
		}
	}

	// The accounts table, with the number as its key instead of the name.
	for _, q := range []string{
		`CREATE TABLE users_by_id (
  uid          INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused
  name         TEXT NOT NULL,                     -- what people see; not unique
  username     TEXT NOT NULL,                     -- signs in; unique, never changes
  pass_hash    BLOB NOT NULL,
  salt         BLOB NOT NULL,
  created_at   INTEGER NOT NULL,
  invited_by   TEXT NOT NULL DEFAULT '',
  avatar       TEXT NOT NULL DEFAULT '',
  server_muted INTEGER NOT NULL DEFAULT 0,
  join_sound   INTEGER NOT NULL DEFAULT 0,
  leave_sound  INTEGER NOT NULL DEFAULT 0
)`,
		`INSERT INTO users_by_id(uid, name, username, pass_hash, salt, created_at, invited_by, avatar, server_muted, join_sound, leave_sound)
SELECT uid, name, username, pass_hash, salt, created_at, invited_by, avatar, server_muted, join_sound, leave_sound FROM users`,
		`DROP TABLE users`, // its indexes and trigger go too
		`ALTER TABLE users_by_id RENAME TO users`,
		`CREATE UNIQUE INDEX users_by_username ON users(username COLLATE NOCASE)`,
		`DELETE FROM sqlite_sequence WHERE name = 'users'`,
		`DROP TABLE name_ids`,
		`DROP TABLE IF EXISTS uid_seq`,
		`INSERT INTO settings(key, value) VALUES ('account_ids', '1')`,
	} {
		if err := run(q); err != nil {
			return err
		}
	}
	if err := run(`INSERT INTO sqlite_sequence(name, seq) VALUES ('users', ?)`, last); err != nil {
		return err
	}
	return tx.Commit()
}

func createFormerMembers(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS former_members (
  uid  INTEGER PRIMARY KEY,
  name TEXT NOT NULL
)`)
	return err
}

// nameOf is what an account is called now, or was when it was removed.
func (s *server) nameOf(user string) string {
	var name string
	if s.db.QueryRow(`SELECT name FROM users WHERE uid = ?1 UNION ALL SELECT name FROM former_members WHERE uid = ?1`, user).Scan(&name) != nil {
		return "Someone"
	}
	return name
}

// findUser looks up an account id sent by an app. Use the id it returns: the
// database would also take "01" for account 1, but permission checks wouldn't.
func (s *server) findUser(id string) (user string, ok bool) {
	err := s.db.QueryRow(`SELECT uid FROM users WHERE uid = ?`, id).Scan(&user)
	return user, err == nil
}

// forgetFormerMembers drops the names of removed accounts once nothing they
// left behind is still around.
func (s *server) forgetFormerMembers() error {
	_, err := s.db.Exec(`DELETE FROM former_members WHERE uid NOT IN (
  SELECT CAST(author AS INTEGER) FROM messages
  UNION SELECT CAST(pinned_by AS INTEGER) FROM messages
  UNION SELECT CAST(user AS INTEGER) FROM reactions
  UNION SELECT CAST(uploader AS INTEGER) FROM sounds
  UNION SELECT CAST(created_by AS INTEGER) FROM invites
  UNION SELECT CAST(invited_by AS INTEGER) FROM users
  UNION SELECT uid FROM dm_members)
AND NOT EXISTS (SELECT 1 FROM messages WHERE instr(content, '<@' || former_members.uid || '>') > 0)`)
	return err
}
