// Command server is the backend for the chat prototype: REST API, WebSocket
// hub for live chat and voice presence, image uploads, and LiveKit tokens.
package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livekit/protocol/auth"
	_ "modernc.org/sqlite"
)

type server struct {
	cfg config
	db  *sql.DB
	hub *hub
	az  authz

	setupMu         sync.Mutex
	setupCode       string // one-time code for the first account; "" once there is one
	certFP          string // fingerprint of the self-signed certificate, for invite links ("" otherwise)
	update          updateState
	lastBackupError atomic.Value // last backup failure, or an empty string
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--license" {
		license, err := fs.ReadFile(embeddedWeb(), "LICENSE-Hearth.txt")
		if err != nil {
			// Development builds only embed a placeholder page.
			license, err = os.ReadFile("../LICENSE")
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(string(license))
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println(version)
		return
	}
	noConsoleFreeze()
	waitForOldProgram()
	cfg := loadConfig()
	if len(os.Args) == 3 && (os.Args[1] == "--restore" || os.Args[1] == "-restore") {
		if err := restoreBackup(cfg.DataDir, os.Args[2]); err != nil {
			log.Fatalf("restore: %v", err)
		}
		return
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "uploads"), 0o755); err != nil {
		log.Fatal(err)
	}
	db, err := openDB(filepath.Join(cfg.DataDir, "chat.db"))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{cfg: cfg, db: db, hub: newHub()}
	if len(os.Args) == 3 && (os.Args[1] == "--reset-password" || os.Args[1] == "-reset-password") {
		if err := s.consoleReset(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := s.reloadAuthz(); err != nil {
		log.Fatal(err)
	}
	s.ensureSetupCode()
	go s.runRetention()
	go s.runBackups()
	go s.runCallReconcile()
	go s.runUpdateCheck()
	if cfg.LiveKit.Mode == "bundled" {
		if err := s.startLiveKit(); err != nil {
			log.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/invite", s.checkInvite)
	mux.HandleFunc("POST /api/auth/register", s.register)
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/reset", s.resetPassword)
	mux.HandleFunc("PUT /api/me/password", s.authed(s.changePassword))
	mux.HandleFunc("POST /api/me/recovery-code", s.authed(s.makeRecoveryCode))
	mux.HandleFunc("POST /api/users/{user}/password-reset", s.authed(s.createPasswordReset))
	mux.HandleFunc("DELETE /api/users/{user}", s.authed(s.kickMember))
	mux.HandleFunc("GET /api/admin/health", s.authed(s.health))
	mux.HandleFunc("POST /api/admin/backups", s.authed(s.backupNow))
	mux.HandleFunc("POST /api/admin/update", s.authed(s.installUpdate))
	mux.HandleFunc("GET /api/admin/backups/{name}", s.authed(s.downloadBackup))
	mux.HandleFunc("PUT /api/users/{user}/server-mute", s.authed(s.setServerMute))
	mux.HandleFunc("POST /api/users/{user}/move", s.authed(s.moveMember))
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.authed(s.getMe))
	mux.HandleFunc("PUT /api/me/name", s.authed(s.renameMe))
	mux.HandleFunc("PUT /api/me/notify", s.authed(s.setNotify))
	mux.HandleFunc("POST /api/me/avatar", s.authed(s.setAvatar))
	mux.HandleFunc("DELETE /api/me/avatar", s.authed(s.clearAvatar))
	mux.HandleFunc("GET /api/me/volumes", s.authed(s.getVolumes))
	mux.HandleFunc("PUT /api/me/volumes/{target}", s.authed(s.putVolume))
	mux.HandleFunc("GET /api/config", s.clientConfig)
	mux.HandleFunc("PUT /api/server/name", s.authed(s.renameServer))

	mux.HandleFunc("GET /api/channels", s.authed(s.listChannels))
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
	mux.HandleFunc("POST /api/dms", s.authed(s.openDM))
	mux.HandleFunc("POST /api/channels", s.authed(s.createChannel))
	mux.HandleFunc("DELETE /api/channels/{id}", s.authed(s.deleteChannel))
	mux.HandleFunc("PUT /api/channels/{id}/access", s.authed(s.setChannelAccess))
	mux.HandleFunc("PUT /api/channels/{id}/read", s.authed(s.markRead))
	mux.HandleFunc("GET /api/channels/{id}/messages", s.authed(s.listMessages))
	mux.HandleFunc("GET /api/channels/{id}/pins", s.authed(s.listPins))
	mux.HandleFunc("GET /api/search", s.authed(s.search))
	mux.HandleFunc("POST /api/upload", s.authed(s.upload))
	mux.HandleFunc("POST /api/voice/token", s.authed(s.voiceToken))

	mux.HandleFunc("GET /api/roles", s.authed(s.listRoles))
	mux.HandleFunc("POST /api/roles", s.authed(s.createRole))
	mux.HandleFunc("PATCH /api/roles/{id}", s.authed(s.updateRole))
	mux.HandleFunc("DELETE /api/roles/{id}", s.authed(s.deleteRole))
	mux.HandleFunc("GET /api/invites", s.authed(s.listInvites))
	mux.HandleFunc("POST /api/invites", s.authed(s.createInvite))
	mux.HandleFunc("DELETE /api/invites/{code}", s.authed(s.revokeInvite))
	mux.HandleFunc("GET /api/users", s.authed(s.listUsers))
	mux.HandleFunc("PUT /api/users/{user}/roles/{id}", s.authed(s.setUserRole))
	mux.HandleFunc("DELETE /api/users/{user}/roles/{id}", s.authed(s.setUserRole))
	mux.HandleFunc("GET /ws", s.serveWS)
	mux.HandleFunc("GET /uploads/{name}", s.authed(s.serveUpload))
	mux.HandleFunc("GET /uploads/", http.NotFound) // not the app's page, and never a list
	if cfg.LiveKit.Mode == "bundled" {
		mux.Handle("GET /livekit/", s.liveKitProxy()) // WebSocket signalling and its status check
	} else {
		mux.HandleFunc("POST /api/livekit/webhook", s.liveKitWebhook)
	}
	web := embeddedWeb()
	if cfg.WebDir != "" {
		web = os.DirFS(cfg.WebDir)
	}
	mux.Handle("GET /", spaHandler(web))

	srv := &http.Server{Addr: cfg.Addr, Handler: securityHeaders(logRequests(mux)), ReadHeaderTimeout: 15 * time.Second,
		ErrorLog: log.New(quietTLSErrors{}, "", log.LstdFlags)}
	fingerprint := ""
	if cfg.secure() {
		tc, fp, err := serverTLS(cfg)
		if err != nil {
			log.Fatal(err)
		}
		srv.TLSConfig, fingerprint = tc, fp
		s.certFP = fp
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		log.Fatal(err)
	}
	if cfg.LiveKit.Mode == "bundled" {
		ln = newVoicePortListener(ln, voiceTCPAddr(cfg.LiveKit.RTCTCPPort))
	}
	s.printBanner(fingerprint)
	if cfg.secure() {
		log.Fatal(srv.ServeTLS(ln, "", ""))
	}
	log.Fatal(srv.Serve(ln))
}

// quietTLSErrors drops "TLS handshake error" lines: every browser that hasn't
// accepted a self-signed certificate yet logs a few, which says nothing useful.
type quietTLSErrors struct{}

func (quietTLSErrors) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "TLS handshake error") {
		return len(b), nil
	}
	return os.Stderr.Write(b)
}

