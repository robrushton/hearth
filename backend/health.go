package main

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/twitchtv/twirp"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

var startedAt = time.Now()

type healthRoom struct {
	Channel      string `json:"channel"`
	Participants int    `json:"participants"`
}

type health struct {
	Version    string  `json:"version"`
	StartedAt  int64   `json:"startedAt"`
	Now        int64   `json:"now"`
	GoVersion  string  `json:"goVersion"`
	OS         string  `json:"os"`
	MemoryMB   float64 `json:"memoryMB"`
	Goroutines int     `json:"goroutines"`

	Connections int `json:"connections"` // open WebSockets (people can have several)
	Online      int `json:"online"`
	InVoice     int `json:"inVoice"`

	Members  int `json:"members"`
	Channels int `json:"channels"`
	Messages int `json:"messages"`

	DatabaseBytes int64  `json:"databaseBytes"`
	UploadsBytes  int64  `json:"uploadsBytes"`
	UploadsFiles  int    `json:"uploadsFiles"`
	DiskFreeBytes int64  `json:"diskFreeBytes"` // on the data folder's drive; 0 if unknown
	DataDir       string `json:"dataDir"`
	RetentionDays int    `json:"retentionDays"`

	LiveKitMode  string       `json:"livekitMode"`
	LiveKitOK    bool         `json:"livekitOk"`
	LiveKitError string       `json:"livekitError,omitempty"`
	LiveKitMS    int64        `json:"livekitMs"`
	Rooms        []healthRoom `json:"rooms"`

	Backups          []backupInfo `json:"backups"`
	BackupEveryHours int          `json:"backupEveryHours"`
	BackupKeep       int          `json:"backupKeep"`
	NextBackup       int64        `json:"nextBackup"` // unix millis; 0 when off
	BackupCopyDir    string       `json:"backupCopyDir,omitempty"`
	BackupError      string       `json:"backupError,omitempty"`
	BackupCopyError  string       `json:"backupCopyError,omitempty"`
}

// GET /api/admin/health
func (s *server) health(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	h := health{
		Version:          version,
		StartedAt:        startedAt.UnixMilli(),
		Now:              time.Now().UnixMilli(),
		GoVersion:        runtime.Version(),
		OS:               runtime.GOOS + "/" + runtime.GOARCH,
		MemoryMB:         float64(ms.Sys) / (1 << 20),
		Goroutines:       runtime.NumGoroutine(),
		DataDir:          s.cfg.DataDir,
		RetentionDays:    s.cfg.RetentionDays,
		LiveKitMode:      s.cfg.LiveKit.Mode,
		Backups:          s.listBackups(),
		BackupEveryHours: s.cfg.BackupEveryHours,
		BackupKeep:       s.cfg.BackupKeep,
		NextBackup:       s.nextBackup(),
		BackupCopyDir:    s.cfg.BackupCopyDir,
		Rooms:            []healthRoom{},
	}
	h.BackupError, _ = s.lastBackupError.Load().(string)
	if s.cfg.BackupCopyDir != "" {
		h.BackupCopyError, _ = copyErr.Load().(string)
	}
	if h.Backups == nil {
		h.Backups = []backupInfo{}
	}
	s.hub.mu.Lock()
	h.Connections = len(s.hub.clients)
	s.hub.mu.Unlock()
	voice, _, online := s.hub.snapshot()
	h.Online = len(online)
	for _, names := range voice {
		h.InVoice += len(names)
	}
	s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM users), (SELECT COUNT(*) FROM channels WHERE dm = 0), (SELECT COUNT(*) FROM messages)`).
		Scan(&h.Members, &h.Channels, &h.Messages)
	for _, n := range []string{"chat.db", "chat.db-wal"} {
		if st, err := os.Stat(filepath.Join(s.cfg.DataDir, n)); err == nil {
			h.DatabaseBytes += st.Size()
		}
	}
	filepath.WalkDir(filepath.Join(s.cfg.DataDir, "uploads"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, err := d.Info(); err == nil {
				h.UploadsBytes += st.Size()
				h.UploadsFiles++
			}
		}
		return nil
	})
	h.DiskFreeBytes = diskFree(s.cfg.DataDir)

	names := map[string]string{}
	if rows, err := s.db.Query(`SELECT id, name FROM channels WHERE kind = 'voice'`); err == nil {
		for rows.Next() {
			var id int64
			var name string
			if rows.Scan(&id, &name) == nil {
				names[roomName(id)] = name
			}
		}
		rows.Close()
	}
	start := time.Now()
	rooms, err := s.lkRooms()
	h.LiveKitMS = time.Since(start).Milliseconds()
	if err != nil {
		h.LiveKitError = err.Error()
		if strings.Contains(h.LiveKitError, "connect") || strings.Contains(h.LiveKitError, "refused") {
			h.LiveKitError = "can't reach LiveKit at " + s.lkAPIURL()
		} else if strings.Contains(h.LiveKitError, "deadline") || strings.Contains(h.LiveKitError, "Timeout") {
			h.LiveKitError = "LiveKit at " + s.lkAPIURL() + " didn't answer within 3 seconds"
		}
	} else {
		h.LiveKitOK = true
		for _, rm := range rooms {
			ch := names[rm.Name]
			if ch == "" {
				ch = rm.Name
			}
			h.Rooms = append(h.Rooms, healthRoom{Channel: ch, Participants: int(rm.NumParticipants)})
		}
	}
	writeJSON(w, 200, h)
}

// lkRooms asks LiveKit for its rooms: a check that it's up and answering.
func (s *server) lkRooms() ([]*livekit.Room, error) {
	at := auth.NewAccessToken(s.cfg.LiveKitKey, s.cfg.LiveKitSecret)
	at.SetVideoGrant(&auth.VideoGrant{RoomList: true}).SetValidFor(time.Minute)
	tok, err := at.ToJWT()
	if err != nil {
		return nil, err
	}
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+tok)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctx, err = twirp.WithHTTPRequestHeaders(ctx, hdr)
	if err != nil {
		return nil, err
	}
	rs := livekit.NewRoomServiceProtobufClient(s.lkAPIURL(), &http.Client{Timeout: 3 * time.Second})
	res, err := rs.ListRooms(ctx, &livekit.ListRoomsRequest{})
	if err != nil {
		return nil, err
	}
	return res.Rooms, nil
}
