package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode"
)

// Server-wide settings that admins change from the app (hearth.json holds the
// ones you set before starting the server).

const defaultServerName = "Hearth"

func migrateSettings(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);`)
	return err
}

func (s *server) setting(key, fallback string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return fallback
	}
	return v
}

func (s *server) serverName() string { return s.setting("server_name", defaultServerName) }

func checkServerName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := len([]rune(name)); n < 2 || n > 40 {
		return "", errors.New("server names are 2–40 characters")
	}
	for _, r := range name {
		if !unicode.IsPrint(r) {
			return "", errors.New("server names can't contain control characters")
		}
	}
	return name, nil
}

// renameServer changes the name shown at the top of everyone's sidebar.
func (s *server) renameServer(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := checkServerName(req.Name)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if _, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES ('server_name', ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, name); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.broadcast(event{Type: "server_updated", ServerName: name})
	writeJSON(w, 200, map[string]string{"name": name})
}
