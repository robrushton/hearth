package main

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Sign-up is invite-only. Members with Create invites (admins always) make
// codes; a code is checked first, then spent when the account is created.
// A server with no accounts yet prints a one-time setup code to its log
// instead, for the first account, which becomes admin.

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789" // no 0/O, 1/I/L

func newCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b)
}

// normalizeCode accepts "abcd-efgh", " ABCD EFGH " and so on.
func normalizeCode(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, s)
}

func formatCode(c string) string {
	if len(c) == 8 {
		return c[:4] + "-" + c[4:]
	}
	return c
}

func migrateInvites(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS invites (
  code       TEXT PRIMARY KEY,
  created_by TEXT NOT NULL COLLATE NOCASE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL DEFAULT 0, -- unix millis; 0 = never
  max_uses   INTEGER NOT NULL DEFAULT 1, -- 0 = unlimited
  uses       INTEGER NOT NULL DEFAULT 0,
  revoked    INTEGER NOT NULL DEFAULT 0
);`)
	if err != nil {
		return err
	}
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'invited_by'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN invited_by TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// Sign-in username, separate from the (changeable) display name. Accounts
	// made before the split sign in with what was their name.
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'username'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN username TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	_, err = db.Exec(`UPDATE users SET username = name WHERE username = '';
CREATE UNIQUE INDEX IF NOT EXISTS users_by_username ON users(username COLLATE NOCASE);`)
	return err
}

func (s *server) userCount() int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n
}

// ensureSetupCode makes and logs a setup code while the server has no accounts.
func (s *server) ensureSetupCode() {
	if s.userCount() > 0 {
		return
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupCode == "" {
		s.setupCode = newCode()
	}
	log.Printf("No accounts yet. Create the first (admin) account with setup code: %s", formatCode(s.setupCode))
}

var errBadCode = errors.New("that code isn't valid: it may be mistyped, expired, used up or revoked")

// validInvite says whether code would currently let someone sign up.
func (s *server) validInvite(q interface {
	QueryRow(string, ...any) *sql.Row
}, code string) bool {
	var n int
	_ = q.QueryRow(`SELECT COUNT(*) FROM invites WHERE code = ? AND revoked = 0
AND (expires_at = 0 OR expires_at > ?) AND (max_uses = 0 OR uses < max_uses)`, code, time.Now().UnixMilli()).Scan(&n)
	return n > 0
}

func (s *server) checkSetupCode(code string) bool {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	return s.setupCode != "" && code == s.setupCode
}

// checkInvite lets the sign-up screen confirm a code before asking for a
// name and password. It doesn't spend the code.
func (s *server) checkInvite(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.limiter.allow(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	code := normalizeCode(in.Code)
	ok := false
	if s.userCount() == 0 {
		ok = s.checkSetupCode(code)
	} else {
		ok = s.validInvite(s.db, code)
	}
	if !ok {
		s.limiter.fail(ip)
		httpErr(w, 400, errBadCode.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// spendInvite uses up one use of code inside tx and returns who made it.
// For a server's first account it checks the setup code instead.
func (s *server) spendInvite(tx *sql.Tx, code string) (createdBy string, err error) {
	var users int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		return "", err
	}
	if users == 0 {
		if !s.checkSetupCode(code) {
			return "", errBadCode
		}
		return "", nil
	}
	res, err := tx.Exec(`UPDATE invites SET uses = uses + 1 WHERE code = ? AND revoked = 0
AND (expires_at = 0 OR expires_at > ?) AND (max_uses = 0 OR uses < max_uses)`, code, time.Now().UnixMilli())
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", errBadCode
	}
	err = tx.QueryRow(`SELECT created_by FROM invites WHERE code = ?`, code).Scan(&createdBy)
	return createdBy, err
}

type Invite struct {
	Code      string `json:"code"`
	CreatedBy string `json:"createdBy"`
	CreatedAt int64  `json:"createdAt"`
	ExpiresAt int64  `json:"expiresAt"` // 0 = never
	MaxUses   int    `json:"maxUses"`   // 0 = unlimited
	Uses      int    `json:"uses"`
}

// listInvites returns the codes that still work, newest first.
func (s *server) listInvites(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermCreateInvites) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	rows, err := s.db.Query(`SELECT code, created_by, created_at, expires_at, max_uses, uses FROM invites
WHERE revoked = 0 AND (expires_at = 0 OR expires_at > ?) AND (max_uses = 0 OR uses < max_uses)
ORDER BY created_at DESC`, time.Now().UnixMilli())
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var in Invite
		if rows.Scan(&in.Code, &in.CreatedBy, &in.CreatedAt, &in.ExpiresAt, &in.MaxUses, &in.Uses) == nil {
			in.Code = formatCode(in.Code)
			out = append(out, in)
		}
	}
	writeJSON(w, 200, out)
}

func (s *server) createInvite(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermCreateInvites) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var in struct {
		ExpiresInHours int `json:"expiresInHours"` // 0 = never
		MaxUses        int `json:"maxUses"`        // 0 = unlimited
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ExpiresInHours < 0 || in.ExpiresInHours > 24*365 || in.MaxUses < 0 || in.MaxUses > 1000 {
		httpErr(w, 400, "expiry must be 0–8760 hours and uses 0–1000")
		return
	}
	now := time.Now()
	inv := Invite{Code: newCode(), CreatedBy: user, CreatedAt: now.UnixMilli(), MaxUses: in.MaxUses}
	if in.ExpiresInHours > 0 {
		inv.ExpiresAt = now.Add(time.Duration(in.ExpiresInHours) * time.Hour).UnixMilli()
	}
	if _, err := s.db.Exec(`INSERT INTO invites(code, created_by, created_at, expires_at, max_uses) VALUES (?,?,?,?,?)`,
		inv.Code, inv.CreatedBy, inv.CreatedAt, inv.ExpiresAt, inv.MaxUses); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	inv.Code = formatCode(inv.Code)
	writeJSON(w, 201, inv)
}

func (s *server) revokeInvite(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermCreateInvites) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	_, err := s.db.Exec(`UPDATE invites SET revoked = 1 WHERE code = ?`, normalizeCode(r.PathValue("code")))
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------- brute-force limit ----------

// failLimiter blocks an address after too many wrong codes or passwords.
type failLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

const (
	maxFails   = 10
	failWindow = 10 * time.Minute
)

func (l *failLimiter) recent(ip string) []time.Time {
	cut := time.Now().Add(-failWindow)
	kept := l.fails[ip][:0]
	for _, t := range l.fails[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, ip)
		return nil
	}
	l.fails[ip] = kept
	return kept
}

func (l *failLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip)) < maxFails
}

func (l *failLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	l.fails[ip] = append(l.recent(ip), time.Now())
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
