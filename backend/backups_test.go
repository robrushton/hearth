package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupAndRestore(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	s.cfg.BackupKeep = 2
	os.MkdirAll(filepath.Join(s.cfg.DataDir, "uploads"), 0o755)
	os.WriteFile(filepath.Join(s.cfg.DataDir, "uploads", "cat.png"), []byte("not really a png"), 0o644)
	if _, err := s.db.Exec(`INSERT INTO messages(channel_id, author, content, created_at) VALUES (1, 'Admin', 'keep me', 1)`); err != nil {
		t.Fatal(err)
	}

	if code, _ := bob.do("POST", "/api/admin/backups", nil); code != 403 {
		t.Fatalf("member backup: %d, want 403", code)
	}
	if code, _ := bob.do("GET", "/api/admin/health", nil); code != 403 {
		t.Fatalf("member health: %d, want 403", code)
	}
	code, out := admin.do("POST", "/api/admin/backups", nil)
	if code != 201 {
		t.Fatalf("backup: %d %v", code, out)
	}
	name := out["name"].(string)
	zr, err := zip.OpenReader(filepath.Join(s.backupDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range zr.File {
		got[f.Name] = true
	}
	zr.Close()
	if !got["chat.db"] || !got["uploads/cat.png"] {
		t.Fatalf("backup holds %v", got)
	}

	// Health lists it.
	code, hl := admin.do("GET", "/api/admin/health", nil)
	if code != 200 || len(hl["backups"].([]any)) != 1 || hl["members"].(float64) != 2 {
		t.Fatalf("health: %d %v", code, hl)
	}

	// Pruning keeps the newest BackupKeep (names differ by the second).
	for _, n := range []string{"hearth-backup-20200101-000000.zip", "hearth-backup-20200102-000000.zip"} {
		os.WriteFile(filepath.Join(s.backupDir(), n), []byte("x"), 0o644)
	}
	s.pruneBackups()
	if bs := s.listBackups(); len(bs) != 2 || bs[0].Name != name {
		t.Fatalf("after prune: %v", bs)
	}

	// Path tricks don't download other files.
	if code, _ := admin.do("GET", "/api/admin/backups/..%2Fchat.db", nil); code != 404 {
		t.Fatalf("bad name: %d, want 404", code)
	}

	// Restore into a fresh folder.
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, "chat.db"), []byte("old"), 0o644)
	if err := restoreBackup(dst, filepath.Join(s.backupDir(), name)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "uploads", "cat.png")); string(b) != "not really a png" {
		t.Fatalf("restored upload: %q", b)
	}
	db, err := openDB(filepath.Join(dst, "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var content string
	if err := db.QueryRow(`SELECT content FROM messages WHERE author = 'Admin'`).Scan(&content); err != nil || content != "keep me" {
		t.Fatalf("restored message: %q %v", content, err)
	}
	if m, _ := filepath.Glob(filepath.Join(dst, "before-restore-*", "chat.db")); len(m) != 1 {
		t.Fatal("old database wasn't moved aside")
	}
}
