package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// In "bundled" mode this program runs LiveKit itself, as a child process:
// LiveKit's own port stays private (clients reach it through /livekit on this
// server, over the same HTTPS address), and only its media ports need to be
// reachable from outside.

// liveKitBinary finds livekit-server: the configured path, the copy built
// into this program (release builds), or one next to the program / in PATH.
func liveKitBinary(cfg config) (string, error) {
	if cfg.LiveKit.Binary != "" {
		return cfg.LiveKit.Binary, nil
	}
	if len(bundledLiveKit) > 0 {
		sum := sha256.Sum256(bundledLiveKit)
		dir := filepath.Join(cfg.DataDir, "bin")
		p := filepath.Join(dir, "livekit-server-"+hex.EncodeToString(sum[:6])+exeSuffix())
		if st, err := os.Stat(p); err == nil && st.Size() == int64(len(bundledLiveKit)) {
			return p, nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, bundledLiveKit, 0o755); err != nil {
			return "", err
		}
		return p, os.Rename(tmp, p)
	}
	for _, p := range []string{filepath.Join(homeDir(), "livekit-server"+exeSuffix())} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath("livekit-server"); err == nil {
		return p, nil
	}
	return "", errors.New("livekit-server not found: use a release build of hearth-server, put livekit-server next to it, or set livekit.binary in hearth.json")
}

func exeSuffix() string {
	if isWindows {
		return ".exe"
	}
	return ""
}

func liveKitYAML(lk liveKitConfig, webhookURL string) string {
	return fmt.Sprintf(`# Written by hearth-server on every start; edit hearth.json instead.
port: %d
rtc:
  tcp_port: %d
  udp_port: %d
  use_external_ip: %t
keys:
  %s: %s
webhook:
  api_key: %s
  urls: ['%s']
logging:
  level: warn
`, lk.HTTPPort, lk.RTCTCPPort, lk.RTCUDPPort, lk.NodeIP == "", lk.APIKey, lk.APISecret, lk.APIKey, webhookURL)
}

// startLiveKit runs LiveKit and restarts it if it stops.
func (s *server) startLiveKit() error {
	bin, err := liveKitBinary(s.cfg)
	if err != nil {
		return err
	}
	webhookURL, err := s.startWebhookListener()
	if err != nil {
		return err
	}
	s.hub.callsLive = true
	confPath := filepath.Join(s.cfg.DataDir, "livekit.yaml")
	if err := os.WriteFile(confPath, []byte(liveKitYAML(s.cfg.LiveKit, webhookURL)), 0o600); err != nil {
		return err
	}
	args := []string{"--config", confPath}
	if s.cfg.LiveKit.NodeIP != "" {
		args = append(args, "--node-ip", s.cfg.LiveKit.NodeIP)
	}
	go func() {
		for {
			cmd := exec.Command(bin, args...)
			out := &prefixWriter{prefix: "[livekit] "}
			cmd.Stdout, cmd.Stderr = out, out
			started := time.Now()
			if err := cmd.Start(); err != nil {
				log.Printf("[livekit] could not start: %v", err)
			} else {
				stopWithUs(cmd)
				err = cmd.Wait()
				log.Printf("[livekit] stopped: %v", err)
				s.resetCalls()
			}
			if time.Since(started) < 10*time.Second {
				time.Sleep(5 * time.Second) // don't spin if it fails right away
			}
			log.Printf("[livekit] restarting")
		}
	}()
	return nil
}

// liveKitProxy forwards /livekit/... to the bundled LiveKit (WebSocket
// signalling and its small HTTP API), so clients need only this server's
// address.
func (s *server) liveKitProxy() http.Handler {
	target, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", s.cfg.LiveKit.HTTPPort))
	p := httputil.NewSingleHostReverseProxy(target)
	p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "voice server unavailable", http.StatusBadGateway)
	}
	return http.StripPrefix("/livekit", p)
}

// prefixWriter sends a child's output to our log, a line at a time.
type prefixWriter struct {
	prefix string
	buf    []byte
	quiet  bool // inside a stack trace we hide
}

func (w *prefixWriter) Write(b []byte) (int, error) {
	w.buf = append(w.buf, b...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		// LiveKit can't measure CPU on Windows and says so with an ERROR and a
		// stack trace on every start. It's harmless; hide it.
		if strings.Contains(line, "CPU monitoring unsupported") {
			w.quiet = true
			continue
		}
		if w.quiet {
			if line == "" || line[0] < '0' || line[0] > '9' { // trace lines don't start with a timestamp
				continue
			}
			w.quiet = false
		}
		log.Print(w.prefix + line)
	}
	return len(b), nil
}

var _ io.Writer = (*prefixWriter)(nil)
