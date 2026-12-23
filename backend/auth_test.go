package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// client for one signed-in user against an in-memory server.
type tc struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
}

func authServer(t *testing.T) (*server, http.Handler) {
	s := testServer(t)
	if err := s.reloadAuthz(); err != nil {
		t.Fatal(err)
	}
	s.ensureSetupCode()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/invite", s.checkInvite)
	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("GET /api/invites", s.authed(s.listInvites))
	mux.HandleFunc("POST /api/invites", s.authed(s.createInvite))
	mux.HandleFunc("DELETE /api/invites/{code}", s.authed(s.revokeInvite))
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/reset", s.resetPassword)
	mux.HandleFunc("PUT /api/me/password", s.authed(s.changePassword))
	mux.HandleFunc("POST /api/me/recovery-code", s.authed(s.makeRecoveryCode))
	mux.HandleFunc("POST /api/users/{user}/password-reset", s.authed(s.createPasswordReset))
	mux.HandleFunc("DELETE /api/users/{user}", s.authed(s.kickMember))
	mux.HandleFunc("PUT /api/users/{user}/server-mute", s.authed(s.setServerMute))
	mux.HandleFunc("POST /api/users/{user}/move", s.authed(s.moveMember))
	mux.HandleFunc("POST /api/upload", s.authed(s.upload))
	mux.HandleFunc("GET /uploads/{name}", s.authed(s.serveUpload))
	mux.HandleFunc("GET /uploads/", http.NotFound)
	mux.HandleFunc("GET /api/categories", s.authed(s.listCategories))
	mux.HandleFunc("POST /api/categories", s.authed(s.createCategory))
	mux.HandleFunc("PATCH /api/categories/{id}", s.authed(s.renameCategory))
	mux.HandleFunc("DELETE /api/categories/{id}", s.authed(s.deleteCategory))
	mux.HandleFunc("PUT /api/layout", s.authed(s.setLayout))
	mux.HandleFunc("PUT /api/server/afk", s.authed(s.setAFK))
	mux.HandleFunc("GET /api/sounds", s.authed(s.listSounds))
	mux.HandleFunc("POST /api/sounds", s.authed(s.uploadSound))
	mux.HandleFunc("DELETE /api/sounds/{id}", s.authed(s.deleteSound))
	mux.HandleFunc("POST /api/sounds/{id}/play", s.authed(s.playSound))
	mux.HandleFunc("PUT /api/me/sounds", s.authed(s.setMySounds))
	mux.HandleFunc("POST /api/messages/{id}/thread", s.authed(s.startThread))
	mux.HandleFunc("GET /api/messages/{id}", s.authed(s.getOneMessage))
	mux.HandleFunc("PATCH /api/channels/{id}/thread", s.authed(s.renameThread))
	mux.HandleFunc("GET /api/admin/health", s.authed(s.health))
	mux.HandleFunc("POST /api/admin/backups", s.authed(s.backupNow))
	mux.HandleFunc("POST /api/admin/update", s.authed(s.installUpdate))
	mux.HandleFunc("GET /api/admin/backups/{name}", s.authed(s.downloadBackup))
	mux.HandleFunc("GET /api/me", s.authed(s.getMe))
	mux.HandleFunc("PUT /api/me/name", s.authed(s.renameMe))
	mux.HandleFunc("PUT /api/me/notify", s.authed(s.setNotify))
	mux.HandleFunc("POST /api/me/avatar", s.authed(s.setAvatar))
	mux.HandleFunc("DELETE /api/me/avatar", s.authed(s.clearAvatar))
	mux.HandleFunc("GET /api/users", s.authed(s.listUsers))
	mux.HandleFunc("GET /api/channels", s.authed(s.listChannels))
	mux.HandleFunc("PUT /api/channels/{id}/access", s.authed(s.setChannelAccess))
	mux.HandleFunc("PUT /api/channels/{id}/read", s.authed(s.markRead))
	mux.HandleFunc("POST /api/dms", s.authed(s.openDM))
	mux.HandleFunc("POST /api/channels", s.authed(s.createChannel))
	mux.HandleFunc("DELETE /api/channels/{id}", s.authed(s.deleteChannel))
	mux.HandleFunc("GET /api/channels/{id}/messages", s.authed(s.listMessages))
	mux.HandleFunc("GET /api/search", s.authed(s.search))
	mux.HandleFunc("GET /api/config", s.clientConfig)
	mux.HandleFunc("PUT /api/server/name", s.authed(s.renameServer))
	mux.HandleFunc("POST /api/roles", s.authed(s.createRole))
	mux.HandleFunc("PATCH /api/roles/{id}", s.authed(s.updateRole))
	mux.HandleFunc("DELETE /api/roles/{id}", s.authed(s.deleteRole))
	mux.HandleFunc("PUT /api/users/{user}/roles/{id}", s.authed(s.setUserRole))
	mux.HandleFunc("DELETE /api/users/{user}/roles/{id}", s.authed(s.setUserRole))
	return s, mux
}

