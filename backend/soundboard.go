package main

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Soundboard: short clips anyone with the permission can upload and play into
// their voice channel. Playing one tells everyone in that channel to play the
// file themselves, so nothing is mixed into anyone's microphone. Each person
// can also pick a clip as their entrance and exit sound, heard instead of the
// join and leave chime.

const (
	maxSoundBytes  = 1 << 20
	maxSoundMillis = 5000
	maxSounds      = 60
	soundCooldown  = 800 * time.Millisecond // between one person's plays
)

type Sound struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Emoji     string `json:"emoji,omitempty"`
	URL       string `json:"url"`
	Uploader  string `json:"uploader"`
	Millis    int    `json:"millis"`
	CreatedAt int64  `json:"createdAt"`
}

func migrateSoundboard(db *sql.DB) error {
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS sounds (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  emoji      TEXT NOT NULL DEFAULT '',
  url        TEXT NOT NULL,
  uploader   TEXT NOT NULL COLLATE NOCASE,
  millis     INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);`); err != nil {
		return err
	}
	for _, col := range []string{"join_sound", "leave_sound"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = ?`, col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE users ADD COLUMN ` + col + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
				return err
			}
		}
	}
	// Servers made before the soundboard: let @everyone use it, once.
	var done int
	_ = db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'soundboard_v1'`).Scan(&done)
	if done == 0 {
		if _, err := db.Exec(`UPDATE roles SET perms = perms | ? WHERE id = ?`, PermSoundboard, everyoneRoleID); err != nil {
			return err
		}
		if _, err := db.Exec(`INSERT INTO settings(key, value) VALUES ('soundboard_v1', '1')`); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) listSoundRows() ([]Sound, error) {
	rows, err := s.db.Query(`SELECT id, name, emoji, url, uploader, millis, created_at FROM sounds ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sound{}
	for rows.Next() {
		var x Sound
		if err := rows.Scan(&x.ID, &x.Name, &x.Emoji, &x.URL, &x.Uploader, &x.Millis, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *server) listSounds(w http.ResponseWriter, r *http.Request, user string) {
	out, err := s.listSoundRows()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, out)
}

// audioExt recognises the audio formats browsers can play everywhere.
func audioExt(head []byte) string {
	switch {
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		return ".wav"
	case len(head) >= 4 && string(head[:4]) == "OggS":
		return ".ogg"
	case len(head) >= 3 && string(head[:3]) == "ID3",
		len(head) >= 2 && head[0] == 0xFF && head[1]&0xE0 == 0xE0 && head[1]&0x06 != 0:
		return ".mp3"
	case len(head) >= 4 && bytes.Equal(head[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return ".webm"
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return ".m4a"
	}
	return ""
}

// wavMillis reads a WAV file's length from its header, or -1 if it can't tell.
func wavMillis(b []byte) int {
	le := binary.LittleEndian
	var byteRate uint32
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), le.Uint32(b[p+4:])
		switch id {
		case "fmt ":
			if p+16 <= len(b) {
				byteRate = le.Uint32(b[p+16:])
			}
		case "data":
			if byteRate == 0 {
				return -1
			}
			return int(uint64(size) * 1000 / uint64(byteRate))
		}
		p += 8 + int(size) + int(size&1)
	}
	return -1
}

func cleanSoundName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > 32 {
		return "", errors.New("sound names are 1–32 characters")
	}
	return name, nil
}

// POST /api/sounds, multipart: file, name, emoji, millis (length measured by the app)
func (s *server) uploadSound(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermSoundboard) {
		httpErr(w, 403, "you don't have permission to use the soundboard")
		return
	}
	var count int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sounds`).Scan(&count)
	if count >= maxSounds {
		httpErr(w, 400, fmt.Sprintf("the soundboard is full (%d sounds); delete one first", maxSounds))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSoundBytes+4096)
	f, _, err := r.FormFile("file")
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpErr(w, 413, "sound files can be at most 1 MB")
			return
		}
		httpErr(w, 400, "missing file field")
		return
	}
	defer f.Close()
	name, err := cleanSoundName(r.FormValue("name"))
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	emoji := strings.TrimSpace(r.FormValue("emoji"))
	if utf8.RuneCountInString(emoji) > 8 {
		httpErr(w, 400, "pick a single emoji")
		return
	}
	millis, _ := strconv.Atoi(r.FormValue("millis"))
	data, err := io.ReadAll(f)
	if err != nil {
		httpErr(w, 400, err.Error())
		return
	}
	ext := audioExt(data)
	if ext == "" {
		httpErr(w, 415, "sounds must be mp3, wav, ogg, m4a or webm audio")
		return
	}
	if ext == ".wav" {
		if m := wavMillis(data); m >= 0 {
			millis = m // trust the file over the app
		}
	}
	if millis <= 0 || millis > maxSoundMillis+100 {
		httpErr(w, 400, "sounds can be at most 5 seconds long")
		return
	}
	url, err := s.storeUpload(ext, nil, bytes.NewReader(data))
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	x := Sound{Name: name, Emoji: emoji, URL: url, Uploader: user, Millis: millis, CreatedAt: time.Now().UnixMilli()}
	res, err := s.db.Exec(`INSERT INTO sounds(name, emoji, url, uploader, millis, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		x.Name, x.Emoji, x.URL, x.Uploader, x.Millis, x.CreatedAt)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	x.ID, _ = res.LastInsertId()
	s.hub.broadcast(event{Type: "sounds_changed"})
	writeJSON(w, 201, x)
}

func (s *server) soundFromPath(w http.ResponseWriter, r *http.Request) (Sound, bool) {
	var x Sound
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := s.db.QueryRow(`SELECT id, name, emoji, url, uploader, millis, created_at FROM sounds WHERE id = ?`, id).
		Scan(&x.ID, &x.Name, &x.Emoji, &x.URL, &x.Uploader, &x.Millis, &x.CreatedAt)
	if err != nil {
		httpErr(w, 404, "no such sound")
		return x, false
	}
	return x, true
}

// DELETE /api/sounds/{id}: whoever uploaded it, or an admin.
func (s *server) deleteSound(w http.ResponseWriter, r *http.Request, user string) {
	x, ok := s.soundFromPath(w, r)
	if !ok {
		return
	}
	if !strings.EqualFold(x.Uploader, user) && !s.can(user, PermAdmin) {
		httpErr(w, 403, "only whoever uploaded a sound, or an admin, can delete it")
		return
	}
	for _, q := range []string{
		`DELETE FROM sounds WHERE id = ?`,
		`UPDATE users SET join_sound = 0 WHERE join_sound = ?`,
		`UPDATE users SET leave_sound = 0 WHERE leave_sound = ?`,
	} {
		if _, err := s.db.Exec(q, x.ID); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	// The file goes with the next retention pass, once nothing uses it.
	s.hub.broadcast(event{Type: "sounds_changed"})
	w.WriteHeader(204)
}

var soundPlays = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

// POST /api/sounds/{id}/play: everyone in your voice channel hears it.
func (s *server) playSound(w http.ResponseWriter, r *http.Request, user string) {
	x, ok := s.soundFromPath(w, r)
	if !ok {
		return
	}
	ch := s.hub.voiceChannelOf(user)
	switch {
	case ch == 0:
		httpErr(w, 400, "join a voice channel to play sounds")
		return
	case !s.can(user, PermSoundboard):
		httpErr(w, 403, "you don't have permission to use the soundboard")
		return
	case !s.can(user, PermSpeak) || s.serverMuted(user) || ch == s.afkChannel():
		httpErr(w, 403, "you can't make sound in this channel")
		return
	}
	key := strings.ToLower(user)
	soundPlays.Lock()
	if time.Since(soundPlays.last[key]) < soundCooldown {
		soundPlays.Unlock()
		httpErr(w, 429, "slow down a little")
		return
	}
	soundPlays.last[key] = time.Now()
	soundPlays.Unlock()
	s.hub.sendToVoice(ch, event{Type: "sound_play", ChannelID: ch, SoundID: x.ID, User: user})
	w.WriteHeader(204)
}

// sendToVoice delivers an event to every connection in a voice channel.
func (h *hub) sendToVoice(channelID int64, e event) {
	b, _ := json.Marshal(e)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.voice == channelID {
			select {
			case c.send <- b:
			default:
			}
		}
	}
}

// PUT /api/me/sounds {"join": id, "leave": id}; 0 = the usual chime.
func (s *server) setMySounds(w http.ResponseWriter, r *http.Request, user string) {
	var in struct {
		Join  int64 `json:"join"`
		Leave int64 `json:"leave"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	for _, id := range []int64{in.Join, in.Leave} {
		if id == 0 {
			continue
		}
		var n int
		if s.db.QueryRow(`SELECT COUNT(*) FROM sounds WHERE id = ?`, id).Scan(&n); n == 0 {
			httpErr(w, 400, "no such sound")
			return
		}
	}
	if _, err := s.db.Exec(`UPDATE users SET join_sound = ?, leave_sound = ? WHERE name = ?`, in.Join, in.Leave, user); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	s.hub.broadcast(event{Type: "sounds_changed"})
	w.WriteHeader(204)
}
