package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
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

func TestBackupRecoveryDrill(t *testing.T) {
	s, h := authServer(t)
	admin := register(t, s, h, "Owner")
	register(t, s, h, "Reader")
	uid := idOf(s, "Owner")
	s.cfg.BackupCopyDir = t.TempDir()
	s.cfg.BackupKeep = 2
	upload := "sample.png"
	path := filepath.Join(s.cfg.DataDir, "uploads", upload)
	data := []byte("unique sample photo bytes for CRC check")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	msg, err := s.insertMessage(Message{AuthorID: uid, ChannelID: 1, Content: "keep this", ImageURL: "/uploads/" + upload})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.setPin(msg.ID, uid, true); err != nil {
		t.Fatal(err)
	}
	code, dm := admin.do("POST", "/api/dms", map[string]any{"user": idOf(s, "Reader")})
	if code >= 300 {
		t.Fatal(code)
	}
	dmID := int64(dm["id"].(float64))
	if _, err := s.insertMessage(Message{ChannelID: dmID, AuthorID: uid, Content: "private"}); err != nil {
		t.Fatal(err)
	}
	backup, err := s.makeBackup()
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(s.cfg.BackupCopyDir, backup.Name)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.makeBackup(); err == nil {
		t.Fatal("published a backup missing a referenced file")
	}
	if _, health := admin.do("GET", "/api/admin/health", nil); health["backupError"] == nil {
		t.Fatal("missing backup error")
	}
	// Simulate a read error and a valid zip with an incomplete set of files.
	dst := t.TempDir()
	current := filepath.Join(dst, "chat.db")
	if err := os.WriteFile(current, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	archive, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	pos := bytes.Index(archive, data)
	if pos < 0 {
		t.Fatal("missing sample")
	}
	archive[pos] ^= 1
	damaged := filepath.Join(t.TempDir(), "damaged.zip")
	if err := os.WriteFile(damaged, archive, 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"crc", "missing", "invalid"} {
		if kind != "crc" {
			f, err := os.Create(damaged)
			if err != nil {
				t.Fatal(err)
			}
			z := zip.NewWriter(f)
			if kind == "invalid" {
				w, _ := z.Create("chat.db")
				w.Write([]byte("not a database"))
			} else {
				src, err := zip.OpenReader(copyPath)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range src.File {
					if entry.Name == "chat.db" {
						if err := z.Copy(entry); err != nil {
							t.Fatal(err)
						}
					}
				}
				src.Close()
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
		if err := restoreBackup(dst, damaged); err == nil {
			t.Fatalf("accepted %s", kind)
		}
		if b, _ := os.ReadFile(current); string(b) != "original" {
			t.Fatalf("%s changed original data", kind)
		}
		if files, _ := os.ReadDir(dst); len(files) != 1 {
			t.Fatalf("%s left partial restore", kind)
		}
	}
	if err := restoreBackup(dst, copyPath); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(current)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var sessions int
	if err := db.QueryRow("SELECT COUNT(*) FROM sessions").Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("restored stale sessions %d: %v", sessions, err)
	}
	if code, _ := admin.do("GET", "/api/me", nil); code != 200 {
		t.Fatal("restore invalidated the original server")
	}
	restored := &server{db: db, hub: newHub(), cfg: config{DataDir: dst}}
	if err := restored.reloadAuthz(); err != nil {
		t.Fatal(err)
	}
	if !restored.can(uid, PermAdmin) || !restored.canSee(idOf(s, "Reader"), dmID) {
		t.Fatal("role or DM lost")
	}
	if m, err := restored.getMessage(msg.ID); err != nil || m.PinnedAt == 0 || m.Content != "keep this" {
		t.Fatalf("lost pin: %v %v", m, err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "uploads", upload)); err != nil || !bytes.Equal(b, data) {
		t.Fatal("lost attachment")
	}
}

func TestRestoreRollback(t *testing.T) {
	for _, failAt := range []string{"chat.db-wal", "uploads", "new-db"} {
		t.Run(failAt, func(t *testing.T) {
			dir, stage, aside := t.TempDir(), t.TempDir(), t.TempDir()
			names := []string{"chat.db", "chat.db-wal", "chat.db-shm", "uploads"}
			for _, name := range names {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("old "+name), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(stage, name), []byte("new"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := installRestore(dir, stage, aside, func(from, to string) error {
				if from == filepath.Join(dir, failAt) || (failAt == "new-db" && from == filepath.Join(stage, "chat.db")) {
					return syscall.ENOSPC
				}
				return os.Rename(from, to)
			})
			if !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("unexpected result %v", err)
			}
			for _, name := range names {
				if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != "old "+name {
					t.Fatalf("rollback lost %s", name)
				}
			}
		})
	}
}
