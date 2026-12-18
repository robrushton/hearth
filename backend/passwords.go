package main

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"net/http"
	"time"
)

// Passwords: change your own, or (there's no email) an admin makes a one-time
// reset code that the person enters on the sign-in screen with a new password.

const resetCodeLife = 24 * time.Hour

func migratePasswords(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS password_resets (
  code       TEXT PRIMARY KEY,
  user       TEXT NOT NULL COLLATE NOCASE,
  created_by TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);`)
	return err
}

func validPassword(p string) bool { return len(p) >= 8 && len(p) <= 200 }

// setPassword stores a new password and signs the account out everywhere
// except the session keepToken ("" signs out everywhere).
func (s *server) setPassword(user, password, keepToken string) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET pass_hash = ?, salt = ? WHERE name = ?`, hashPassword(password, salt), salt, user); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user = ? AND token <> ?`, user, keepToken); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM password_resets WHERE user = ?`, user); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.hub.disconnectUser(user, keepToken)
	return nil
}

// PUT /api/me/password {"current": "...", "password": "..."}
func (s *server) changePassword(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Current  string `json:"current"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	ip := clientIP(r)
	if !s.limiter.allow(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return
	}
	var hash, salt []byte
	if err := s.db.QueryRow(`SELECT pass_hash, salt FROM users WHERE name = ?`, user).Scan(&hash, &salt); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if subtle.ConstantTimeCompare(hashPassword(in.Current, salt), hash) != 1 {
		s.limiter.fail(ip)
		httpErr(w, 403, "your current password is wrong")
		return
	}
	if !validPassword(in.Password) {
		httpErr(w, 400, "passwords need at least 8 characters")
		return
	}
	token := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		token = c.Value
	}
	if err := s.setPassword(user, in.Password, token); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

// POST /api/users/{name}/password-reset: an admin makes a reset code for someone.
func (s *server) createPasswordReset(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var target string
	if err := s.db.QueryRow(`SELECT name FROM users WHERE name = ?`, r.PathValue("name")).Scan(&target); err != nil {
		httpErr(w, 404, "no such member")
		return
	}
	code := newCode()
	exp := time.Now().Add(resetCodeLife).UnixMilli()
	if _, err := s.db.Exec(`DELETE FROM password_resets WHERE user = ?`, target); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if _, err := s.db.Exec(`INSERT INTO password_resets(code, user, created_by, expires_at) VALUES (?, ?, ?, ?)`, code, target, user, exp); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"code": code, "user": target, "expiresAt": exp})
}

// POST /api/auth/reset {"code": "...", "password": "..."}: sign in with a reset code and a new password.
func (s *server) resetPassword(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.limiter.allow(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return
	}
	var in struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var user string
	err := s.db.QueryRow(`SELECT user FROM password_resets WHERE code = ? AND expires_at > ?`,
		normalizeCode(in.Code), time.Now().UnixMilli()).Scan(&user)
	if err != nil {
		s.limiter.fail(ip)
		httpErr(w, 403, "that reset code isn't valid (it may have expired; ask an admin for a new one)")
		return
	}
	if !validPassword(in.Password) {
		httpErr(w, 400, "passwords need at least 8 characters")
		return
	}
	if err := s.setPassword(user, in.Password, ""); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if err := s.startSession(w, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, s.meFor(user))
}