func (c *tc) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var b bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&b).Encode(body)
	}
	req := httptest.NewRequest(method, path, &b)
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck
		}
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// register signs name up: with the setup code for a server's first account,
// otherwise with a fresh single-use invite.
func register(t *testing.T, s *server, h http.Handler, name string) *tc {
	t.Helper()
	code := s.setupCode
	if s.userCount() > 0 {
		code = newCode()
		if _, err := s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES (?, 'test', 0)`, code); err != nil {
			t.Fatal(err)
		}
	}
	c := &tc{t: t, h: h}
	if code, out := c.do("POST", "/api/auth/register", credentials{Username: name, Password: "password123", Code: code}); code != 201 {
		t.Fatalf("register %s: %d %v", name, code, out)
	}
	return c
}

func TestFirstUserIsAdminAndGuards(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	mod := register(t, s, h, "Mod")
	if !s.can(idOf(s, "Owner"), PermAdmin) || s.can(idOf(s, "Mod"), PermAdmin) {
		t.Fatal("only the first account should be an administrator")
	}
	if _, err := s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES ('DUPENAME', 'test', 0)`); err != nil {
		t.Fatal(err)
	}
	if code, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/register", credentials{Username: "owner", Password: "password123", Code: "dupe-name"}); code != 409 {
		t.Errorf("names should be unique regardless of case, got %d", code)
	}
	if code, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/login", credentials{Username: "Owner", Password: "wrong-password"}); code != 401 {
		t.Errorf("wrong password accepted: %d", code)
	}

	// Mod can't create roles yet.
	if code, _ := mod.do("POST", "/api/roles", map[string]any{"name": "x"}); code != 403 {
		t.Errorf("Mod created a role without permission: %d", code)
	}
	// Owner makes a Moderator role (manage roles + messages) and gives it to Mod.
	_, role := owner.do("POST", "/api/roles", map[string]any{"name": "Moderator", "perms": PermManageRoles | PermManageMessages})
	modRole := int64(role["id"].(float64))
	if code, out := owner.do("PUT", fmt.Sprintf("/api/users/"+idOf(s, "Mod")+"/roles/%d", modRole), nil); code != 200 {
		t.Fatalf("assign: %d %v", code, out)
	}
	if !s.can(idOf(s, "Mod"), PermManageMessages) {
		t.Fatal("Mod should have Manage Messages now")
	}
	// Mod can't escalate: no admin roles, no permissions they lack.
	if code, _ := mod.do("POST", "/api/roles", map[string]any{"name": "Boss", "perms": PermAdmin}); code != 403 {
		t.Errorf("Mod created an admin role: %d", code)
	}
	if code, _ := mod.do("POST", "/api/roles", map[string]any{"name": "Chan", "perms": PermManageChannels}); code != 403 {
		t.Errorf("Mod granted a permission they lack: %d", code)
	}
	if code, _ := mod.do("PUT", "/api/users/"+idOf(s, "Mod")+"/roles/2", nil); code != 403 {
		t.Errorf("Mod gave themselves Admin: %d", code)
	}
	if code, _ := mod.do("POST", "/api/roles", map[string]any{"name": "Helper", "perms": PermManageMessages}); code != 201 {
		t.Errorf("Mod should be able to make a role within their own permissions: %d", code)
	}

	// Nobody can remove the last administrator.
	if code, out := owner.do("DELETE", "/api/users/"+idOf(s, "Owner")+"/roles/2", nil); code != 400 {
		t.Errorf("removed the last admin: %d %v", code, out)
	}
	if code, _ := owner.do("DELETE", "/api/roles/2", nil); code != 400 {
		t.Errorf("deleted the only admin role: %d", code)
	}
	if code, _ := owner.do("PATCH", "/api/roles/2", map[string]any{"perms": 0}); code != 400 {
		t.Errorf("stripped admin from the only admin role: %d", code)
	}
	if code, _ := owner.do("DELETE", "/api/roles/1", nil); code != 400 {
		t.Errorf("deleted @everyone: %d", code)
	}
}