// securityHeaders adds headers that stop the app being framed by other sites
// and stop browsers guessing content types.
func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

// printBanner says where the server is and what to open on the router.
func (s *server) printBanner(fingerprint string) {
	cfg := s.cfg
	scheme := "http"
	if cfg.secure() {
		scheme = "https"
	}
	_, port, _ := net.SplitHostPort(cfg.Addr)
	host := cfg.PublicAddress
	if host == "" {
		host = "<your public IP>"
	}
	var b strings.Builder
	b.WriteString("\n==================== Hearth server ====================\n")
	fmt.Fprintf(&b, "  On this computer:  %s://localhost:%s\n", scheme, port)
	for _, ip := range localIPs() {
		fmt.Fprintf(&b, "  On your network:   %s://%s:%s\n", scheme, ip, port)
	}
	fmt.Fprintf(&b, "  From the internet: %s://%s:%s\n", scheme, host, port)
	if fingerprint != "" {
		fmt.Fprintf(&b, "  Certificate:       %s\n", fingerprint)
		b.WriteString("                     (the desktop app shows this the first time it connects; it should match)\n")
	}
	if cfg.LiveKit.Mode == "bundled" {
		fmt.Fprintf(&b, "  Ports to open:     TCP %s, TCP %d, UDP %d\n", port, cfg.LiveKit.RTCTCPPort, cfg.LiveKit.RTCUDPPort)
	} else {
		fmt.Fprintf(&b, "  LiveKit:           %s\n", cfg.LiveKitURL)
	}
	fmt.Fprintf(&b, "  Data folder:       %s\n", cfg.DataDir)
	if cfg.BackupEveryHours > 0 {
		fmt.Fprintf(&b, "  Backups:           every %d h, newest %d kept, in %s\n", cfg.BackupEveryHours, cfg.BackupKeep, filepath.Join(cfg.DataDir, "backups"))
	} else {
		b.WriteString("  Backups:           off (backupEveryHours in hearth.json)\n")
	}
	b.WriteString("=======================================================")
	log.Print(b.String())
}

