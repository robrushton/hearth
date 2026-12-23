package main

import (
	"net/http"
	"path/filepath"
	"regexp"
	"time"
)

// Who may open an uploaded file: profile pictures and soundboard clips are for
// every member; a message's image or video is for people who can see the
// message. A file that isn't in a message yet belongs to whoever uploaded it.

var uploadName = regexp.MustCompile(`^[0-9a-f]{24}\.[a-z0-9]{2,5}$`)

const uploadsSchema = `
CREATE TABLE IF NOT EXISTS pending_uploads (
  url        TEXT PRIMARY KEY,
  user       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_by_image ON messages(image_url) WHERE image_url <> '';
`

// rememberUpload notes who uploaded url, until it's in a message.
func (s *server) rememberUpload(url, user string) error {
	now := time.Now()
	_, _ = s.db.Exec(`DELETE FROM pending_uploads WHERE created_at < ?`, now.Add(-24*time.Hour).UnixMilli())
	_, err := s.db.Exec(`INSERT INTO pending_uploads(url, user, created_at) VALUES (?, ?, ?)`, url, user, now.UnixMilli())
	return err
}

// mayPost says whether user can put url in a message: they uploaded it, or
// it's in a message they can see. Without this, knowing a file's name would be
// enough to open it, by posting it yourself.
func (s *server) mayPost(user, url string) bool {
	name, ok := cutUpload(url)
	if !ok || !uploadName.MatchString(name) {
		return false
	}
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM pending_uploads WHERE url = ? AND user = ?`, url, user).Scan(&n)
	return n > 0 || s.seesInMessage(user, url)
}

func cutUpload(url string) (string, bool) {
	const p = "/uploads/"
	if len(url) <= len(p) || url[:len(p)] != p {
		return "", false
	}
	return url[len(p):], true
}

func (s *server) seesInMessage(user, url string) bool {
	rows, err := s.db.Query(`SELECT DISTINCT channel_id FROM messages WHERE image_url = ? AND image_url <> ''`, url)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var ch int64
		if rows.Scan(&ch) == nil && s.canSee(user, ch) { // canSee doesn't use the database
			return true
		}
	}
	return false
}

// GET /uploads/{name}
func (s *server) serveUpload(w http.ResponseWriter, r *http.Request, user string) {
	name := r.PathValue("name")
	url := "/uploads/" + name
	ok := uploadName.MatchString(name)
	if ok {
		var shared int
		_ = s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM users WHERE avatar = ?) + (SELECT COUNT(*) FROM sounds WHERE url = ?)`, url, url).Scan(&shared)
		ok = shared > 0 || s.mayPost(user, url)
	}
	if !ok {
		httpErr(w, 404, "no such file")
		return
	}
	// Browsers may keep a copy but ask before each use, so losing access counts.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeFile(w, r, filepath.Join(s.cfg.DataDir, "uploads", name))
}
