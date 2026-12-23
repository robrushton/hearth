package main

import (
	"archive/zip"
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
func (s *server) makeBackup() (backupInfo, error) {
	backupMu.Lock()
	defer backupMu.Unlock()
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

	err := func() error {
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
			rel, _ := filepath.Rel(uploads, p)
			// Images are compressed already; storing them is faster and as small.
			return addFile(zw, p, "uploads/"+filepath.ToSlash(rel), zip.Store)
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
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
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted while we were walking (retention)
		}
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

// restoreBackup replaces the data folder's database and uploads with a
// backup's. What was there is moved aside, not deleted.
func restoreBackup(dataDir, zipPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	hasDB := false
	for _, f := range zr.File {
		if f.Name == "chat.db" {
			hasDB = true
		}
	}
	if !hasDB {
		return errors.New("that zip isn't a Hearth backup (no chat.db inside)")
	}
	aside := filepath.Join(dataDir, "before-restore-"+time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(aside, 0o755); err != nil {
		return err
	}
	for _, n := range []string{"chat.db", "chat.db-wal", "chat.db-shm", "uploads"} {
		if err := os.Rename(filepath.Join(dataDir, n), filepath.Join(aside, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("moving %s aside: %w (is the server still running?)", n, err)
		}
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || (f.Name != "chat.db" && !strings.HasPrefix(f.Name, "uploads/")) {
			continue
		}
		if err := root.MkdirAll(filepath.Dir(f.Name), 0o755); err != nil {
			return err
		}
		if err := extract(root, f); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "uploads"), 0o755); err != nil {
		return err
	}
	log.Printf("Restored %s. The previous database and uploads are in %s", filepath.Base(zipPath), aside)
	return nil
}

func extract(root *os.Root, f *zip.File) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := root.Create(f.Name) // os.Root refuses paths that escape the data folder
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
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
