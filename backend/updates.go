package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// New versions: when it starts, and once a day after that, the server asks
// GitHub for the newest release. It says so in its log and to administrators
// in the app, who can have it installed (self_update.go).

// Set at build time, like version. Without a repo the server never looks.
var (
	updateRepo = "" // owner/name
	updateAPI  = "https://api.github.com"
)

const updateEvery = 24 * time.Hour

type updateState struct {
	mu     sync.Mutex
	latest string // a version newer than this one, or ""
	can    bool   // it can be installed from the app
}

var (
	versionRE = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)
	repoRE    = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
)

// parseVersion reads "0.2.1" or "v0.2.1"; anything else (dev builds,
// pre-releases) isn't ok.
func parseVersion(s string) (v [3]int, ok bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func (s *server) checksForUpdates() bool {
	_, ok := parseVersion(version)
	return ok && s.cfg.CheckForUpdates && repoRE.MatchString(updateRepo)
}

func (s *server) runUpdateCheck() {
	if !s.checksForUpdates() {
		return
	}
	for {
		if err := s.checkForUpdate(); err != nil {
			log.Printf("updates: couldn't look for a new version: %v", err)
		}
		time.Sleep(updateEvery)
	}
}

func (s *server) checkForUpdate() error {
	latest, err := latestRelease()
	if err != nil {
		return err
	}
	have, _ := parseVersion(version)
	newest := ""
	if newer(latest.v, have) {
		newest = latest.String()
	}
	s.update.mu.Lock()
	changed := s.update.latest != newest
	s.update.latest, s.update.can = newest, canInstall(latest)
	s.update.mu.Unlock()
	if !changed {
		return nil
	}
	if newest != "" {
		log.Printf("\n  *** Hearth %s is out (this is %s). ***\n  Admins can install it in Server settings. By hand: stop the server, copy the data\n  folder somewhere safe, and replace this program with the one from %s\n",
			newest, version, releasePage(newest))
	}
	s.hub.broadcastIf(event{Type: "server_update"}, func(c *client) bool { return s.can(c.user, PermAdmin) })
	return nil
}

type release struct {
	v      [3]int
	sha256 string // of its hearth-server.exe; "" if it has none
}

func (r release) String() string { return fmt.Sprintf("%d.%d.%d", r.v[0], r.v[1], r.v[2]) }

func newer(a, b [3]int) bool { return slices.Compare(a[:], b[:]) > 0 }

func latestRelease() (rel release, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", updateAPI+"/repos/"+updateRepo+"/releases/latest", nil)
	if err != nil {
		return rel, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "hearth-server")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return rel, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return rel, fmt.Errorf("GitHub answered %s", res.Status)
	}
	var out struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"` // "sha256:..."
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return rel, err
	}
	var ok bool
	if rel.v, ok = parseVersion(out.Tag); !ok {
		return rel, fmt.Errorf("the newest release is called %.40q, which isn't a version", out.Tag)
	}
	for _, a := range out.Assets {
		if sum, ok := strings.CutPrefix(a.Digest, "sha256:"); ok && a.Name == serverAsset {
			rel.sha256 = sum
		}
	}
	return rel, nil
}

func releasePage(v string) string {
	return "https://github.com/" + updateRepo + "/releases/tag/v" + v
}

// serverUpdate is what administrators are told about a newer version.
type serverUpdate struct {
	Version string `json:"version"`
	Current string `json:"current"`
	URL     string `json:"url"`
	Install bool   `json:"install"` // it can be installed from the app
}

// updateFor is the newer version to tell user about, or nil.
func (s *server) updateFor(user string) *serverUpdate {
	s.update.mu.Lock()
	v, can := s.update.latest, s.update.can
	s.update.mu.Unlock()
	if v == "" || !s.can(user, PermAdmin) {
		return nil
	}
	return &serverUpdate{Version: v, Current: version, URL: releasePage(v), Install: can}
}
