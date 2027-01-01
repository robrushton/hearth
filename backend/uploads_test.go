package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUploadImagesAndVideos(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")
	s.cfg.MaxUploadBytes, s.cfg.MaxVideoBytes = 1<<10, 4<<10

	upload := func(data []byte) (int, string) {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "clip")
		fw.Write(data)
		mw.Close()
		req := httptest.NewRequest("POST", "/api/upload", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(owner.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out struct{ URL string }
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out.URL
	}
	pad := func(b []byte, n int) []byte { return append(b, make([]byte, n)...) }
	mp4 := pad([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), 100)
	mov := pad([]byte("\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00qt  "), 100)
	webm := pad([]byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01webm"), 100)
	gif := pad([]byte("GIF89a\x01\x00\x01\x00"), 100)

	for name, c := range map[string]struct {
		data []byte
		code int
		ext  string
	}{
		"mp4":        {mp4, 201, ".mp4"},
		"mov as mp4": {mov, 201, ".mp4"},
		"webm":       {webm, 201, ".webm"},
		"gif":        {gif, 201, ".gif"},
		"text":       {[]byte("hello there, not a video"), 415, ""},
		"big gif":    {pad([]byte("GIF89a"), 2<<10), 413, ""}, // over the image limit
		"big mp4":    {pad(mp4, 3<<10), 201, ".mp4"},          // under the video limit
		"huge mp4":   {pad(mp4, 5<<10), 413, ""},
	} {
		code, url := upload(c.data)
		if code != c.code || (c.ext != "" && !strings.HasSuffix(url, c.ext)) {
			t.Errorf("%s: %d %q, want %d *%s", name, code, url, c.code, c.ext)
		}
	}
}

func TestDownloadNames(t *testing.T) {
	for _, test := range []struct {
		name, head string
		allowed    bool
	}{
		{"agenda.pdf", "%PDF-1.7", true},
		{"notes.txt", "ordinary text", true},
		{"notes.md", "# Minutes", true},
		{"table.csv", "x,y", true},
		{"slides.pptx", "PK\x03\x04", true},
		{"files.zip", "PK\x03\x04", true},
		{"report.docx", "PK\x03\x04", true},
		{"data.xlsx", "PK\x03\x04", true},
		{"script.html", "<html>", false},
		{"program.exe", "MZ", false},
		{"wrong.pdf", "text", false},
		{"wrong.zip", "text", false},
		{"wrong.txt", "<html>", false},
		{"../test.txt", "text", false},
		{"danger\r\n.txt", "text", false},
		{"bad\u202ename.txt", "text", false},
	} {
		if got := downloadName(test.name, []byte(test.head)); (got == test.name) != test.allowed {
			t.Errorf("%q gave %q", test.name, got)
		}
	}
}
