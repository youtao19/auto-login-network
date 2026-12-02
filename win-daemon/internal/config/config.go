package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultPortalURL = "http://172.16.8.22/"
	DefaultProbeURL  = "http://connect.rom.miui.com/generate_204"
	DefaultInterval  = 5
	// DefaultISP is the 校园用户 suffix advertised by the 苏州城市学院 portal.
	DefaultISP = "@xyw"
)

// ISPOption is one carrier suffix offered by the campus portal.
type ISPOption struct {
	Label string
	Value string
}

// ISPOptions mirrors the portal's carrier list (carrier='{"yys":...}').
var ISPOptions = []ISPOption{
	{"校园用户 (@xyw)", "@xyw"},
	{"校园电信 (@dx)", "@dx"},
	{"校园联通 (@lt)", "@lt"},
	{"校园其他 (无后缀)", ""},
}

// legacyISP maps suffixes from the pre-calibration defaults onto the campus list.
var legacyISP = map[string]string{
	"@cmcc":    "@xyw",
	"@telecom": "@dx",
	"@unicom":  "@lt",
}

// NormalizeISP maps a stored ISP value onto the campus carrier list.
// It reports whether the stored value was rewritten.
func NormalizeISP(raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if mapped, ok := legacyISP[strings.ToLower(v)]; ok {
		return mapped, true
	}
	for _, opt := range ISPOptions {
		if opt.Value == v {
			return v, false
		}
	}
	if v == "" {
		return "", false
	}
	// Unknown suffix: keep it verbatim so an unusual carrier can still be used.
	return v, false
}

// ISPLabel returns the display label for an ISP suffix.
func ISPLabel(isp string) string {
	for _, opt := range ISPOptions {
		if opt.Value == isp {
			return opt.Label
		}
	}
	if isp == "" {
		return "校园其他 (无后缀)"
	}
	return isp
}

// Config holds user credentials and daemon behavior settings.
type Config struct {
	Username         string `json:"username"`
	Password         string `json:"-"`
	PasswordEnc      string `json:"password_enc,omitempty"`
	PasswordPlain    string `json:"password,omitempty"`
	ISP              string `json:"isp"`
	PortalURL        string `json:"portal_url"`
	ProbeURL         string `json:"probe_url"`
	CheckIntervalSec int    `json:"check_interval_sec"`
	AutoStart        bool   `json:"auto_start"`
}

// Default returns a Config populated with sensible defaults.
func Default() Config {
	return Config{
		ISP:              DefaultISP,
		PortalURL:        DefaultPortalURL,
		ProbeURL:         DefaultProbeURL,
		CheckIntervalSec: DefaultInterval,
	}
}

// AppDir returns the directory for storing configuration, logs, and diagnostics.
func AppDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return "", fmt.Errorf("resolve config directory: %w", err)
		}
		base = filepath.Dir(exe)
	}
	dir := filepath.Join(base, "AutoLoginNetwork")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create config directory: %w", err)
	}
	return dir, nil
}

// FilePath returns the full path to config.json.
func FilePath() (string, error) {
	dir, err := AppDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Normalize fills defaults and clamps out-of-range fields.
func (c *Config) Normalize() {
	c.Username = strings.TrimSpace(c.Username)
	c.ISP, _ = NormalizeISP(c.ISP)
	c.PortalURL = strings.TrimSpace(c.PortalURL)
	if c.PortalURL == "" {
		c.PortalURL = DefaultPortalURL
	} else if !strings.HasPrefix(c.PortalURL, "http://") && !strings.HasPrefix(c.PortalURL, "https://") {
		c.PortalURL = "http://" + c.PortalURL
	}

	c.ProbeURL = strings.TrimSpace(c.ProbeURL)
	if c.ProbeURL == "" {
		c.ProbeURL = DefaultProbeURL
	}

	if c.CheckIntervalSec <= 0 {
		c.CheckIntervalSec = DefaultInterval
	} else if c.CheckIntervalSec < 2 {
		c.CheckIntervalSec = 2
	} else if c.CheckIntervalSec > 300 {
		c.CheckIntervalSec = 300
	}
}

// Validate checks whether the config is valid for saving and login attempts.
func Validate(cfg Config) error {
	cfg.Normalize()
	if cfg.Username == "" {
		return errors.New("账号不能为空")
	}
	if cfg.Password == "" {
		return errors.New("密码不能为空")
	}
	u, err := url.Parse(cfg.PortalURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return errors.New("认证地址格式不正确（例如 http://172.16.8.22/）")
	}
	p, err := url.Parse(cfg.ProbeURL)
	if err != nil || p.Scheme == "" || p.Host == "" {
		return errors.New("探活地址格式不正确")
	}
	return nil
}

// IsConfigured reports whether credentials are present.
func IsConfigured(cfg Config) bool {
	return strings.TrimSpace(cfg.Username) != "" && cfg.Password != ""
}

// Load reads config.json from AppDir, creating defaults if missing.
func Load() (Config, string, error) {
	path, err := FilePath()
	if err != nil {
		return Default(), "", err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Default()
			return cfg, path, nil
		}
		return Default(), path, fmt.Errorf("read config: %w", err)
	}

	cfg := Default()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Default(), path, fmt.Errorf("parse config: %w", err)
	}

	migrated := false
	if cfg.PasswordEnc != "" {
		plain, decErr := UnprotectSecret(cfg.PasswordEnc)
		if decErr != nil {
			return cfg, path, fmt.Errorf("decrypt password: %w", decErr)
		}
		cfg.Password = plain
	} else if cfg.PasswordPlain != "" {
		cfg.Password = cfg.PasswordPlain
		migrated = true
	}
	cfg.PasswordPlain = ""
	if isp, changed := NormalizeISP(cfg.ISP); changed {
		cfg.ISP = isp
		migrated = true
	}
	cfg.Normalize()

	if migrated {
		_ = Save(cfg)
	}
	return cfg, path, nil
}

// Save encrypts the password with DPAPI and writes config.json atomically.
func Save(cfg Config) error {
	path, err := FilePath()
	if err != nil {
		return err
	}

	cfg.Normalize()
	enc, err := ProtectSecret(cfg.Password)
	if err != nil {
		return fmt.Errorf("encrypt password: %w", err)
	}

	diskCfg := cfg
	diskCfg.PasswordEnc = enc
	diskCfg.PasswordPlain = ""

	data, err := json.MarshalIndent(diskCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
