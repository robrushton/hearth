package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
)

// config is what the server runs with. In production it comes from
// hearth.json next to the executable (written with fresh secrets on first
// run); with HEARTH_DEV=1 it comes from environment variables, as in the
// development setup (separate `livekit-server --dev`, plain HTTP on :8080).
type config struct {
	Dev           bool
	Addr          string
	PublicAddress string // host name or IP people connect to; for the certificate and the startup banner
	TLS           string // "self-signed", "files" or "off"
	TLSCert       string
	TLSKey        string
	DataDir       string
	WebDir        string // serve the web app from this folder instead of the copy built into the program

	LiveKit        liveKitConfig
	LiveKitURL     string // URL clients use to reach LiveKit; "" = through this server at /livekit
	LiveKitKey     string
	LiveKitSecret  string
	LiveKitAPIURL  string // LiveKit HTTP address for server-side calls; derived from LiveKitURL if empty
	MaxUploadBytes int64  // images
	MaxVideoBytes  int64
	RetentionDays  int // unpinned messages older than this are deleted; 0 keeps everything

	BackupEveryHours int    // 0 turns automatic backups off
	BackupKeep       int    // newest backups kept
	BackupCopyDir    string // each backup is copied here too; "" = no copies

	CheckForUpdates bool // ask GitHub for newer versions (released builds only)
}

// fileConfig is the layout of hearth.json.
type fileConfig struct {
	Listen           string        `json:"listen"`
	PublicAddress    string        `json:"publicAddress"`
	TLS              string        `json:"tls"`
	TLSCert          string        `json:"tlsCert"`
	TLSKey           string        `json:"tlsKey"`
	DataDir          string        `json:"dataDir"`
	RetentionDays    int           `json:"retentionDays"`
	MaxUploadMB      int           `json:"maxUploadMB"`
	MaxVideoMB       int           `json:"maxVideoMB"`
	BackupEveryHours int           `json:"backupEveryHours"` // 0 turns automatic backups off
	BackupKeep       int           `json:"backupKeep"`
	BackupCopyDir    string        `json:"backupCopyDir"`
	CheckForUpdates  bool          `json:"checkForUpdates"`
	LiveKit          liveKitConfig `json:"livekit"`
}

type liveKitConfig struct {
	Mode       string `json:"mode"`       // "bundled": this program runs LiveKit; "external": you run it
	URL        string `json:"url"`        // external only: the ws(s):// URL clients connect to
	APIURL     string `json:"apiUrl"`     // external only, optional: http(s):// address for server-side calls
	APIKey     string `json:"apiKey"`     // generated on first run
	APISecret  string `json:"apiSecret"`  // generated on first run
	HTTPPort   int    `json:"httpPort"`   // bundled: LiveKit's own port, reached through /livekit (don't forward it)
	RTCTCPPort int    `json:"rtcTcpPort"` // bundled: voice/video over TCP (forward it)
	RTCUDPPort int    `json:"rtcUdpPort"` // bundled: voice/video over UDP (forward it)
	NodeIP     string `json:"nodeIp"`     // bundled: public IP to advertise; "" finds it automatically
	Binary     string `json:"binary"`     // bundled, optional: use this livekit-server instead of the built-in one
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n >= 0 {
		return n
	}
	return def
}

