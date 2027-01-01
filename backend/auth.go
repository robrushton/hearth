package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- permissions ----------

// Permission bits. A user's permissions are @everyone's plus every role they
// hold; Administrator implies all of them and ignores channel restrictions.
const (
	PermAdmin int64 = 1 << iota
	PermManageRoles
	PermManageChannels
	PermManageMessages // delete anyone's messages, pin/unpin
	PermPinMessages
	PermSendMessages
	PermUploadImages
	PermAddReactions
	PermConnect // join voice channels
	PermSpeak
	PermStream        // screen share and webcam
	PermCreateInvites // make and revoke sign-up codes
	PermKickMembers   // remove someone's account from the server
	PermMoveMembers   // server-mute people and move them between voice channels
	PermSoundboard    // play, upload and pick soundboard sounds
	permCount         = iota
)

const permAll int64 = 1<<permCount - 1

// What @everyone can do on a new server: everything the app allowed before roles.
const defaultEveryonePerms = PermPinMessages | PermSendMessages | PermUploadImages | PermAddReactions |
	PermConnect | PermSpeak | PermStream | PermSoundboard

const everyoneRoleID int64 = 1

type Role struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Perms    int64  `json:"perms"`
	Position int    `json:"position"`
}

func migrateAuth(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS users (
  name       TEXT PRIMARY KEY COLLATE NOCASE,
  pass_hash  BLOB NOT NULL,
  salt       BLOB NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  token      TEXT PRIMARY KEY,
  user       TEXT NOT NULL COLLATE NOCASE,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS roles (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  name     TEXT NOT NULL,
  color    TEXT NOT NULL DEFAULT '',
  perms    INTEGER NOT NULL DEFAULT 0,
  position INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS user_roles (
  user    TEXT NOT NULL COLLATE NOCASE,
  role_id INTEGER NOT NULL,
  PRIMARY KEY (user, role_id)
);
-- Which roles may see a private channel (channels.private = 1).
CREATE TABLE IF NOT EXISTS channel_roles (
  channel_id INTEGER NOT NULL,
  role_id    INTEGER NOT NULL,
  PRIMARY KEY (channel_id, role_id)
);`)
	if err != nil {
		return err
	}
	var has int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channels') WHERE name = 'private'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		if _, err := db.Exec(`ALTER TABLE channels ADD COLUMN private INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM roles`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		_, err = db.Exec(`INSERT INTO roles(id, name, color, perms, position) VALUES
  (1, '@everyone', '', ?, 0), (2, 'Admin', '#e5484d', ?, 1000)`, defaultEveryonePerms, PermAdmin)
	}
	return err
}

// authz is an in-memory copy of roles, role membership and channel access,
// reloaded after every change, so permission checks never hit the database.
type authz struct {
	mu        sync.RWMutex
	roles     map[int64]Role
	userRoles map[string][]int64 // user -> role ids
	private   map[int64]bool     // channel id -> private
	chanRoles map[int64][]int64  // private channel id -> roles that may see it
	parent    map[int64]int64    // thread id -> the channel it belongs to
	dms       map[int64][]string // direct message id -> its people
	reload    sync.Mutex         // one reload at a time, so an older one can't finish last
}

func (s *server) reloadAuthz() error {
	s.az.reload.Lock()
	defer s.az.reload.Unlock()
	roles := map[int64]Role{}
	userRoles := map[string][]int64{}
	private := map[int64]bool{}
	chanRoles := map[int64][]int64{}
	parent := map[int64]int64{}

	rows, err := s.db.Query(`SELECT id, name, color, perms, position FROM roles`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.Name, &r.Color, &r.Perms, &r.Position); err != nil {
			rows.Close()
			return err
		}
		roles[r.ID] = r
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT user, role_id FROM user_roles`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var u string
		var id int64
		if err := rows.Scan(&u, &id); err != nil {
			rows.Close()
			return err
		}
		userRoles[u] = append(userRoles[u], id)
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT id FROM channels WHERE private = 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		private[id] = true
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT id, parent_id FROM channels WHERE parent_id != 0`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, p int64
		if err := rows.Scan(&id, &p); err != nil {
			rows.Close()
			return err
		}
		parent[id] = p
	}
	rows.Close()
	rows, err = s.db.Query(`SELECT channel_id, role_id FROM channel_roles`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var ch, id int64
		if err := rows.Scan(&ch, &id); err != nil {
			rows.Close()
			return err
		}
		chanRoles[ch] = append(chanRoles[ch], id)
	}
	rows.Close()

	dms, err := s.loadDMs()
	if err != nil {
		return err
	}

	s.az.mu.Lock()
	s.az.roles, s.az.userRoles, s.az.private, s.az.chanRoles, s.az.parent, s.az.dms = roles, userRoles, private, chanRoles, parent, dms
	s.az.mu.Unlock()
	return nil
}

// perms returns everything user may do (all bits for administrators).
func (s *server) perms(user string) int64 {
	s.az.mu.RLock()
	defer s.az.mu.RUnlock()
	p := s.az.roles[everyoneRoleID].Perms
	for _, id := range s.az.userRoles[user] {
		p |= s.az.roles[id].Perms
	}
	if p&PermAdmin != 0 {
		return permAll
	}
	return p
}

func (s *server) can(user string, p int64) bool { return s.perms(user)&p == p }

func (s *server) userRoleIDs(user string) []int64 {
	s.az.mu.RLock()
	defer s.az.mu.RUnlock()
	return append([]int64{}, s.az.userRoles[user]...)
}

// canSee says whether user may read (text) or join (voice) a channel.
func (s *server) canSee(user string, channelID int64) bool {
	s.az.mu.RLock()
	dm := s.az.dms[channelID]
	s.az.mu.RUnlock()
	if dm != nil {
		return inDM(dm, user) // before anything else: admins don't get to look
	}
	if s.can(user, PermAdmin) {
		return true
	}
	s.az.mu.RLock()
	defer s.az.mu.RUnlock()
	if p := s.az.parent[channelID]; p != 0 {
		channelID = p // a thread: whoever sees its channel
	}
	if !s.az.private[channelID] {
		return true
	}
	for _, need := range s.az.chanRoles[channelID] {
		for _, have := range s.az.userRoles[user] {
			if need == have {
				return true
			}
		}
	}
	return false
}

// ---------- accounts and sessions ----------

const sessionCookie = "hearth_session"
const sessionTTL = 30 * 24 * time.Hour

var validName = regexp.MustCompile(`^[\p{L}\p{N}_.\-]+( [\p{L}\p{N}_.\-]+)*$`)

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := len([]rune(name)); n < 2 || n > 32 || !validName.MatchString(name) {
		return "", errors.New("names are 2–32 letters, numbers, spaces, dots, dashes or underscores")
	}
	return name, nil
}

func hashPassword(password string, salt []byte) []byte {
	key, err := pbkdf2.Key(sha256.New, password, salt, 300_000, 32)
	if err != nil {
		panic(err) // only fails for invalid parameters
	}
	return key
}

// userFrom returns the signed-in user (an account id) for a request, or "".
func (s *server) userFrom(r *http.Request) string {
	user, _, _ := s.requestSession(r)
	return user
}

func (s *server) requestSession(r *http.Request) (string, string, time.Time) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return "", "", time.Time{}
	}
	var user string
	var expiry int64
	err = s.db.QueryRow(`SELECT u.uid, s.expires_at FROM sessions s JOIN users u ON u.uid = s.user
WHERE s.token = ? AND s.expires_at > ?`, c.Value, time.Now().UnixMilli()).Scan(&user, &expiry)
	if err != nil {
		return "", "", time.Time{}
	}
	return user, c.Value, time.UnixMilli(expiry)
}

// authed wraps a handler that needs a signed-in user.
func (s *server) authed(h func(w http.ResponseWriter, r *http.Request, user string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := s.userFrom(r)
		if user == "" {
			httpErr(w, 401, "sign in first")
			return
		}
		h(w, r, user)
	}
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, user string) error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	tok := hex.EncodeToString(b)
	exp := time.Now().Add(sessionTTL)
	if _, err := s.db.Exec(`INSERT INTO sessions(token, user, expires_at) VALUES (?,?,?)`, tok, user, exp.UnixMilli()); err != nil {
		return err
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, time.Now().UnixMilli())
	s.rememberAddr(user, clientIP(r))
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, Secure: s.cfg.secure(), SameSite: http.SameSiteLaxMode})
	return nil
}

// Accounts have a username, used only to sign in and fixed for good, and a
// display name, which is what everyone sees. That can be changed at any time
// and needn't be unique: see account_ids.go.
type credentials struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	Code        string `json:"code"`        // register: invite (or setup) code
	DisplayName string `json:"displayName"` // register: optional, defaults to the username
}

var validUsername = regexp.MustCompile(`^[A-Za-z0-9_.\-]{2,32}$`)

func checkUsername(u string) (string, error) {
	u = strings.TrimSpace(u)
	if !validUsername.MatchString(u) {
		return "", errors.New("usernames are 2–32 letters, numbers, dots, dashes or underscores, with no spaces")
	}
	return u, nil
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(v); err != nil {
		httpErr(w, 400, "bad json")
		return false
	}
	return true
}

func (s *server) register(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.mayTry(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return
	}
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	username, err := checkUsername(c.Username)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(c.DisplayName) == "" {
		c.DisplayName = username
	}
	name, err := checkName(c.DisplayName)
	if err != nil {
		httpErr(w, 400, "display name: "+err.Error())
		return
	}
	if len(c.Password) < 8 || len(c.Password) > 200 {
		httpErr(w, 400, "passwords need at least 8 characters")
		return
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	invitedBy, err := s.spendInvite(tx, normalizeCode(c.Code))
	if err != nil {
		_ = tx.Rollback()
		s.failedTry(ip)
		httpErr(w, 403, err.Error())
		return
	}
	var taken int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM users WHERE username = ? COLLATE NOCASE`, username).Scan(&taken)
	if taken > 0 {
		httpErr(w, 409, "that username is taken")
		return
	}
	res, err := tx.Exec(`INSERT INTO users(name, username, pass_hash, salt, created_at, invited_by) VALUES (?,?,?,?,?,?)`,
		name, username, hashPassword(c.Password, salt), salt, time.Now().UnixMilli(), invitedBy)
	if err != nil {
		httpErr(w, 409, "that username is taken")
		return
	}
	uid, err := res.LastInsertId()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	user := strconv.FormatInt(uid, 10)
	// The first account on a server becomes its administrator.
	var admins int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM user_roles ur JOIN roles r ON r.id = ur.role_id
JOIN users u ON u.uid = ur.user WHERE r.perms & ? != 0`, PermAdmin).Scan(&admins)
	if admins == 0 {
		var adminRole int64
		if tx.QueryRow(`SELECT id FROM roles WHERE perms & ? != 0 AND id != ? ORDER BY position DESC LIMIT 1`,
			PermAdmin, everyoneRoleID).Scan(&adminRole) == nil {
			_, _ = tx.Exec(`INSERT OR IGNORE INTO user_roles(user, role_id) VALUES (?,?)`, user, adminRole)
		}
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.setupMu.Lock()
	s.setupCode = "" // the setup code only ever makes the first account
	s.setupMu.Unlock()
	s.authChanged()
	if err := s.startSession(w, r, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	code, err := s.newRecoveryCode(user)
	if err != nil {
		log.Printf("recovery code: %v", err) // they can make one later
	}
	writeJSON(w, 201, signedUp{s.meFor(user), code})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !s.mayTry(ip) {
		httpErr(w, 429, "too many wrong attempts; wait a few minutes and try again")
		return
	}
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	username := strings.TrimSpace(c.Username)
	known := s.knownAddr(username, ip)
	if !known && s.recentFails(accountKey(username), accountFailWindow) >= maxAccountFails {
		httpErr(w, 429, "too many wrong attempts on this account; try again in an hour, from a place you've signed in before, or with a recovery code")
		return
	}
	fail := func() {
		s.failedTry(ip)
		if !known && validUsername.MatchString(username) {
			s.addFail(accountKey(username))
		}
		httpErr(w, 401, "wrong username or password")
	}
	var user string
	var hash, salt []byte
	err := s.db.QueryRow(`SELECT uid, pass_hash, salt FROM users WHERE username = ? COLLATE NOCASE`, username).
		Scan(&user, &hash, &salt)
	if err != nil {
		hashPassword(c.Password, []byte("timing-equalizer")) // same work either way
		fail()
		return
	}
	if subtle.ConstantTimeCompare(hashPassword(c.Password, salt), hash) != 1 {
		fail()
		return
	}
	if err := s.startSession(w, r, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, s.meFor(user))
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		var user string
		err := s.db.QueryRow(`DELETE FROM sessions WHERE token = ? RETURNING user`, c.Value).Scan(&user)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			httpErr(w, 500, "could not sign out")
			return
		}
		s.hub.mu.Lock()
		for client := range s.hub.clients {
			if client.token == c.Value && client.close != nil {
				client.close()
			}
		}
		s.hub.mu.Unlock()
		if user != "" {
			s.checkCallSessions(user)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.cfg.secure(),
		SameSite: http.SameSiteLaxMode})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

type me struct {
	ID       string      `json:"id"`       // permanent account number
	Name     string      `json:"name"`     // display name
	Username string      `json:"username"` // sign-in name
	Perms    int64       `json:"perms"`
	Roles    []int64     `json:"roles"`
	Avatar   string      `json:"avatar"`
	Notify   notifyPrefs `json:"notify"`   // for the whole server
	Recovery bool        `json:"recovery"` // has a recovery code
	Version  string      `json:"version"`  // the server's; the page reloads when it changes
	// Administrators: a newer server version, if there is one.
	ServerUpdate *serverUpdate `json:"serverUpdate,omitempty"`
}

func (s *server) meFor(user string) me {
	m := me{ID: user, Version: version, Perms: s.perms(user), Roles: s.userRoleIDs(user)}
	_ = s.db.QueryRow(`SELECT name, username, avatar FROM users WHERE uid = ?`, user).Scan(&m.Name, &m.Username, &m.Avatar)
	m.Notify = s.notifyPrefsOf(user, 0)
	m.ServerUpdate = s.updateFor(user)
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM recovery_codes WHERE uid = ?)`, m.ID).Scan(&m.Recovery)
	return m
}

