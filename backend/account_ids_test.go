package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// A database from v0.2.0 and before, where everything went by display name.
// "3" is a name here on purpose: it's also Bob's account number.
const byNameDB = `
CREATE TABLE channels (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, kind TEXT NOT NULL, dm INTEGER NOT NULL DEFAULT 0);
CREATE TABLE messages (id INTEGER PRIMARY KEY AUTOINCREMENT, channel_id INTEGER NOT NULL, author TEXT NOT NULL, content TEXT NOT NULL,
  image_url TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, pinned_at INTEGER NOT NULL DEFAULT 0, pinned_by TEXT NOT NULL DEFAULT '');
CREATE TABLE users (name TEXT PRIMARY KEY COLLATE NOCASE, pass_hash BLOB NOT NULL, salt BLOB NOT NULL, created_at INTEGER NOT NULL,
  username TEXT NOT NULL DEFAULT '', invited_by TEXT NOT NULL DEFAULT '', uid INTEGER, avatar TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX users_by_username ON users(username COLLATE NOCASE);
CREATE UNIQUE INDEX users_by_uid ON users(uid);
CREATE TABLE uid_seq (last INTEGER NOT NULL);
INSERT INTO uid_seq VALUES (9);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
INSERT INTO settings VALUES ('mentions_by_id', '1');
CREATE TABLE dm_members (channel_id INTEGER NOT NULL, uid INTEGER NOT NULL, former TEXT NOT NULL DEFAULT '', PRIMARY KEY (channel_id, uid));
CREATE TABLE user_roles (user TEXT NOT NULL COLLATE NOCASE, role_id INTEGER NOT NULL, PRIMARY KEY (user, role_id));
CREATE TABLE user_volumes (owner TEXT NOT NULL, target TEXT NOT NULL, voice REAL NOT NULL DEFAULT 1, stream REAL NOT NULL DEFAULT 1, PRIMARY KEY (owner, target));
CREATE TABLE reactions (message_id INTEGER NOT NULL, user TEXT NOT NULL, emoji TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY (message_id, user, emoji));
CREATE TABLE sessions (token TEXT PRIMARY KEY, user TEXT NOT NULL COLLATE NOCASE, expires_at INTEGER NOT NULL);
INSERT INTO channels(id, name, kind, dm) VALUES (1, 'general', 'text', 0), (2, 'General', 'voice', 0), (3, 'Direct message', 'text', 1);
INSERT INTO users(name, username, uid, invited_by, pass_hash, salt, created_at) VALUES
  ('Ada L', 'ada', 1, '', x'00', x'00', 1), ('3', 'three', 2, 'Ada L', x'00', x'00', 1), ('Bob', 'bob', 3, 'ada l', x'00', x'00', 1);
INSERT INTO messages(id, channel_id, author, content, created_at, pinned_at, pinned_by) VALUES
  (1, 1, 'Ada L', 'hi <@3>', 1, 5, 'Bob'), (2, 1, 'bob', 'x', 1, 0, ''), (3, 1, '3', 'y', 1, 0, ''), (4, 1, 'Kicked', 'z', 1, 0, ''), (5, 3, 'Gone', 'dm', 1, 0, '');
INSERT INTO dm_members VALUES (3, 1, ''), (3, 7, 'Gone');
INSERT INTO user_roles VALUES ('ada l', 2), ('Kicked', 2);
INSERT INTO user_volumes VALUES ('3', 'Ada L', 0.5, 1), ('Bob', 'Ada L', 1.5, 1), ('Ada L', 'Kicked', 2, 1);
INSERT INTO reactions VALUES (1, '3', '🔥', 1), (1, 'Bob', '🔥', 2), (1, 'Kicked', '🔥', 3);
INSERT INTO sessions VALUES ('tok', 'Bob', 9999999999999);`

func TestSwitchToAccountIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(byNameDB); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for range 2 { // the second time must change nothing
		db, err := openDB(path)
		if err != nil {
			t.Fatal(err)
		}
		all := func(q string) string {
			var out sql.NullString
			if err := db.QueryRow(q).Scan(&out); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			return out.String
		}
		for _, c := range []struct{ q, want string }{
			{`SELECT group_concat(uid || name || '/' || username || '/' || invited_by, ' ') FROM (SELECT * FROM users ORDER BY uid)`, "1Ada L/ada/ 23/three/1 3Bob/bob/1"},
			{`SELECT group_concat(uid || name, ' ') FROM (SELECT * FROM former_members ORDER BY uid)`, "7Gone 10Kicked"},
			{`SELECT group_concat(author, ' ') FROM (SELECT * FROM messages ORDER BY id)`, "1 3 2 10 7"},
			{`SELECT content || pinned_by FROM messages WHERE id = 1`, "hi <@3>3"},
			{`SELECT group_concat(user || role_id, ' ') FROM user_roles`, "12"},
			{`SELECT group_concat(owner || '>' || target || '=' || voice, ' ') FROM (SELECT * FROM user_volumes ORDER BY owner)`, "2>1=0.5 3>1=1.5"},
			{`SELECT group_concat(user, ' ') FROM (SELECT * FROM reactions ORDER BY created_at)`, "2 3 10"},
			{`SELECT group_concat(user, ' ') FROM sessions`, "3"},
		} {
			if got := all(c.q); got != c.want {
				t.Errorf("%s\n got %q\nwant %q", c.q, got, c.want)
			}
		}
		db.Close()
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "chat-before-account-ids.db")); err != nil {
		t.Error("the old database wasn't kept")
	}
	db, _ := openDB(path)
	defer db.Close()
	res, err := db.Exec(`INSERT INTO users(name, username, pass_hash, salt, created_at) VALUES ('Bob', 'bob2', x'00', x'00', 1)`)
	if err != nil {
		t.Fatalf("a second Bob: %v", err)
	}
	if id, _ := res.LastInsertId(); id != 11 {
		t.Errorf("new account number %d, want 11: 1 to 10 have been used", id)
	}
}

// Someone who's removed keeps their name on what they wrote, and a new
// account of the same name is someone else.
func TestKickedNameCanBeUsedAgain(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	register(t, s, h, "Bob")
	old := idOf(s, "Bob")
	m, _ := s.insertMessage(Message{ChannelID: 1, AuthorID: old, Content: "hi"})
	if st, _ := owner.do("DELETE", "/api/users/"+old, nil); st != 204 {
		t.Fatalf("kick: %d", st)
	}
	if got, _ := s.getMessage(m.ID); got.Author != "Bob" || got.AuthorID != old {
		t.Fatalf("after the kick: %+v", got)
	}
	code := newCode()
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES (?, '1', 0)`, code)
	c := &tc{t: t, h: h}
	st, out := c.do("POST", "/api/auth/register", credentials{Username: "bob", Password: "password123", Code: code, DisplayName: "Bob"})
	if st != 201 || out["id"] == old {
		t.Fatalf("a new Bob: %d %v (old id %s)", st, out, old)
	}
	if _, err := s.editMessage(m.ID, out["id"].(string), "mine now"); err != errNotAuthor {
		t.Fatalf("the new Bob edited the old one's message: %v", err)
	}
	// Forgotten once their last message goes.
	left := func() (n int) {
		s.db.QueryRow(`SELECT COUNT(*) FROM former_members`).Scan(&n)
		return n
	}
	if _ = s.forgetFormerMembers(); left() != 1 {
		t.Fatal("forgotten too early")
	}
	s.db.Exec(`DELETE FROM messages`)
	if err := s.forgetFormerMembers(); err != nil || left() != 0 {
		t.Fatalf("not forgotten: %v", err)
	}
}