// localIPs lists this computer's private IPv4 addresses, for the banner.
func localIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/ws") && strings.HasPrefix(r.URL.Path, "/api") {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		h.ServeHTTP(w, r)
	})
}

// spaHandler serves the built Svelte app, falling back to index.html.
func spaHandler(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if st, err := fs.Stat(web, p); p == "" || err != nil || st.IsDir() {
			if _, err := fs.Stat(web, "index.html"); err != nil {
				http.Error(w, "frontend not built: run `npm run build` in web/ or use the Vite dev server", http.StatusNotFound)
				return
			}
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, web, "index.html")
			return
		}
		if strings.HasPrefix(p, "assets/") {
			// Vite puts a content hash in these names, so they never change.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

// ---------- database ----------

type Channel struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"` // "text" or "voice"
	Private bool    `json:"private,omitempty"`
	Roles   []int64 `json:"roles,omitempty"` // roles that may see a private channel
	// Sidebar order: position within its category (0 = no category).
	CategoryID int64 `json:"categoryId"`
	Position   int   `json:"position"`
	// Threads: the channel and message they hang off (0 for ordinary channels).
	ParentID    int64 `json:"parentId,omitempty"`
	RootMessage int64 `json:"rootMessage,omitempty"`
	// Text channels, for unread markers: newest message by someone else, and
	// the newest one this person has seen.
	LastMessage int64 `json:"lastMessage,omitempty"`
	LastRead    int64 `json:"lastRead,omitempty"`
	Mentions    int   `json:"mentions,omitempty"` // unread messages that @mention this person
	Muted       bool  `json:"muted,omitempty"`    // this person muted the channel
	// Direct messages: the two people, and when anyone last wrote (unix millis).
	DM     []DMMember `json:"dm,omitempty"`
	LastAt int64      `json:"lastAt,omitempty"`
}

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS channels (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('text','voice'))
);
CREATE TABLE IF NOT EXISTS messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  channel_id INTEGER NOT NULL REFERENCES channels(id),
  author TEXT NOT NULL,
  content TEXT NOT NULL,
  image_url TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_by_channel ON messages(channel_id, id);
