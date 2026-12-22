package main

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"time"
)

// Passwords: change your own, or (there's no email) enter a code on the sign-in
// screen with a new password. That's your recovery code, or a one-time reset
// code from an admin or from `hearth --reset-password`.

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
	if !s.checkPassword(w, r, user, in.Current) {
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
	code, exp, err := s.makeResetCode(target, user)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"code": code, "user": target, "expiresAt": exp.UnixMilli()})
}

// POST /api/auth/reset {"code": "...", "password": "..."}: sign in with a reset or recovery code and a new password.
func (s *server) resetPassword(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.mayTry(ip) {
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
	code := normalizeCode(in.Code)
	err := s.db.QueryRow(`SELECT user FROM password_resets WHERE code = ? AND expires_at > ?`,
		code, time.Now().UnixMilli()).Scan(&user)
	recovered := false
	if err != nil {
		user, recovered = s.userOfRecoveryCode(code)
	}
	if err != nil && !recovered {
		s.failedTry(ip)
		httpErr(w, 403, "that code isn't valid (reset codes expire after a day; ask an admin for a new one)")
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
	next := ""
	if recovered { // it's used up, so hand out the next one
		if next, err = s.newRecoveryCode(user); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	if err := s.startSession(w, r, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, signedUp{s.meFor(user), next})
}
