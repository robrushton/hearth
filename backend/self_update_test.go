package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadAndSwapPrograms(t *testing.T) {
	body := []byte("the new program")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x" {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	exe := filepath.Join(t.TempDir(), "hearth-server"+exeSuffix())
	os.WriteFile(exe, []byte("the old program"), 0o755)

	if err := downloadProgram(srv.URL+"/x", newProgram(exe), want[:62]+"00"); err == nil {
		t.Fatal("wrong checksum accepted")
	}
	if err := downloadProgram(srv.URL+"/missing", newProgram(exe), want); err == nil {
		t.Fatal("404 accepted")
	}
	if err := downloadProgram(srv.URL+"/x", newProgram(exe), want); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if err := swapPrograms(exe); err != nil {
		t.Fatal(err)
	}
	if read(exe) != "the new program" || read(oldProgram(exe)) != "the old program" {
		t.Fatalf("after the swap: %q, old %q", read(exe), read(oldProgram(exe)))
	}
	if err := swapBack(exe); err != nil || read(exe) != "the old program" {
		t.Fatalf("after swapping back: %q %v", read(exe), err)
	}
	// Nothing to swap in: the old program stays where it was.
	if err := swapPrograms(exe); err == nil || read(exe) != "the old program" {
		t.Fatalf("no new program: %q %v", read(exe), err)
	}
}

func TestInstallUpdateIsForAdmins(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	bob := register(t, s, h, "Bob")
	if code, _ := bob.do("POST", "/api/admin/update", nil); code != 403 {
		t.Fatalf("Bob: %d, want 403", code)
	}
	if code, _ := admin.do("POST", "/api/admin/update", nil); code != 409 { // a dev build
		t.Fatalf("dev build: %d, want 409", code)
	}
}

func TestBackupCopies(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Admin")
	s.cfg.BackupKeep = 2
	s.cfg.BackupCopyDir = filepath.Join(t.TempDir(), "usb", "hearth")
	os.MkdirAll(s.backupDir(), 0o755)
	os.WriteFile(filepath.Join(s.backupDir(), "hearth-backup-20200101-000000.zip"), []byte("earlier"), 0o644)

	code, b := admin.do("POST", "/api/admin/backups", nil)
	if code != 201 {
		t.Fatalf("%d %v", code, b)
	}
	other := filepath.Join(s.cfg.BackupCopyDir, "notes.txt")
	os.WriteFile(other, []byte("not ours"), 0o644)
	has := func(name string) bool { _, err := os.Stat(filepath.Join(s.cfg.BackupCopyDir, name)); return err == nil }
	if !has(b["name"].(string)) || !has("hearth-backup-20200101-000000.zip") {
		t.Fatal("both backups should be copied, also one made earlier")
	}
	// Old copies go as old backups do; other files stay.
	os.WriteFile(filepath.Join(s.cfg.BackupCopyDir, "hearth-backup-20190101-000000.zip"), []byte("x"), 0o644)
	s.copyBackups()
	if has("hearth-backup-20190101-000000.zip") || !has("notes.txt") {
		t.Fatal("pruning copies")
	}
	_, hl := admin.do("GET", "/api/admin/health", nil)
	if hl["backupCopyDir"] != s.cfg.BackupCopyDir || hl["backupCopyError"] != nil {
		t.Fatalf("health: %v %v", hl["backupCopyDir"], hl["backupCopyError"])
	}

	// A drive that isn't there: the backup itself still works, and admins see why.
	s.cfg.BackupCopyDir = filepath.Join(other, "under-a-file")
	if _, err := s.makeBackup(); err != nil {
		t.Fatal(err)
	}
	if _, hl = admin.do("GET", "/api/admin/health", nil); hl["backupCopyError"] == nil {
		t.Fatal("health should say copying failed")
	}
}
