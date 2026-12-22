package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
)

// Account ids, @mentions and notification settings.
//
// Every account has a permanent number (users.uid). Mentions are stored by
// that number, <@12> for a person and <@&3> for a role, so they always show
// the current name, and the app looks authors up by it too.

func migrateNotify(db *sql.DB) error {
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'uid'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN uid INTEGER`); err != nil {
			return err
		}
	}
	_, err := db.Exec(`
UPDATE users SET uid = rowid WHERE uid IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS users_by_uid ON users(uid);
-- New accounts get the next number, never one that a removed account had:
-- old messages may still mention it.
CREATE TABLE IF NOT EXISTS uid_seq (last INTEGER NOT NULL);
INSERT INTO uid_seq SELECT 0 WHERE NOT EXISTS (SELECT 1 FROM uid_seq);
DROP TRIGGER IF EXISTS users_uid;
CREATE TRIGGER users_uid AFTER INSERT ON users WHEN NEW.uid IS NULL
BEGIN
  UPDATE uid_seq SET last = MAX(last, (SELECT COALESCE(MAX(uid), 0) FROM users)) + 1;
  UPDATE users SET uid = (SELECT last FROM uid_seq) WHERE rowid = NEW.rowid;
END;
UPDATE uid_seq SET last = MAX(last, (SELECT COALESCE(MAX(uid), 0) FROM users));
-- Per person: channel_id 0 is the whole server. level: all | mentions | none.
CREATE TABLE IF NOT EXISTS notify_prefs (
  user       TEXT NOT NULL COLLATE NOCASE,
  channel_id INTEGER NOT NULL,
  muted      INTEGER NOT NULL DEFAULT 0,
  level      TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (user, channel_id)
);`)
	if err != nil {
		return err
	}
	// Mentions from before account ids were stored as <@Display Name>: switch
	// them to <@uid> once.
	var done string
	if db.QueryRow(`SELECT value FROM settings WHERE key = 'mentions_by_id'`).Scan(&done) == nil {
		return nil
	}
	if _, err := db.Exec(`UPDATE messages SET content = REPLACE(content, '<@' || u.name || '>', '<@' || u.uid || '>')
FROM users u WHERE instr(messages.content, '<@' || u.name || '>') > 0`); err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO settings(key, value) VALUES ('mentions_by_id', '1')`)
	return err
}

func (s *server) uidOf(user string) int64 {
	var id int64
	_ = s.db.QueryRow(`SELECT uid FROM users WHERE name = ?`, user).Scan(&id)
	return id
}

var everyoneMention = "<@&" + strconv.FormatInt(everyoneRoleID, 10) + ">"

// checkMentions turns @everyone back into plain text for people who may not
// ping the whole server (it takes Manage messages).
func (s *server) checkMentions(user, content string) string {
	if strings.Contains(content, everyoneMention) && !s.can(user, PermManageMessages) {
		content = strings.ReplaceAll(content, everyoneMention, "@everyone")
	}
	return content
}

// mentionTokens are the strings in a message that mention user: their own
// <@uid>, and <@&role> for @everyone and each of their roles.
func (s *server) mentionTokens(user string) []string {
	out := []string{"<@" + strconv.FormatInt(s.uidOf(user), 10) + ">", everyoneMention}
	for _, r := range s.userRoleIDs(user) {
		if r != everyoneRoleID {
			out = append(out, "<@&"+strconv.FormatInt(r, 10)+">")
		}
	}
	return out
}

// countMentions counts unread messages in a channel (after lastRead, by
// others) that mention user or reply to them.
func (s *server) countMentions(user string, channelID, lastRead int64) int {
	tokens := s.mentionTokens(user)
	conds := make([]string, len(tokens))
	args := []any{channelID, lastRead, user}
	for i, t := range tokens {
		conds[i] = "instr(content, ?) > 0"
		args = append(args, t)
	}
	args = append(args, user)
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE channel_id = ? AND id > ? AND author <> ? COLLATE NOCASE
  AND (`+strings.Join(conds, " OR ")+` OR reply_to IN (SELECT id FROM messages WHERE author = ? COLLATE NOCASE))`, args...).Scan(&n)
	return n
}

type notifyPrefs struct {
	Muted bool   `json:"muted"`
	Level string `json:"level"` // server only: all | mentions | none
}

func (s *server) notifyPrefsOf(user string, channelID int64) notifyPrefs {
	var p notifyPrefs
	var muted int
	_ = s.db.QueryRow(`SELECT muted, level FROM notify_prefs WHERE user = ? AND channel_id = ?`, user, channelID).Scan(&muted, &p.Level)
	p.Muted = muted != 0
	if channelID == 0 && p.Level == "" {
		p.Level = "mentions"
	}
	return p
}

// PUT /api/me/notify {"channelId": 0 for the server, "muted": bool?, "level": "all"|"mentions"|"none"?}
func (s *server) setNotify(w http.ResponseWriter, r *http.Request, user string) {
	var req struct {
		ChannelID int64   `json:"channelId"`
		Muted     *bool   `json:"muted"`
		Level     *string `json:"level"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ChannelID != 0 && !s.canSee(user, req.ChannelID) {
		httpErr(w, 404, "no such channel")
		return
	}
	p := s.notifyPrefsOf(user, req.ChannelID)
	if req.Muted != nil {
		p.Muted = *req.Muted
	}
	if req.Level != nil {
		if req.ChannelID != 0 || (*req.Level != "all" && *req.Level != "mentions" && *req.Level != "none") {
			httpErr(w, 400, "level is all, mentions or none, for the server")
			return
		}
		p.Level = *req.Level
	}
	muted := 0
	if p.Muted {
		muted = 1
	}
	if _, err := s.db.Exec(`INSERT INTO notify_prefs(user, channel_id, muted, level) VALUES (?, ?, ?, ?)
ON CONFLICT(user, channel_id) DO UPDATE SET muted = excluded.muted, level = excluded.level`,
		user, req.ChannelID, muted, p.Level); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, p)
}