func (s *server) getMe(w http.ResponseWriter, r *http.Request, user string) {
	writeJSON(w, 200, s.meFor(user))
}

// renameMe changes what the signed-in user is called. Everything of theirs is
// stored by account id, so nothing else has to change.
func (s *server) renameMe(w http.ResponseWriter, r *http.Request, user string) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := checkName(req.Name)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if name != s.nameOf(user) {
		if _, err := s.db.Exec(`UPDATE users SET name = ? WHERE uid = ?`, name, user); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		s.hub.broadcast(event{Type: "user_renamed", User: user, To: name})
	}
	writeJSON(w, 200, s.meFor(user))
}

// ---------- roles ----------

func (s *server) listRoles(w http.ResponseWriter, r *http.Request, user string) {
	s.az.mu.RLock()
	out := make([]Role, 0, len(s.az.roles))
	for _, r := range s.az.roles {
		out = append(out, r)
	}
	s.az.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position > out[j].Position
		}
		return out[i].ID < out[j].ID
	})
	writeJSON(w, 200, out)
}

var errForbidden = errors.New("you don't have permission to do that")

// mayManageRole says whether actor may edit, assign or delete a role with
// these permissions: administrators may touch any role; anyone else needs
// Manage Roles and may only handle roles that grant nothing they lack.
func (s *server) mayManageRole(actor string, rolePerms int64) error {
	p := s.perms(actor)
	if p&PermAdmin != 0 {
		return nil
	}
	if p&PermManageRoles == 0 {
		return errForbidden
	}
	if rolePerms&PermAdmin != 0 {
		return errors.New("only administrators can manage administrator roles")
	}
	if rolePerms&^p != 0 {
		return errors.New("you can't manage a role with permissions you don't have yourself")
	}
	return nil
}

