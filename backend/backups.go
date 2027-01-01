package main

import (
	"archive/zip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Backups: a zip of the database (a consistent snapshot) and the uploads
// folder, made on a timer and on demand, in <data>/backups. The newest
// BackupKeep are kept. With BackupCopyDir set (another drive, a synced folder)
// each is copied there too. `hearth-server --restore <zip>` puts one back.

var backupName = regexp.MustCompile(`^hearth-backup-\d{8}-\d{6}\.zip$`)

type backupInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Created int64  `json:"created"` // unix millis
}

var backupMu sync.Mutex // one backup at a time

func (s *server) backupDir() string { return filepath.Join(s.cfg.DataDir, "backups") }

// makeBackup writes a new backup and prunes old ones.
func (s *server) makeBackup() (info backupInfo, resultErr error) {
	backupMu.Lock()
	defer backupMu.Unlock()
	defer func() {
		message := ""
		if resultErr != nil {
			message = resultErr.Error()
		}
		s.lastBackupError.Store(message)
	}()
	dir := s.backupDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return backupInfo{}, err
	}
	now := time.Now()
	name := "hearth-backup-" + now.Format("20060102-150405") + ".zip"
	final := filepath.Join(dir, name)
	tmp := final + ".partial"

	// A consistent copy of the database while the server keeps running.
	snap := filepath.Join(dir, "snapshot.db.partial")
	os.Remove(snap)
	if _, err := s.db.Exec(`VACUUM INTO ?`, snap); err != nil {
		return backupInfo{}, fmt.Errorf("database snapshot: %w", err)
	}
	defer os.Remove(snap)

	required, err := snapshotUploads(snap)
	if err != nil {
		return backupInfo{}, fmt.Errorf("checking snapshot: %w", err)
	}
	err = func() error {
		f, err := os.Create(tmp)
		if err != nil {
			return err
		}
		defer f.Close()
		zw := zip.NewWriter(f)
		if err := addFile(zw, snap, "chat.db", zip.Deflate); err != nil {
			return err
		}
		uploads := filepath.Join(s.cfg.DataDir, "uploads")
		err = filepath.WalkDir(uploads, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if !d.Type().IsRegular() || strings.HasSuffix(d.Name(), ".partial") {
				return nil
			}
			rel, err := filepath.Rel(uploads, p)
			if err != nil {
				return err
			}
			if err := addFile(zw, p, "uploads/"+filepath.ToSlash(rel), zip.Store); err != nil {
				return err
			}
			delete(required, rel)
			return nil
		})
		if err != nil {
			return err
		}
		for name := range required {
			return fmt.Errorf("snapshot needs missing upload %s", name)
		}
		if err := zw.Close(); err != nil {
			return err
		}
		return f.Sync()
	}()
	if err != nil {
		os.Remove(tmp)
		return backupInfo{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return backupInfo{}, err
	}
	s.pruneBackups()
	s.copyBackups()
	st, err := os.Stat(final)
	if err != nil {
		return backupInfo{}, err
	}
	return backupInfo{Name: name, Size: st.Size(), Created: now.UnixMilli()}, nil
}

func addFile(zw *zip.Writer, path, name string, method uint16) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	h, err := zip.FileInfoHeader(st)
	if err != nil {
		return err
	}
	h.Name, h.Method = name, method
	w, err := zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, src)
	return err
}

// listBackups returns backups newest first.
func (s *server) listBackups() []backupInfo { return backupsIn(s.backupDir()) }

