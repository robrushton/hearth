package main

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Who may open an uploaded file: profile pictures and soundboard clips are for
// every member; a message's attachment is for people who can see the
// message. A file that isn't in a message yet belongs to whoever uploaded it.

var uploadName = regexp.MustCompile(`^[0-9a-f]{24}\.[a-z0-9]{2,5}$`)

const uploadsSchema = `
CREATE TABLE IF NOT EXISTS pending_uploads (
  url        TEXT PRIMARY KEY,
  user       TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS upload_files (
  url TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  size INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_by_image ON messages(image_url) WHERE image_url <> '';
DELETE FROM pending_uploads WHERE EXISTS (
  SELECT 1 FROM messages WHERE image_url = pending_uploads.url AND image_url <> ''
);
CREATE TRIGGER IF NOT EXISTS finish_upload AFTER INSERT ON messages WHEN NEW.image_url <> ''
BEGIN
  DELETE FROM pending_uploads WHERE url = NEW.image_url;
END;
CREATE TRIGGER IF NOT EXISTS forget_upload AFTER DELETE ON messages WHEN OLD.image_url LIKE '%.file'
BEGIN
  DELETE FROM upload_files WHERE url = OLD.image_url AND NOT EXISTS
    (SELECT 1 FROM messages WHERE image_url = OLD.image_url AND image_url <> '');
END;
`

// Documents use opaque disk names and are always downloaded. The original
// basename is only for display and Content-Disposition, never a path.
func downloadName(name string, head []byte) string {
	name = strings.TrimSpace(name)
	if len(name) > 180 || !utf8.ValidString(name) || !filepath.IsLocal(name) ||
		strings.ContainsAny(name, "/\\:*?\"<>|") ||
		strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return ""
	}
	kind := http.DetectContentType(head)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".csv":
		if strings.HasPrefix(kind, "text/plain") {
			return name
		}
	case ".pdf":
		if kind == "application/pdf" {
			return name
		}
	case ".zip", ".docx", ".xlsx", ".pptx":
		if kind == "application/zip" {
			return name
		}
	}
	return ""
}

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
	if st, err := os.Stat(filepath.Join(s.cfg.DataDir, "uploads", name)); err != nil || !st.Mode().IsRegular() {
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
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasSuffix(name, ".file") {
		var filename string
		if err := s.db.QueryRow(`SELECT name FROM upload_files WHERE url = ?`, url).Scan(&filename); err != nil {
			httpErr(w, 404, "no such file")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	// Browsers may keep a copy but ask before each use, so losing access counts.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeFile(w, r, filepath.Join(s.cfg.DataDir, "uploads", name))
}
