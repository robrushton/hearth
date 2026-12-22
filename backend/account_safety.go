package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// Guessing passwords and codes is limited per address and, for passwords, per
// account too. Both are kept in the database, so a restart doesn't reset them.
// Everyone can also have a recovery code: a way back in without an admin.

const (
	maxFails          = 10 // per address...
	failWindow        = 10 * time.Minute
	maxAccountFails   = 50 // ...and per account, from addresses it hasn't been used from
	accountFailWindow = time.Hour
	knownAddrLife     = 365 * 24 * time.Hour
)

func migrateAccountSafety(db *sql.DB) error {
	_, err := db.Exec(`
-- Wrong passwords and codes: who is "ip:<address>" or "user:<username>".
CREATE TABLE IF NOT EXISTS auth_fails (
  who TEXT NOT NULL,
  at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS auth_fails_by_who ON auth_fails(who, at);
-- Addresses each account has signed in from: strangers guessing its password
-- can't lock these out.
CREATE TABLE IF NOT EXISTS known_addrs (
  uid  INTEGER NOT NULL,
  addr TEXT NOT NULL,
  at   INTEGER NOT NULL,
  PRIMARY KEY (uid, addr)
);
-- SHA-256 of each account's recovery code (long and random, so no salt needed).
CREATE TABLE IF NOT EXISTS recovery_codes (
  uid        INTEGER PRIMARY KEY,
  hash       TEXT NOT NULL UNIQUE,
  created_at INTEGER NOT NULL
);`)
	return err
}

// ---------- limits ----------

func (s *server) recentFails(who string, window time.Duration) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM auth_fails WHERE who = ? AND at > ?`, who, time.Now().Add(-window).UnixMilli()).Scan(&n)
	return n
}

// mayTry says whether ip may try another password or code.
func (s *server) mayTry(ip string) bool { return s.recentFails("ip:"+ip, failWindow) < maxFails }

// failedTry counts a wrong password or code. Never call it inside a
// transaction: there is one database connection, so it would wait forever.
func (s *server) failedTry(ip string) { s.addFail("ip:" + ip) }

func (s *server) addFail(who string) {
	now := time.Now()
	if _, err := s.db.Exec(`DELETE FROM auth_fails WHERE at < ?`, now.Add(-accountFailWindow).UnixMilli()); err != nil {
		log.Printf("sign-in limits: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO auth_fails(who, at) VALUES (?, ?)`, who, now.UnixMilli()); err != nil {
		log.Printf("sign-in limits: %v", err)
	}
}

// accountKey is who failed sign-ins to username count against. Accounts that
// don't exist are counted the same, so the limit doesn't tell which ones do.
func accountKey(username string) string { return "user:" + strings.ToLower(username) }

func (s *server) knownAddr(username, ip string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM known_addrs k JOIN users u ON u.uid = k.uid WHERE u.username = ? COLLATE NOCASE AND k.addr = ?`, username, ip).Scan(&n)
	return n > 0
}

func (s *server) rememberAddr(user, ip string) {
	now := time.Now()
	_, _ = s.db.Exec(`INSERT INTO known_addrs(uid, addr, at) SELECT uid, ?2, ?3 FROM users WHERE name = ?1
ON CONFLICT(uid, addr) DO UPDATE SET at = excluded.at`, user, ip, now.UnixMilli())
	_, _ = s.db.Exec(`DELETE FROM known_addrs WHERE at < ?`, now.Add(-knownAddrLife).UnixMilli())
}

// clientIP is the address limits go by. IPv6 connections usually have a whole
// /64 to pick addresses from, so that counts as one.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	a = a.Unmap().WithZone("")
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// ---------- names ----------

var errNameHasHistory = errors.New("someone who was here before used that name, and their messages are still around; pick another")

// nameHasHistory says whether a name nobody has now still has messages or
// reactions, which would look like they came from whoever takes it.
func nameHasHistory(q interface {
	QueryRow(string, ...any) *sql.Row
}, name string) bool {
	var n int
	_ = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE author = ?1 COLLATE NOCASE)
  OR EXISTS(SELECT 1 FROM reactions WHERE user = ?1 COLLATE NOCASE)`, name).Scan(&n)
	return n > 0
}