` + uploadsSchema + `
-- How loud "owner" hears "target", wherever they meet (per user, not per channel).
CREATE TABLE IF NOT EXISTS user_volumes (
  owner  TEXT NOT NULL,
  target TEXT NOT NULL,
  voice  REAL NOT NULL DEFAULT 1,
  stream REAL NOT NULL DEFAULT 1,
  PRIMARY KEY (owner, target)
);`)
	if err != nil {
		return nil, err
	}
	if err := migrateMessages(db); err != nil {
		return nil, err
	}
	if err := migrateAuth(db); err != nil {
		return nil, err
	}
	if err := migrateInvites(db); err != nil {
		return nil, err
	}
	if err := migrateSettings(db); err != nil {
		return nil, err
	}
	if err := migrateReads(db); err != nil {
		return nil, err
	}
	if err := migrateAvatars(db); err != nil {
		return nil, err
	}
	if err := migrateNotify(db); err != nil {
		return nil, err
	}
	if err := migratePasswords(db); err != nil {
		return nil, err
	}
	if err := migrateAccountSafety(db); err != nil {
		return nil, err
	}
	if err := migrateModeration(db); err != nil {
		return nil, err
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM channels`).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		if _, err := db.Exec(`INSERT INTO channels(name, kind) VALUES
  ('general','text'), ('General','voice')`); err != nil { // starter channels; nothing special about them
			return nil, err
		}
	}
	// After the starter channels, so a new server gets them in categories too.
	if err := migrateCategories(db); err != nil {
		return nil, err
	}
	if err := migrateSoundboard(db); err != nil {
		return nil, err
	}
	if err := migrateThreads(db); err != nil {
		return nil, err
	}
	if err := migrateDMs(db); err != nil {
		return nil, err
	}
	if err := createFormerMembers(db); err != nil {
		return nil, err
	}
	if err := migrateAccountIDs(db, path); err != nil {
		return nil, err
	}
	return db, nil
}

func (s *server) getChannel(id int64) (Channel, error) {
	var c Channel
	var dm bool
	err := s.db.QueryRow(`SELECT id, name, kind, private, parent_id, root_message, dm FROM channels WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.Kind, &c.Private, &c.ParentID, &c.RootMessage, &dm)
	if err == nil && dm {
		c.LastAt = s.lastMessageAt(c.ID)
		c.DM, err = s.dmMembers(c.ID)
	}
	if err == nil && c.Private {
		c.Roles = s.channelRoles(c.ID)
	}
	return c, err
}

func (s *server) channelRoles(id int64) []int64 {
	s.az.mu.RLock()
	defer s.az.mu.RUnlock()
	return append([]int64{}, s.az.chanRoles[id]...)
}

// ---------- HTTP handlers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *server) listChannels(w http.ResponseWriter, r *http.Request, user string) {
	rows, err := s.db.Query(`SELECT id, name, kind, private, category_id, position, parent_id, root_message, dm FROM channels ORDER BY position, id`)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		var c Channel
		var dm bool
		if err := rows.Scan(&c.ID, &c.Name, &c.Kind, &c.Private, &c.CategoryID, &c.Position, &c.ParentID, &c.RootMessage, &dm); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		if !s.canSee(user, c.ID) {
			continue
		}
		if c.Private {
			c.Roles = s.channelRoles(c.ID)
		}
		if dm {
			c.DM = []DMMember{} // filled in below: one query at a time
		}
		out = append(out, c)
	}
	rows.Close()
	for i := range out {
		if out[i].DM != nil {
			out[i].LastAt = s.lastMessageAt(out[i].ID)
			if out[i].DM, err = s.dmMembers(out[i].ID); err != nil {
				httpErr(w, 500, err.Error())
				return
			}
		}
	}
	s.fillReadState(user, out)
	writeJSON(w, 200, out)
}

func (s *server) createChannel(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermManageChannels) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var c Channel
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&c); err != nil {
		httpErr(w, 400, "bad json")
		return
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 50 || (c.Kind != "text" && c.Kind != "voice") {
		httpErr(w, 400, "name (1-50 chars) and kind (text|voice) required")
		return
	}
	if c.Kind == "text" {
		c.Name = strings.ToLower(strings.ReplaceAll(c.Name, " ", "-"))
	}
	if !s.categoryExists(c.CategoryID) {
		httpErr(w, 400, "no such category")
		return
	}
	// Last in its category.
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(position), -1) + 1 FROM channels WHERE category_id = ?`, c.CategoryID).Scan(&c.Position); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	res, err := s.db.Exec(`INSERT INTO channels(name, kind, category_id, position) VALUES (?,?,?,?)`, c.Name, c.Kind, c.CategoryID, c.Position)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	c.ID, _ = res.LastInsertId()
	s.hub.broadcast(event{Type: "channel_created", Channel: &c})
	writeJSON(w, 201, c)
}

