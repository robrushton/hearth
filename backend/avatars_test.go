package main

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAvatars(t *testing.T) {
	s, h := authServer(t)
	owner := register(t, s, h, "Owner")

	upload := func(c *tc, data []byte) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, _ := mw.CreateFormFile("file", "me.png")
		fw.Write(data)
		mw.Close()
		req := httptest.NewRequest("POST", "/api/me/avatar", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.AddCookie(c.cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := upload(owner, []byte("not an image")); code != 415 {
		t.Fatalf("text upload: %d, want 415", code)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	if code := upload(owner, png); code != 200 {
		t.Fatalf("png upload: %d", code)
	}
	_, me := owner.do("GET", "/api/me", nil)
	url, _ := me["avatar"].(string)
	if !strings.HasPrefix(url, "/uploads/") {
		t.Fatalf("avatar after upload = %q", url)
	}
	// An old avatar file survives the retention pass while it is in use.
	file := filepath.Join(s.cfg.DataDir, "uploads", filepath.Base(url))
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(file, old, old)
	if _, _, err := s.purgeBefore(time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("avatar file removed by retention: %v", err)
	}

	if code, _ := owner.do("DELETE", "/api/me/avatar", nil); code != 200 {
		t.Fatalf("clear: %d", code)
	}
	if _, me := owner.do("GET", "/api/me", nil); me["avatar"] != "" {
		t.Fatalf("avatar after clear = %v", me["avatar"])
	}
}