var validColor = regexp.MustCompile(`^(#[0-9a-fA-F]{6})?$`)

type roleInput struct {
	Name  *string `json:"name"`
	Color *string `json:"color"`
	Perms *int64  `json:"perms"`
}

func (in roleInput) check() error {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len([]rune(n)) > 32 || strings.HasPrefix(n, "@") {
			return errors.New("role names are 1–32 characters and can't start with @")
		}
		*in.Name = n
	}
	if in.Color != nil && !validColor.MatchString(*in.Color) {
		return errors.New("colors look like #rrggbb")
	}
	if in.Perms != nil && (*in.Perms < 0 || *in.Perms&^permAll != 0) {
		return errors.New("unknown permission")
	}
	return nil
}

func (s *server) createRole(w http.ResponseWriter, r *http.Request, user string) {
	var in roleInput
	if !readJSON(w, r, &in) {
		return
	}
	if in.Name == nil {
		httpErr(w, 400, "name required")
		return
	}
	if in.Color == nil {
		in.Color = new(string)
	}
	if in.Perms == nil {
		in.Perms = new(int64)
	}
	if err := in.check(); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	if err := s.mayManageRole(user, *in.Perms); err != nil {
		httpErr(w, 403, err.Error())
		return
	}
	// New roles go just under the administrator roles.
	var pos int
	_ = s.db.QueryRow(`SELECT COALESCE(MAX(position), 0) + 1 FROM roles WHERE position < 1000`).Scan(&pos)
	res, err := s.db.Exec(`INSERT INTO roles(name, color, perms, position) VALUES (?,?,?,?)`,
		*in.Name, *in.Color, *in.Perms, pos)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	s.authChanged()
	writeJSON(w, 201, Role{ID: id, Name: *in.Name, Color: *in.Color, Perms: *in.Perms, Position: pos})
}

