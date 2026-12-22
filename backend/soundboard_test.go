package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// wav makes a silent mono 8 kHz 16-bit WAV of the given length.
func wav(millis int) []byte {
	data := 8000 * 2 * millis / 1000
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("RIFF")
	binary.Write(&b, le, uint32(36+data))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, le, struct {
		Size                 uint32
		Format, Channels     uint16
		Rate, ByteRate       uint32
		Align, BitsPerSample uint16
	}{16, 1, 1, 8000, 16000, 2, 16})
	b.WriteString("data")
	binary.Write(&b, le, uint32(data))
	b.Write(make([]byte, data))
	return b.Bytes()
}

func TestSoundboard(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	carol := register(t, s, h, "Carol")

	upload := func(who *tc, data []byte, name string, millis int) (int, Sound) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "clip")
		fw.Write(data)
		mw.WriteField("name", name)
		mw.WriteField("emoji", "🎺")
		mw.WriteField("millis", strconv.Itoa(millis))
		mw.Close()
		req := httptest.NewRequest("POST", "/api/sounds", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(who.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out Sound
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if !s.can(idOf(s, "Bob"), PermSoundboard) {
		t.Fatal("@everyone should have the soundboard")
	}
	code, horn := upload(bob, wav(1500), "  Air   horn ", 0)
	if code != 201 || horn.Name != "Air horn" || horn.Millis != 1500 || !strings.HasSuffix(horn.URL, ".wav") {
		t.Fatalf("upload: %d %+v", code, horn)
	}
	// The WAV header wins over what the app says.
	if code, _ := upload(bob, wav(6000), "Long", 4000); code != 400 {
		t.Fatalf("6 s wav: %d, want 400", code)
	}
	if code, _ := upload(bob, []byte("ID3\x04\x00\x00\x00\x00\x00\x00 plus mp3 frames"), "Mp3", 6000); code != 400 {
		t.Fatalf("6 s mp3: %d, want 400", code)
	}
	if code, x := upload(bob, []byte("ID3\x04\x00\x00\x00\x00\x00\x00 plus mp3 frames"), "Mp3", 3000); code != 201 || !strings.HasSuffix(x.URL, ".mp3") {
		t.Fatalf("mp3: %d %+v", code, x)
	}
	if code, _ := upload(bob, []byte("just some text, no audio"), "Text", 1000); code != 415 {
		t.Fatalf("text: %d, want 415", code)
	}

	// Playing needs you in voice, and reaches only that channel.
	path := "/api/sounds/" + strconv.FormatInt(horn.ID, 10)
	if code, _ := bob.do("POST", path+"/play", nil); code != 400 {
		t.Fatalf("play outside voice: %d, want 400", code)
	}
	inBob := &client{user: idOf(s, "Bob"), voice: 3, send: make(chan []byte, 8)}
	inCarol := &client{user: idOf(s, "Carol"), voice: 3, send: make(chan []byte, 8)}
	elsewhere := &client{user: idOf(s, "Admin"), voice: 0, send: make(chan []byte, 8)}
	s.hub.mu.Lock()
	for _, c := range []*client{inBob, inCarol, elsewhere} {
		s.hub.clients[c] = struct{}{}
	}
	s.hub.mu.Unlock()
	if code, _ := bob.do("POST", path+"/play", nil); code != 204 {
		t.Fatalf("play: %d", code)
	}
	if code, _ := bob.do("POST", path+"/play", nil); code != 429 {
		t.Fatalf("play again at once: %d, want 429", code)
	}
	if len(inCarol.send) != 1 || len(elsewhere.send) != 0 {
		t.Fatalf("carol got %d, admin got %d", len(inCarol.send), len(elsewhere.send))
	}
	var e event
	json.Unmarshal(<-inCarol.send, &e)
	if e.Type != "sound_play" || e.SoundID != horn.ID || e.User != idOf(s, "Bob") {
		t.Fatalf("event %+v", e)
	}

	// Entrance sound, shown in the member list; deleting the sound clears it.
	if code, _ := carol.do("PUT", "/api/me/sounds", map[string]int64{"join": horn.ID}); code != 204 {
		t.Fatalf("set sounds: %d", code)
	}
	if code, _ := carol.do("PUT", "/api/me/sounds", map[string]int64{"join": 999}); code != 400 {
		t.Fatalf("unknown sound: %d", code)
	}
	var js int64
	s.db.QueryRow(`SELECT join_sound FROM users WHERE name = 'Carol'`).Scan(&js)
	if js != horn.ID {
		t.Fatalf("join_sound = %d", js)
	}
	if code, _ := carol.do("DELETE", path, nil); code != 403 {
		t.Fatalf("carol deletes bob's sound: %d, want 403", code)
	}
	if code, _ := admin.do("DELETE", path, nil); code != 204 {
		t.Fatalf("admin deletes: %d", code)
	}
	s.db.QueryRow(`SELECT join_sound FROM users WHERE name = 'Carol'`).Scan(&js)
	if js != 0 {
		t.Fatal("deleted sound still Carol's entrance sound")
	}
}