func TestPrivateChannels(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	member := register(t, s, h, "Member")
	_, role := owner.do("POST", "/api/roles", map[string]any{"name": "Staff"})
	staff := int64(role["id"].(float64))

	// #screenshots (2) and Lounge (3) become Staff-only.
	for _, ch := range []int{2, 3} {
		if code, out := owner.do("PUT", fmt.Sprintf("/api/channels/%d/access", ch),
			map[string]any{"private": true, "roles": []int64{staff}}); code != 200 {
			t.Fatalf("access: %d %v", code, out)
		}
	}
	visible := func(c *tc) []string {
		req := httptest.NewRequest("GET", "/api/channels", nil)
		req.AddCookie(c.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var chans []Channel
		_ = json.Unmarshal(rec.Body.Bytes(), &chans)
		var names []string
		for _, c := range chans {
			names = append(names, c.Name)
		}
		return names
	}
	if got := fmt.Sprint(visible(member)); got != "[general Gaming]" {
		t.Errorf("member sees %s", got)
	}
	if got := fmt.Sprint(visible(owner)); got != "[general screenshots Lounge Gaming]" {
		t.Errorf("admin sees %s", got)
	}
	if code, _ := member.do("GET", "/api/channels/2/messages", nil); code != 400 {
		t.Errorf("member read a private channel's messages: %d", code)
	}
	if s.canSee(idOf(s, "Member"), 3) {
		t.Error("member can join a private voice channel")
	}
	owner.do("PUT", fmt.Sprintf("/api/users/"+idOf(s, "Member")+"/roles/%d", staff), nil)
	if !s.canSee(idOf(s, "Member"), 2) || !s.canSee(idOf(s, "Member"), 3) {
		t.Error("Staff member should see both channels now")
	}
	// Deleting the role keeps the channel private (admins only), not public.
	owner.do("DELETE", fmt.Sprintf("/api/roles/%d", staff), nil)
	if s.canSee(idOf(s, "Member"), 2) {
		t.Error("deleting the only allowed role made the channel public")
	}
}

func TestRenameAndDuplicateNames(t *testing.T) {
	s, h := authServer(t)
	alice := register(t, s, h, "alice")
	bob := register(t, s, h, "bob")
	a, b := idOf(s, "alice"), idOf(s, "bob")
	m, _ := s.insertMessage(Message{ChannelID: 1, AuthorID: a, Content: "hi"})
	_, _ = s.setReaction(m.ID, a, "🔥", true)
	_, _ = s.setPin(m.ID, a, true)

	// Bob takes Alice's name: allowed, and it gives him nothing of hers.
	if code, out := bob.do("PUT", "/api/me/name", map[string]string{"name": "alice"}); code != 200 || out["name"] != "alice" || out["id"] != b {
		t.Fatalf("taking a name in use: %d %v", code, out)
	}
	if s.can(b, PermAdmin) || !s.can(a, PermAdmin) {
		t.Fatal("roles followed the name")
	}
	if _, err := s.editMessage(m.ID, b, "hacked"); err != errNotAuthor {
		t.Fatalf("edited a namesake's message: %v", err)
	}
	if _, err := s.deleteMessage(m.ID, b, false); err != errNotAuthor {
		t.Fatalf("deleted a namesake's message: %v", err)
	}
	if got, _ := s.setReaction(m.ID, b, "🔥", true); len(got.Reactions) != 1 || len(got.Reactions[0].Users) != 2 {
		t.Fatalf("two people of one name are two reactions: %+v", got.Reactions)
	}
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES ('SAMENAME', ?, 0)`, a)
	third := &tc{t: t, h: h}
	if st, out := third.do("POST", "/api/auth/register", credentials{Username: "carol", DisplayName: "Alice", Password: "password123", Code: "SAMENAME"}); st != 201 || out["name"] != "Alice" {
		t.Fatalf("signing up with a name in use: %d %v", st, out)
	}
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at) VALUES ('SAMEUSER', ?, 0)`, a)
	if st, _ := third.do("POST", "/api/auth/register", credentials{Username: "ALICE", DisplayName: "Zed", Password: "password123", Code: "SAMEUSER"}); st != 409 {
		t.Fatalf("usernames must stay unique: %d", st)
	}

	// A new name shows on everything, and nothing changes hands.
	if code, out := alice.do("PUT", "/api/me/name", map[string]string{"name": "Alicia"}); code != 200 || out["name"] != "Alicia" {
		t.Fatalf("rename: %d %v", code, out)
	}
	got, _ := s.getMessage(m.ID)
	if got.Author != "Alicia" || got.AuthorID != a || got.PinnedBy != a || got.Reactions[0].Users[0] != a {
		t.Errorf("after the rename: %+v", got)
	}
	if _, out := alice.do("GET", "/api/me", nil); out["name"] != "Alicia" || !s.can(a, PermAdmin) {
		t.Errorf("session or roles after the rename: %v", out)
	}
	if code, _ := alice.do("PUT", "/api/me/name", map[string]string{"name": "<script>"}); code != 400 {
		t.Errorf("accepted a bad name: %d", code)
	}
}