func backupsIn(dir string) []backupInfo {
	entries, _ := os.ReadDir(dir)
	var out []backupInfo
	for _, e := range entries {
		if e.IsDir() || !backupName.MatchString(e.Name()) {
			continue
		}
		st, err := e.Info()
		if err != nil {
			continue
		}
		t, _ := time.ParseInLocation("20060102-150405", strings.TrimSuffix(strings.TrimPrefix(e.Name(), "hearth-backup-"), ".zip"), time.Local)
		out = append(out, backupInfo{Name: e.Name(), Size: st.Size(), Created: t.UnixMilli()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

func (s *server) pruneBackups() { s.pruneIn(s.backupDir()) }

var (
	copyMu  sync.Mutex
	copyErr atomic.Value // string: why the last copying failed, or ""
)

// copyBackups copies the backups BackupCopyDir doesn't have yet, so one made
// while its drive was away gets there later.
func (s *server) copyBackups() {
	to := s.cfg.BackupCopyDir
	if to == "" || filepath.Clean(to) == filepath.Clean(s.backupDir()) {
		return
	}
	copyMu.Lock()
	defer copyMu.Unlock()
	err := os.MkdirAll(to, 0o755)
	if err == nil {
		have := map[string]bool{}
		for _, b := range backupsIn(to) {
			have[b.Name] = true
		}
		for _, b := range s.listBackups() {
			if have[b.Name] {
				continue
			}
			if e := copyFile(filepath.Join(s.backupDir(), b.Name), filepath.Join(to, b.Name)); e != nil && !errors.Is(e, fs.ErrNotExist) {
				err = e
				break
			}
		}
	}
	was, _ := copyErr.Load().(string)
	if err != nil {
		if was == "" {
			log.Printf("backup: copying to %s: %v", to, err)
		}
		copyErr.Store(err.Error())
		return
	}
	copyErr.Store("")
	s.pruneIn(to)
}

func copyFile(from, to string) error {
	src, err := os.Open(from)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := to + ".partial"
	dst, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (s *server) pruneIn(dir string) {
	keep := s.cfg.BackupKeep
	if keep < 1 {
		keep = 1
	}
	for i, b := range backupsIn(dir) {
		if i >= keep {
			if err := os.Remove(filepath.Join(dir, b.Name)); err != nil {
				log.Printf("backup: removing %s: %v", b.Name, err)
			}
		}
	}
}

// runBackups makes a backup every BackupEveryHours, counting from the newest
// one, so restarts don't cause extra backups. With none yet, the first comes
// a minute after startup.
func (s *server) runBackups() {
	if s.cfg.BackupEveryHours <= 0 {
		log.Printf("backups: off")
		return
	}
	for {
		s.copyBackups()
		if wait := time.Until(time.UnixMilli(s.nextBackup())); wait > 0 {
			time.Sleep(min(wait, time.Hour)) // re-check hourly (clock changes, manual backups)
			continue
		}
		if b, err := s.makeBackup(); err != nil {
			log.Printf("backup failed: %v", err)
			time.Sleep(time.Hour)
		} else {
			log.Printf("backup: wrote %s (%s)", b.Name, humanBytes(b.Size))
		}
	}
}

// nextBackup is when the next automatic backup is due (unix millis; 0 when off).
func (s *server) nextBackup() int64 {
	if s.cfg.BackupEveryHours <= 0 {
		return 0
	}
	bs := s.listBackups()
	if len(bs) == 0 {
		return startedAt.Add(time.Minute).UnixMilli()
	}
	return time.UnixMilli(bs[0].Created).Add(time.Duration(s.cfg.BackupEveryHours) * time.Hour).UnixMilli()
}

// POST /api/admin/backups: back up now.
func (s *server) backupNow(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	b, err := s.makeBackup()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	log.Printf("backup: %s made %s (%s)", user, b.Name, humanBytes(b.Size))
	writeJSON(w, 201, b)
}

// GET /api/admin/backups/{name}: download one.
func (s *server) downloadBackup(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	name := r.PathValue("name")
	if !backupName.MatchString(name) {
		httpErr(w, 404, "no such backup")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, filepath.Join(s.backupDir(), name))
}

// Inspect the exact database in a backup, without running migrations or
// modifying it. The file list is also used to catch retention racing a backup.
func snapshotUploads(path string) (map[string]bool, error) {
	db, err := sql.Open("sqlite", path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var check string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return nil, err
	}
	if check != "ok" {
		return nil, fmt.Errorf("SQLite check: %s", check)
	}
	rows, err := db.Query(uploadReferences)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	required := make(map[string]bool)
	for rows.Next() {
		var url string
		if err := rows.Scan(&url); err != nil {
			return nil, err
		}
		name, ok := cutUpload(url)
		if !ok || !filepath.IsLocal(name) || filepath.Base(name) != name {
			return nil, errors.New("invalid upload reference")
		}
		required[name] = true
	}
	return required, rows.Err()
}

// Stage on the same volume. CRC, disk, schema and missing upload errors
// must all be discovered before moving even one live file.
func restoreBackup(dataDir, zipPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dataDir, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := stageBackup(stage, zr.File); err != nil {
		return fmt.Errorf("checking backup: %w", err)
	}
	aside, err := os.MkdirTemp(dataDir, "before-restore-"+time.Now().Format("20060102-150405")+"-")
	if err != nil {
		return err
	}
	if err := installRestore(dataDir, stage, aside, os.Rename); err != nil {
		return err
	}
	log.Printf("Restored %s. The previous database and uploads are in %s", filepath.Base(zipPath), aside)
	return nil
}

func stageBackup(stage string, files []*zip.File) error {
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir("uploads", 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if f.FileInfo().IsDir() || (f.Name != "chat.db" && !strings.HasPrefix(f.Name, "uploads/")) {
			continue
		}
		if !fs.ValidPath(f.Name) || strings.Contains(f.Name, "\\") {
			return errors.New("invalid backup path")
		}
		if err := root.MkdirAll(filepath.Dir(f.Name), 0o755); err != nil {
			return err
		}
		if err := extract(root, f); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if _, err := root.Stat("chat.db"); err != nil {
		return errors.New("no chat.db in backup")
	}
	required, err := snapshotUploads(filepath.Join(stage, "chat.db"))
	if err != nil {
		return err
	}
	for name := range required {
		if st, err := root.Stat(filepath.Join("uploads", name)); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("missing upload %s", name)
		}
	}
	// Cookies that were revoked after this snapshot must not become valid
	// again. Only change the staged database, never the original or archive.
	db, err := sql.Open("sqlite", filepath.Join(stage, "chat.db"))
	if err != nil {
		return err
	}
	if _, err := db.Exec("DELETE FROM sessions"); err != nil {
		db.Close()
		return err
	}
	return db.Close()
}

func installRestore(dataDir, stage, aside string, rename func(string, string) error) (err error) {
	type move struct{ from, to string }
	var done []move
	defer func() {
		if err == nil {
			return
		}
		for i := len(done) - 1; i >= 0; i-- {
			m := done[i]
			if undo := rename(m.to, m.from); undo != nil {
				err = errors.Join(err, fmt.Errorf("rollback failed, keep server stopped and check %s: %w", aside, undo))
			}
		}
	}()
	for _, name := range []string{"chat.db", "chat.db-wal", "chat.db-shm", "uploads"} {
		m := move{filepath.Join(dataDir, name), filepath.Join(aside, name)}
		if err := rename(m.from, m.to); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("moving %s aside (is the server stopped?): %w", name, err)
		}
		done = append(done, m)
	}
	for _, name := range []string{"uploads", "chat.db"} {
		m := move{filepath.Join(stage, name), filepath.Join(dataDir, name)}
		if err := rename(m.from, m.to); err != nil {
			return fmt.Errorf("installing %s: %w", name, err)
		}
		done = append(done, m)
	}
	return nil
}

func extract(root *os.Root, f *zip.File) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.OpenFile(f.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // os.Root refuses paths that escape the data folder
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