func (s *server) listMessages(w http.ResponseWriter, r *http.Request, user string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || !s.canSee(user, id) {
		httpErr(w, 400, "bad channel id")
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if before <= 0 {
		before = 1 << 62
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	out, err := s.queryMessages(`WHERE m.channel_id = ? AND m.id < ? ORDER BY m.id DESC LIMIT ?`, id, before, limit)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	// return oldest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	writeJSON(w, 200, out)
}

var imageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// videoType names the video formats people can post. MP4 and QuickTime
// files (both start with an "ftyp" box) are saved as .mp4, which browsers
// play when the codecs are H.264/AAC; WebM as .webm.
func videoType(head []byte) string {
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		return ".mp4"
	}
	if http.DetectContentType(head) == "video/webm" {
		return ".webm"
	}
	return ""
}

// POST /api/upload: one attachment for a message.
func (s *server) upload(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermUploadImages) {
		httpErr(w, 403, "you don't have permission to post attachments")
		return
	}
	limit := max(s.cfg.MaxUploadBytes, s.cfg.MaxVideoBytes)
	r.Body = http.MaxBytesReader(w, r.Body, limit+1024)
	f, fh, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpErr(w, 413, fmt.Sprintf("file too large (images and documents up to %d MB, videos up to %d MB)", s.cfg.MaxUploadBytes>>20, s.cfg.MaxVideoBytes>>20))
			return
		}
		httpErr(w, 400, "missing file field")
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	ext, isImage := imageExt[http.DetectContentType(head)]
	if !isImage {
		ext = videoType(head)
	}
	filename := downloadName(fh.Filename, head)
	if filename != "" {
		ext = ".file"
	}
	switch {
	case ext == "":
		httpErr(w, 415, "unsupported file type or filename. Choose an image, video, PDF, TXT, MD, CSV, DOCX, XLSX, PPTX or ZIP file")
		return
	case (isImage || filename != "") && fh.Size > s.cfg.MaxUploadBytes:
		httpErr(w, 413, fmt.Sprintf("attachment too large (max %d MB)", s.cfg.MaxUploadBytes>>20))
		return
	case !isImage && filename == "" && fh.Size > s.cfg.MaxVideoBytes:
		httpErr(w, 413, fmt.Sprintf("video too large (max %d MB)", s.cfg.MaxVideoBytes>>20))
		return
	}
	url, err := s.storeUpload(ext, head, f)
	if err == nil && filename != "" {
		_, err = s.db.Exec(`INSERT INTO upload_files(url, name, size) VALUES (?, ?, ?)`, url, filename, fh.Size)
	}
	if err == nil {
		err = s.rememberUpload(url, user)
	}
	if err != nil {
		if url != "" {
			os.Remove(filepath.Join(s.cfg.DataDir, "uploads", filepath.Base(url)))
			s.db.Exec(`DELETE FROM upload_files WHERE url = ?`, url)
		}
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]string{"url": url})
}