// An id written another way must not get around the checks on who it is.
func TestIDsAreNormalised(t *testing.T) {
	s, h := authServer(t)
	register(t, s, h, "Owner")
	mod := register(t, s, h, "Mod")
	s.db.Exec(`UPDATE roles SET perms = perms | ? WHERE id = 1`, PermKickMembers)
	_ = s.reloadAuthz()
	owner := idOf(s, "Owner")
	for _, id := range []string{owner, "0" + owner, "%20" + owner, owner + ".0", "+" + owner} {
		if st, _ := mod.do("DELETE", "/api/users/"+id, nil); st != 403 && st != 404 {
			t.Errorf("kicking the admin as %q: %d", id, st)
		}
	}
	if idOf(s, "Owner") != owner {
		t.Fatal("the admin is gone")
	}
}

func TestInvites(t *testing.T) {
	s, h := authServer(t)
	anon := &tc{t: t, h: h}

	// No accounts yet: only the setup code works, and only once.
	if code, _ := anon.do("POST", "/api/auth/register", credentials{Username: "Owner", Password: "password123", Code: "AAAA-AAAA"}); code != 403 {
		t.Fatalf("first account without the setup code: %d", code)
	}
	setup := formatCode(s.setupCode)
	owner := register(t, s, h, "Owner")
	if !s.can(idOf(s, "Owner"), PermAdmin) {
		t.Fatal("first account should be admin")
	}
	if code, _ := anon.do("POST", "/api/auth/invite", map[string]string{"code": setup}); code != 400 {
		t.Errorf("setup code still works after the first account: %d", code)
	}

	// Owner makes a 2-use invite; it checks out (any case, with or without dash) and is spent per sign-up.
	_, inv := owner.do("POST", "/api/invites", map[string]int{"expiresInHours": 24, "maxUses": 2})
	code := inv["code"].(string)
	if c, _ := anon.do("POST", "/api/auth/invite", map[string]string{"code": strings.ToLower(strings.ReplaceAll(code, "-", ""))}); c != 200 {
		t.Fatalf("check invite: %d", c)
	}
	for i, name := range []string{"Ann", "Bo"} {
		c := &tc{t: t, h: h}
		if st, out := c.do("POST", "/api/auth/register", credentials{Username: name, Password: "password123", Code: code}); st != 201 {
			t.Fatalf("sign-up %d: %d %v", i, st, out)
		}
	}
	if st, _ := anon.do("POST", "/api/auth/register", credentials{Username: "Cy", Password: "password123", Code: code}); st != 403 {
		t.Errorf("used-up invite still worked: %d", st)
	}
	var by string
	s.db.QueryRow(`SELECT invited_by FROM users WHERE name = 'Ann'`).Scan(&by)
	if by != idOf(s, "Owner") {
		t.Errorf("invited_by = %q", by)
	}

	// Revoked codes stop working; members without the permission can't make codes.
	_, inv = owner.do("POST", "/api/invites", map[string]int{"maxUses": 0})
	owner.do("DELETE", "/api/invites/"+inv["code"].(string), nil)
	if c, _ := anon.do("POST", "/api/auth/invite", map[string]string{"code": inv["code"].(string)}); c != 400 {
		t.Errorf("revoked invite still valid: %d", c)
	}
	ann := &tc{t: t, h: h}
	ann.do("POST", "/api/auth/login", credentials{Username: "Ann", Password: "password123"})
	if c, _ := ann.do("POST", "/api/invites", map[string]int{"maxUses": 1}); c != 403 {
		t.Errorf("member without Create invites made one: %d", c)
	}

	// Expired codes don't work.
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at, expires_at) VALUES ('OLDCODE1', 'Owner', 0, 1)`)
	if c, _ := anon.do("POST", "/api/auth/invite", map[string]string{"code": "OLDC-ODE1"}); c != 400 {
		t.Errorf("expired invite valid: %d", c)
	}

	// Guessing is cut off after 10 wrong tries (this test has made a few already).
	limited := false
	for i := 0; i < 12; i++ {
		if c, _ := anon.do("POST", "/api/auth/invite", map[string]string{"code": "WRONG" + string(rune('A'+i))}); c == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("never rate limited wrong invite codes")
	}
}

func TestUsernameSeparateFromDisplayName(t *testing.T) {
	s, h := authServer(t)
	register(t, s, h, "owner")
	code := newCode()
	s.db.Exec(`INSERT INTO invites(code, created_by, created_at, max_uses) VALUES (?, 'owner', 0, 0)`, code)
	c := &tc{t: t, h: h}
	if st, out := c.do("POST", "/api/auth/register", credentials{Username: "jdoe", Password: "password123", Code: code, DisplayName: "Jane Doe"}); st != 201 || out["name"] != "Jane Doe" || out["username"] != "jdoe" {
		t.Fatalf("register: %d %v", st, out)
	}
	if st, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/register", credentials{Username: "has space", Password: "password123", Code: code}); st != 400 {
		t.Errorf("username with a space accepted: %d", st)
	}
	if st, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/register", credentials{Username: "JDOE", Password: "password123", Code: code}); st != 409 {
		t.Errorf("duplicate username accepted: %d", st)
	}
	// Renaming changes the display name only; sign-in still uses the username.
	c.do("PUT", "/api/me/name", map[string]string{"name": "Janey"})
	again := &tc{t: t, h: h}
	if st, out := again.do("POST", "/api/auth/login", credentials{Username: "jdoe", Password: "password123"}); st != 200 || out["name"] != "Janey" {
		t.Errorf("login after rename: %d %v", st, out)
	}
	if st, _ := (&tc{t: t, h: h}).do("POST", "/api/auth/login", credentials{Username: "Janey", Password: "password123"}); st != 401 {
		t.Errorf("signed in with the display name: %d", st)
	}
}

// idOf is the account id of whoever is called name (tests use each name once).
func idOf(s *server, name string) string {
	var id string
	_ = s.db.QueryRow(`SELECT uid FROM users WHERE name = ?`, name).Scan(&id)
	return id
}
