package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "uploads"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(filepath.Join(dir, "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// Tests use a fixed set of channels, not the starter ones.
	if _, err := db.Exec(`DELETE FROM channels; INSERT INTO channels(id, name, kind) VALUES
  (1,'general','text'), (2,'screenshots','text'), (3,'Lounge','voice'), (4,'Gaming','voice')`); err != nil {
		t.Fatal(err)
	}
	return &server{cfg: config{DataDir: dir, RetentionDays: 30}, db: db, hub: newHub()}
}

// addMessage inserts a message created daysAgo days ago, with an image file
// of the given name if image is not empty.
func addMessage(t *testing.T, s *server, content, image string, daysAgo int) int64 {
	t.Helper()
	url := ""
	if image != "" {
		url = "/uploads/" + image
		writeUpload(t, s, image, 2*time.Hour)
	}
	m, err := s.insertMessage(Message{ChannelID: 1, AuthorID: "alice", Content: content, ImageURL: url})
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-time.Duration(daysAgo) * 24 * time.Hour).UnixMilli()
	if _, err := s.db.Exec(`UPDATE messages SET created_at = ? WHERE id = ?`, created, m.ID); err != nil {
		t.Fatal(err)
	}
	return m.ID
}

func writeUpload(t *testing.T, s *server, name string, age time.Duration) {
	t.Helper()
	p := filepath.Join(s.cfg.DataDir, "uploads", name)
	if err := os.WriteFile(p, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
}

func exists(s *server, name string) bool {
	_, err := os.Stat(filepath.Join(s.cfg.DataDir, "uploads", name))
	return err == nil
}

func TestPurgeKeepsPinnedAndRecent(t *testing.T) {
	s := testServer(t)
	oldGone := addMessage(t, s, "old, unpinned", "old.png", 31)
	oldPinned := addMessage(t, s, "old, pinned", "pinned.png", 45)
	recent := addMessage(t, s, "recent", "recent.png", 29)
	reply := addMessage(t, s, "", "", 0)
	if _, err := s.setPin(oldPinned, "bob", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.setReaction(oldGone, "bob", "🔥", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE messages SET reply_to = ? WHERE id = ?`, oldGone, reply); err != nil {
		t.Fatal(err)
	}
	writeUpload(t, s, "never-sent-old.png", 3*time.Hour)   // uploaded, never sent
	writeUpload(t, s, "never-sent-fresh.png", time.Minute) // may be about to be sent

	cutoff := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	n, files, err := s.purgeBefore(cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || files != 2 {
		t.Errorf("purged %d messages and %d files, want 1 and 2", n, files)
	}
	if _, err := s.getMessage(oldGone); err == nil {
		t.Error("old unpinned message survived")
	}
	for _, id := range []int64{oldPinned, recent, reply} {
		if _, err := s.getMessage(id); err != nil {
			t.Errorf("message %d was deleted: %v", id, err)
		}
	}
	var reactions int
	s.db.QueryRow(`SELECT COUNT(*) FROM reactions`).Scan(&reactions)
	if reactions != 0 {
		t.Errorf("%d reactions of the deleted message remain", reactions)
	}
	if r, _ := s.getMessage(reply); r.ReplyTo == nil || !r.ReplyTo.Deleted {
		t.Errorf("reply should show its original as deleted, got %+v", r.ReplyTo)
	}
	for name, want := range map[string]bool{
		"old.png": false, "never-sent-old.png": false,
		"pinned.png": true, "recent.png": true, "never-sent-fresh.png": true,
	} {
		if exists(s, name) != want {
			t.Errorf("%s exists = %v, want %v", name, !want, want)
		}
	}

	// Unpinning puts the old message back in the window: the next run removes it.
	if _, err := s.setPin(oldPinned, "bob", false); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := s.purgeBefore(cutoff); n != 1 || exists(s, "pinned.png") {
		t.Errorf("after unpinning: purged %d, file left = %v", n, exists(s, "pinned.png"))
	}
}

func TestValidEmoji(t *testing.T) {
	for s, want := range map[string]bool{
		"👍": true, "❤️": true, "1️⃣": true, "👨‍👩‍👧": true, "🇺🇸": true,
		"": false, "a": false, "lol": false, "<b>": false, "👍 👍": false, "é": false,
	} {
		if got := validEmoji(s); got != want {
			t.Errorf("validEmoji(%q) = %v, want %v", s, got, want)
		}
	}
}