// ---------- recovery codes ----------

func hashRecovery(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

// newRecoveryCode makes and stores user's recovery code, replacing any older one.
func (s *server) newRecoveryCode(user string) (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	code := string(b)
	if _, err := s.db.Exec(`INSERT INTO recovery_codes(uid, hash, created_at) SELECT uid, ?2, ?3 FROM users WHERE name = ?1
ON CONFLICT(uid) DO UPDATE SET hash = excluded.hash, created_at = excluded.created_at`,
		user, hashRecovery(code), time.Now().UnixMilli()); err != nil {
		return "", err
	}
	return code[:5] + "-" + code[5:10] + "-" + code[10:15] + "-" + code[15:], nil
}

func (s *server) userOfRecoveryCode(code string) (string, bool) {
	var user string
	err := s.db.QueryRow(`SELECT u.name FROM recovery_codes c JOIN users u ON u.uid = c.uid WHERE c.hash = ?`, hashRecovery(code)).Scan(&user)
	return user, err == nil
}

// checkPassword checks user's password for a sensitive change, answering the
// request itself if it's wrong.
func (s *server) checkPassword(w http.ResponseWriter, r *http.Request, user, password string) bool {
	ip := clientIP(r)
	if !s.mayTry(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return false
	}
	var hash, salt []byte
	if err := s.db.QueryRow(`SELECT pass_hash, salt FROM users WHERE name = ?`, user).Scan(&hash, &salt); err != nil {
		httpErr(w, 500, err.Error())
		return false
	}
	if subtle.ConstantTimeCompare(hashPassword(password, salt), hash) != 1 {
		s.failedTry(ip)
		httpErr(w, 403, "your current password is wrong")
		return false
	}
	return true
}

// POST /api/me/recovery-code {"current": "..."}: a new recovery code; the old one stops working.
func (s *server) makeRecoveryCode(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Current string `json:"current"`
	}
	if !readJSON(w, r, &in) || !s.checkPassword(w, r, user, in.Current) {
		return
	}
	code, err := s.newRecoveryCode(user)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]string{"code": code})
}

// signedUp is the reply to signing up or using a recovery code: the account,
// and its new recovery code (shown once).
type signedUp struct {
	me
	RecoveryCode string `json:"recoveryCode,omitempty"`
}

// ---------- hearth --reset-password ----------

// makeResetCode stores a one-time code that lets target (a display name) set a new password.
func (s *server) makeResetCode(target, by string) (string, time.Time, error) {
	code, exp := newCode(), time.Now().Add(resetCodeLife)
	if _, err := s.db.Exec(`DELETE FROM password_resets WHERE user = ?`, target); err != nil {
		return "", exp, err
	}
	_, err := s.db.Exec(`INSERT INTO password_resets(code, user, created_by, expires_at) VALUES (?, ?, ?, ?)`, code, target, by, exp.UnixMilli())
	return code, exp, err
}

// consoleReset is for whoever runs the server, when no admin can sign in.
func (s *server) consoleReset(username string) error {
	var name string
	if err := s.db.QueryRow(`SELECT name FROM users WHERE username = ? COLLATE NOCASE`, username).Scan(&name); err != nil {
		return fmt.Errorf("no account signs in as %q", username)
	}
	code, exp, err := s.makeResetCode(name, "")
	if err != nil {
		return err
	}
	fmt.Printf("\n  Reset code for %s: %s\n\n  On the sign-in screen, choose \"Forgot your password?\" and enter it with a new password.\n  It works once, until %s.\n\n",
		username, formatCode(code), exp.Format("Mon 15:04"))
	return nil
}
