package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Installing a new version when an administrator asks for it in the app. The
// new hearth-server.exe is downloaded from the GitHub release, checked against
// the SHA-256 GitHub gives for it and started once to see that it runs; then a
// backup is made, the two programs swap names and the new one takes over. The
// old one stays beside it as <name>.old.exe.

const (
	serverAsset  = "hearth-server.exe"
	maxServerExe = 500 << 20
	afterPIDVar  = "HEARTH_AFTER_PID" // tells the new program which process to wait for
)

var (
	updateSite = "https://github.com" // where release files are downloaded from
	installMu  sync.Mutex             // one install at a time
)

// canInstall: released servers are Windows programs.
func canInstall(rel release) bool { return isWindows && rel.sha256 != "" }

// POST /api/admin/update: install the newest release and restart.
func (s *server) installUpdate(w http.ResponseWriter, r *http.Request, user string) {
	if !s.can(user, PermAdmin) {
		httpErr(w, 403, errForbidden.Error())
		return
	}
	if !s.checksForUpdates() {
		httpErr(w, 409, "this server doesn't look for updates")
		return
	}
	if !installMu.TryLock() {
		httpErr(w, 409, "an update is already being installed")
		return
	}
	defer installMu.Unlock()
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	var v string
	if err == nil {
		v, err = s.prepareUpdate(exe)
	}
	if err == nil {
		err = swapPrograms(exe)
	}
	if err != nil {
		os.Remove(newProgram(exe))
		log.Printf("update: %v", err)
		httpErr(w, 502, "couldn't update: "+err.Error())
		return
	}
	// The new program waits for this one to end before it opens anything.
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), afterPIDVar+"="+strconv.Itoa(os.Getpid()))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		if e := swapBack(exe); e != nil {
			log.Printf("update: putting the old program back: %v", e)
		}
		log.Printf("update: starting the new version: %v", err)
		httpErr(w, 500, "couldn't start the new version: "+err.Error())
		return
	}
	log.Printf("update: %s installed Hearth %s; restarting", s.nameOf(user), v)
	writeJSON(w, 200, map[string]string{"version": v})
	go func() {
		time.Sleep(500 * time.Millisecond) // let the answer out
		s.db.Close()
		os.Exit(0) // takes LiveKit with it
	}()
}

// prepareUpdate downloads and checks the newest release's program, and makes a
// backup. Nothing has changed yet when it fails.
func (s *server) prepareUpdate(exe string) (string, error) {
	rel, err := latestRelease()
	if err != nil {
		return "", err
	}
	have, _ := parseVersion(version)
	if !newer(rel.v, have) {
		return "", errors.New("this is already the newest version")
	}
	if !canInstall(rel) {
		return "", errors.New("this release can't be installed from here")
	}
	v := rel.String()
	log.Printf("update: downloading Hearth %s", v)
	if err := downloadProgram(fmt.Sprintf("%s/%s/releases/download/v%s/%s", updateSite, updateRepo, v, serverAsset), newProgram(exe), rel.sha256); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, newProgram(exe), "--version").Output()
	if err != nil {
		return "", fmt.Errorf("the new version doesn't run here: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != v {
		return "", fmt.Errorf("the download says it is %.40q, not %s", got, v)
	}
	b, err := s.makeBackup()
	if err != nil {
		return "", fmt.Errorf("making a backup first: %w", err)
	}
	log.Printf("update: made %s first", b.Name)
	return v, nil
}

func downloadProgram(url, to, wantSHA string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "hearth-server")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("downloading: %s", res.Status)
	}
	f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(res.Body, maxServerExe+1))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("downloading: %w", err)
	}
	if n > maxServerExe {
		return errors.New("the download is too big")
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSHA) {
		return errors.New("the download doesn't match its checksum")
	}
	return nil
}

func newProgram(exe string) string { return strings.TrimSuffix(exe, ".exe") + ".new" + exeSuffix() }
func oldProgram(exe string) string { return strings.TrimSuffix(exe, ".exe") + ".old" + exeSuffix() }

// swapPrograms puts the new program in exe's place. Windows lets a running
// program be renamed, just not overwritten.
func swapPrograms(exe string) error {
	if err := renameRetry(exe, oldProgram(exe)); err != nil {
		return err
	}
	if err := renameRetry(newProgram(exe), exe); err != nil {
		if e := renameRetry(oldProgram(exe), exe); e != nil {
			return fmt.Errorf("%w; and the old program is now called %s: %v", err, filepath.Base(oldProgram(exe)), e)
		}
		return err
	}
	return nil
}

func swapBack(exe string) error {
	os.Remove(exe)
	return renameRetry(oldProgram(exe), exe)
}

// renameRetry: virus scanners hold new programs open for a moment.
func renameRetry(from, to string) (err error) {
	for range 20 {
		if err = os.Rename(from, to); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// waitForOldProgram: after an update, wait until the program we replaced has
// ended, so its ports and the database are free.
func waitForOldProgram() {
	pid, err := strconv.Atoi(os.Getenv(afterPIDVar))
	os.Unsetenv(afterPIDVar)
	if err == nil && pid > 0 {
		waitForExit(pid, 30*time.Second)
	}
}