// storeUpload writes head followed by the rest of f to a new file in uploads/.
func (s *server) storeUpload(ext string, head []byte, f io.Reader) (string, error) {
	name := randomID() + ext
	path := filepath.Join(s.cfg.DataDir, "uploads", name)
	tmp := path + ".partial"
	dst, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	if _, err = dst.Write(head); err == nil {
		_, err = io.Copy(dst, f)
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	return "/uploads/" + name, nil
}

// saveImage stores the image in the request's "file" field under uploads/ and
// returns its URL, or writes an error response and returns false.
func (s *server) saveImage(w http.ResponseWriter, r *http.Request, maxBytes int64) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1024)
	f, _, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpErr(w, 413, fmt.Sprintf("file too large (max %d MB)", maxBytes>>20))
			return "", false
		}
		httpErr(w, 400, "missing file field")
		return "", false
	}
	defer f.Close()

	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	ext, ok := imageExt[http.DetectContentType(head[:n])]
	if !ok {
		httpErr(w, 415, "only png, jpeg, gif and webp images are allowed")
		return "", false
	}
	url, err := s.storeUpload(ext, head[:n], f)
	if err != nil {
		httpErr(w, 500, err.Error())
		return "", false
	}
	return url, true
}

func (s *server) voiceToken(w http.ResponseWriter, r *http.Request, user string) {
	var req struct {
		ChannelID int64 `json:"channelId"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		httpErr(w, 400, "bad json")
		return
	}
	ch, err := s.getChannel(req.ChannelID)
	if err != nil || ch.Kind != "voice" || !s.canSee(user, ch.ID) {
		httpErr(w, 404, "no such voice channel")
		return
	}
	if !s.can(user, PermConnect) {
		httpErr(w, 403, "you don't have permission to join voice channels")
		return
	}
	_, token, expiry := s.requestSession(r)
	if token == "" {
		httpErr(w, 401, "sign in first")
		return
	}
	at := auth.NewAccessToken(s.cfg.LiveKitKey, s.cfg.LiveKitSecret)
	at.SetVideoGrant(s.voiceGrant(user, ch.ID)).
		SetIdentity(user).
		SetName(s.nameOf(user)).
		SetMetadata(callSession(token)).
		SetValidFor(min(6*time.Hour, time.Until(expiry)))
	tok, err := at.ToJWT()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"token": tok, "url": s.cfg.LiveKitURL})
}

func roomName(channelID int64) string { return "voice-" + strconv.FormatInt(channelID, 10) }

// Volume is how loud one user hears another: their voice and their stream
// audio, each 0..2 (0% to 200%).
type Volume struct {
	Voice  float64 `json:"voice"`
	Stream float64 `json:"stream"`
}

// getVolumes returns every volume preference a user has set, keyed by target user.
func (s *server) getVolumes(w http.ResponseWriter, r *http.Request, owner string) {
	rows, err := s.db.Query(`SELECT target, voice, stream FROM user_volumes WHERE owner = ?`, owner)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := map[string]Volume{}
	for rows.Next() {
		var t string
		var v Volume
		if err := rows.Scan(&t, &v.Voice, &v.Stream); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
		out[t] = v
	}
	writeJSON(w, 200, out)
}

func (s *server) putVolume(w http.ResponseWriter, r *http.Request, owner string) {
	target, ok := s.findUser(r.PathValue("target"))
	var v Volume
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&v); err != nil || !ok {
		httpErr(w, 400, "an existing member and {voice, stream} required")
		return
	}
	clamp := func(x float64) float64 { return max(0, min(2, x)) }
	v.Voice, v.Stream = clamp(v.Voice), clamp(v.Stream)
	if v.Voice == 1 && v.Stream == 1 {
		// back to defaults: don't keep a row around
		_, err := s.db.Exec(`DELETE FROM user_volumes WHERE owner = ? AND target = ?`, owner, target)
		if err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	} else if _, err := s.db.Exec(`INSERT INTO user_volumes(owner, target, voice, stream) VALUES (?,?,?,?)
ON CONFLICT(owner, target) DO UPDATE SET voice = excluded.voice, stream = excluded.stream`,
		owner, target, v.Voice, v.Stream); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, v)
}

func cleanName(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 32 {
		s = s[:32]
	}
	return s
}

func randomID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
