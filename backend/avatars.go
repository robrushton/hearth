package main

import (
	"database/sql"
	"net/http"
)

// Profile pictures: an image in uploads/ that users.avatar points at. The
// retention pass keeps files any avatar uses.

const maxAvatarBytes = 5 << 20

func migrateAvatars(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'avatar'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := db.Exec(`ALTER TABLE users ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`)
	return err
}

// setAvatar takes a multipart "file" image as the signed-in user's picture.
func (s *server) setAvatar(w http.ResponseWriter, r *http.Request, user string) {
	url, ok := s.saveImage(w, r, maxAvatarBytes)
	if !ok {
		return
	}
	s.storeAvatar(w, user, url)
}

func (s *server) clearAvatar(w http.ResponseWriter, r *http.Request, user string) {
	s.storeAvatar(w, user, "")
}

func (s *server) storeAvatar(w http.ResponseWriter, user, url string) {
	if _, err := s.db.Exec(`UPDATE users SET avatar = ? WHERE name = ?`, url, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.broadcast(event{Type: "avatar_changed", User: user, Avatar: &url})
	writeJSON(w, 200, map[string]string{"avatar": url})
}