func (s *server) roleFromPath(w http.ResponseWriter, r *http.Request) (Role, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.az.mu.RLock()
	role, ok := s.az.roles[id]
	s.az.mu.RUnlock()
	if !ok {
		httpErr(w, 404, "no such role")
	}
	return role, ok
}

// withAdminGuard runs change in a transaction and refuses it if it would
// leave registered users without a single administrator.
func (s *server) withAdminGuard(change func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := change(tx); err != nil {
		return err
	}
	var users, admins int
	_ = tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users)
	_ = tx.QueryRow(`SELECT COUNT(DISTINCT u.uid) FROM users u
LEFT JOIN user_roles ur ON ur.user = u.uid
JOIN roles r ON r.id = ur.role_id OR r.id = ?
WHERE r.perms & ? != 0`, everyoneRoleID, PermAdmin).Scan(&admins)
	if users > 0 && admins == 0 {
		return errors.New("that would leave nobody as an administrator")
	}
	return tx.Commit()
}

func (s *server) updateRole(w http.ResponseWriter, r *http.Request, user string) {
	role, ok := s.roleFromPath(w, r)
	if !ok {
		return
	}
	var in roleInput
	if !readJSON(w, r, &in) {
		return
	}
	if role.ID == everyoneRoleID && in.Name != nil {
		httpErr(w, 400, "@everyone can't be renamed")
		return
	}
	if err := in.check(); err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	newPerms := role.Perms
	if in.Perms != nil {
		newPerms = *in.Perms
	}
	if err := s.mayManageRole(user, role.Perms|newPerms); err != nil {
		httpErr(w, 403, err.Error())
		return
	}
	if in.Name != nil {
		role.Name = *in.Name
	}
	if in.Color != nil {
		role.Color = *in.Color
	}
	role.Perms = newPerms
	err := s.withAdminGuard(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE roles SET name = ?, color = ?, perms = ? WHERE id = ?`, role.Name, role.Color, role.Perms, role.ID)
		return err
	})
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.authChanged()
	writeJSON(w, 200, role)
}

func (s *server) deleteRole(w http.ResponseWriter, r *http.Request, user string) {
	role, ok := s.roleFromPath(w, r)
	if !ok {
		return
	}
	if role.ID == everyoneRoleID {
		httpErr(w, 400, "@everyone can't be deleted")
		return
	}
	if err := s.mayManageRole(user, role.Perms); err != nil {
		httpErr(w, 403, err.Error())
		return
	}
	err := s.withAdminGuard(func(tx *sql.Tx) error {
		for _, q := range []string{`DELETE FROM roles WHERE id = ?`, `DELETE FROM user_roles WHERE role_id = ?`,
			`DELETE FROM channel_roles WHERE role_id = ?`} {
			if _, err := tx.Exec(q, role.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.authChanged()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---------- members ----------

type member struct {
	ID          string  `json:"id"`
	ServerMuted bool    `json:"serverMuted,omitempty"`
	Name        string  `json:"name"`
	Roles       []int64 `json:"roles"`
	InvitedBy   string  `json:"invitedBy,omitempty"`  // an account id
	Gone        bool    `json:"gone,omitempty"`       // a removed account that still has messages here
	Avatar      string  `json:"avatar,omitempty"`     // "/uploads/..." profile picture
	JoinSound   int64   `json:"joinSound,omitempty"`  // soundboard sound played when they join voice
	LeaveSound  int64   `json:"leaveSound,omitempty"` // ... and when they leave
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request, user string) {
	rows, err := s.db.Query(`SELECT uid, name, invited_by, avatar, server_muted, join_sound, leave_sound FROM users ORDER BY name COLLATE NOCASE, uid`)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []member{}
	for rows.Next() {
		var m member
		if rows.Scan(&m.ID, &m.Name, &m.InvitedBy, &m.Avatar, &m.ServerMuted, &m.JoinSound, &m.LeaveSound) == nil {
			m.Roles = s.userRoleIDs(m.ID)
			out = append(out, m)
		}
	}
	rows.Close()
	former, err := s.db.Query(`SELECT uid, name FROM former_members ORDER BY uid`)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer former.Close()
	for former.Next() {
		m := member{Gone: true, Roles: []int64{}}
		if former.Scan(&m.ID, &m.Name) == nil {
			out = append(out, m)
		}
	}
	writeJSON(w, 200, out)
}

func (s *server) setUserRole(w http.ResponseWriter, r *http.Request, user string) {
	role, ok := s.roleFromPath(w, r)
	if !ok {
		return
	}
	if role.ID == everyoneRoleID {
		httpErr(w, 400, "everyone already has @everyone")
		return
	}
	if err := s.mayManageRole(user, role.Perms); err != nil {
		httpErr(w, 403, err.Error())
		return
	}
	target, ok := s.findUser(r.PathValue("user"))
	if !ok {
		httpErr(w, 404, "no such user")
		return
	}
	add := r.Method == http.MethodPut
	err := s.withAdminGuard(func(tx *sql.Tx) error {
		var err error
		if add {
			_, err = tx.Exec(`INSERT OR IGNORE INTO user_roles(user, role_id) VALUES (?,?)`, target, role.ID)
		} else {
			_, err = tx.Exec(`DELETE FROM user_roles WHERE user = ? AND role_id = ?`, target, role.ID)
		}
		return err
	})
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	s.authChanged()
	writeJSON(w, 200, member{ID: target, Name: s.nameOf(target), Roles: s.userRoleIDs(target)})
}

// ---------- channel access ----------

func (s *server) setChannelAccess(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ch, err := s.getChannel(id)
	if err != nil || ch.DM != nil {
		httpErr(w, 404, "no such channel")
		return
	}
	var in struct {
		Private bool    `json:"private"`
		Roles   []int64 `json:"roles"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer tx.Rollback()
	_, _ = tx.Exec(`UPDATE channels SET private = ? WHERE id = ?`, in.Private, ch.ID)
	_, _ = tx.Exec(`DELETE FROM channel_roles WHERE channel_id = ?`, ch.ID)
	if in.Private {
		for _, rid := range in.Roles {
			if rid != everyoneRoleID {
				_, _ = tx.Exec(`INSERT OR IGNORE INTO channel_roles(channel_id, role_id)
SELECT ?, id FROM roles WHERE id = ?`, ch.ID, rid)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.authChanged()
	ch, _ = s.getChannel(ch.ID)
	writeJSON(w, 200, ch)
}

// authChanged reloads permissions and pushes the consequences: clients
// refetch what they may see, and people in voice channels they can no longer
// see are removed (their LiveKit publish rights follow their roles too).
func (s *server) authChanged() {
	if err := s.reloadAuthz(); err != nil {
		return
	}
	s.hub.mu.Lock()
	voice := s.hub.inVoice()
	var out []inCall
	for _, v := range voice {
		if !s.canSee(v.user, v.channel) || !s.can(v.user, PermConnect) {
			s.hub.dropFromCall(v.user, v.channel)
			out = append(out, v)
		}
	}
	for c := range s.hub.clients {
		c.sharing = c.sharing && s.can(c.user, PermStream)
	}
	s.hub.mu.Unlock()
	for _, v := range out {
		go s.lkRemove(v.channel, v.user)
	}
	for _, v := range voice {
		if !slices.Contains(out, v) {
			go s.lkUpdatePerms(v.channel, v.user)
		}
	}
	s.hub.broadcast(event{Type: "perms_changed"})
	s.broadcastState()
}