func defaultFileConfig() fileConfig {
	return fileConfig{
		Listen:           ":8443",
		TLS:              "self-signed",
		DataDir:          "data",
		RetentionDays:    30,
		MaxUploadMB:      10,
		MaxVideoMB:       100,
		BackupEveryHours: 24,
		BackupKeep:       7,
		CheckForUpdates:  true,
		LiveKit: liveKitConfig{
			Mode:       "bundled",
			APIKey:     "hearth" + randomHex(6),
			APISecret:  randomHex(32),
			HTTPPort:   7880,
			RTCTCPPort: 7881,
			RTCUDPPort: 7882,
		},
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func loadConfig() config {
	if os.Getenv("HEARTH_DEV") == "1" {
		return config{
			Dev:              true,
			Addr:             env("ADDR", ":8080"),
			TLS:              "off",
			DataDir:          env("DATA_DIR", "data"),
			WebDir:           env("WEB_DIR", "../web/dist"),
			LiveKit:          liveKitConfig{Mode: "external"},
			LiveKitURL:       env("LIVEKIT_URL", "ws://localhost:7880"),
			LiveKitKey:       env("LIVEKIT_API_KEY", "devkey"),
			LiveKitSecret:    env("LIVEKIT_API_SECRET", "secret"),
			LiveKitAPIURL:    os.Getenv("LIVEKIT_API_URL"),
			MaxUploadBytes:   10 << 20,
			MaxVideoBytes:    int64(envInt("MAX_VIDEO_MB", 100)) << 20,
			RetentionDays:    envInt("RETENTION_DAYS", 30),
			BackupEveryHours: envInt("BACKUP_HOURS", 0),
			BackupKeep:       envInt("BACKUP_KEEP", 7),
			BackupCopyDir:    os.Getenv("BACKUP_COPY_DIR"),
			CheckForUpdates:  true,
		}
	}
	cfg, err := loadFileConfig()
	if err != nil {
		log.Fatal(err)
	}
	return cfg
}

// homeDir is where hearth.json and (by default) the data folder live: next
// to the program, so it can be double-clicked from anywhere.
func homeDir() string {
	if h := os.Getenv("HEARTH_HOME"); h != "" {
		return h
	}
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return filepath.Dir(exe)
}

func loadFileConfig() (config, error) {
	home := homeDir()
	path := filepath.Join(home, "hearth.json")
	fc := defaultFileConfig()
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		out, _ := json.MarshalIndent(fc, "", "  ")
		if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
			return config{}, fmt.Errorf("writing %s: %w", path, err)
		}
		log.Printf("First run: wrote settings to %s", path)
	case err != nil:
		return config{}, err
	default:
		if err := json.Unmarshal(b, &fc); err != nil {
			return config{}, fmt.Errorf("%s: %w", path, err)
		}
	}

	abs := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(home, p)
	}
	lk := fc.LiveKit
	cfg := config{
		Addr:             fc.Listen,
		PublicAddress:    fc.PublicAddress,
		TLS:              fc.TLS,
		TLSCert:          abs(fc.TLSCert),
		TLSKey:           abs(fc.TLSKey),
		DataDir:          abs(fc.DataDir),
		WebDir:           abs(os.Getenv("WEB_DIR")),
		LiveKit:          lk,
		LiveKitKey:       lk.APIKey,
		LiveKitSecret:    lk.APISecret,
		MaxUploadBytes:   int64(fc.MaxUploadMB) << 20,
		MaxVideoBytes:    int64(fc.MaxVideoMB) << 20,
		RetentionDays:    fc.RetentionDays,
		BackupEveryHours: fc.BackupEveryHours,
		BackupKeep:       fc.BackupKeep,
		BackupCopyDir:    abs(fc.BackupCopyDir),
		CheckForUpdates:  fc.CheckForUpdates,
	}
	cfg.LiveKit.Binary = abs(lk.Binary)
	switch lk.Mode {
	case "bundled":
		cfg.LiveKitAPIURL = fmt.Sprintf("http://127.0.0.1:%d", lk.HTTPPort)
	case "external":
		if lk.URL == "" {
			return config{}, errors.New(`hearth.json: livekit.mode "external" needs livekit.url`)
		}
		cfg.LiveKitURL, cfg.LiveKitAPIURL = lk.URL, lk.APIURL
	default:
		return config{}, fmt.Errorf(`hearth.json: livekit.mode must be "bundled" or "external", not %q`, lk.Mode)
	}
	switch cfg.TLS {
	case "self-signed", "off":
	case "files":
		if cfg.TLSCert == "" || cfg.TLSKey == "" {
			return config{}, errors.New(`hearth.json: tls "files" needs tlsCert and tlsKey`)
		}
	default:
		return config{}, fmt.Errorf(`hearth.json: tls must be "self-signed", "files" or "off", not %q`, cfg.TLS)
	}
	if cfg.MaxUploadBytes <= 0 {
		cfg.MaxUploadBytes = 10 << 20
	}
	if cfg.MaxVideoBytes <= 0 {
		cfg.MaxVideoBytes = 100 << 20
	}
	if len(cfg.LiveKitSecret) < 32 {
		return config{}, errors.New("hearth.json: livekit.apiSecret must be at least 32 characters")
	}
	return cfg, nil
}

func (c config) secure() bool { return c.TLS == "self-signed" || c.TLS == "files" }
