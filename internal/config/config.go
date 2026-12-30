package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type InterfacePref struct {
	Enabled bool `json:"enabled"`
	Weight  int  `json:"weight"`
}

type AppConfig struct {
	Mode          string                   `json:"mode"`
	ShowVirtual   bool                     `json:"showVirtual"`
	Language      string                   `json:"language"`
	Interfaces    map[string]InterfacePref `json:"interfaces"`
	BypassDomains []string                 `json:"bypassDomains"`
}

// DefaultBypassDomains returns a curated list of domains that should always bypass
// the local proxy (Local/LAN, AI/Antigravity/Claude, Microsoft Store/UWP, Thai Banks/SSO, Chat/Meeting).
func DefaultBypassDomains() []string {
	return []string{
		// Local & LAN
		"localhost", "127.*", "10.*", "172.16.*", "192.168.*", "<local>",
		// AI, IDE & Agent Streaming (Antigravity, Claude, ChatGPT, Cursor, Copilot)
		"*.googleapis.com", "*.googleusercontent.com", "accounts.google.com", "*.gstatic.com",
		"*.claude.ai", "*.anthropic.com",
		"*.openai.com", "*.chatgpt.com",
		"*.cursor.sh", "*.cursor.com", "*.githubcopilot.com", "*.perplexity.ai",
		// Microsoft Store, UWP, Windows Update & NCSI
		"*.microsoft.com", "*.s-microsoft.com", "*.windows.com", "*.windows.net",
		"*.windowsupdate.com", "*.live.com", "*.msftconnecttest.com", "*.msftncsi.com",
		"*.xboxlive.com", "*.msedge.net", "*.azureedge.net", "*.trafficmanager.net",
		"*.akadns.net", "*.msecnd.net", "*.sfx.ms", "*.office.com", "*.office365.com",
		// Thai Banks, Payments & SSO Auth
		"*.kasikornbank.com", "*.kbank.com", "*.scb.co.th", "*.bangkokbank.com",
		"*.krungthai.com", "*.krungsri.com", "*.ttbbank.com",
		"*.stripe.com", "*.paypal.com", "*.omise.co",
		"login.microsoftonline.com", "*.auth0.com", "*.okta.com", "*.cloudflare.com",
		// Chat, Meetings & Remote Desktop
		"*.line.me", "*.line-apps.com", "*.discord.com", "*.discordapp.com",
		"*.zoom.us", "*.slack.com", "*.anydesk.com", "*.teamviewer.com",
	}
}

type Store struct {
	mu   sync.Mutex
	path string
	cfg  AppConfig
}

// AppDataDir returns the writable per-user application data directory (%LOCALAPPDATA%\MultiWAN),
// ensuring compatibility with read-only installation directories such as MSIX / Program Files.
func AppDataDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		dir := filepath.Join(base, "MultiWAN")
		_ = os.MkdirAll(dir, 0755)
		return dir
	}
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		dir := filepath.Join(base, "MultiWAN")
		_ = os.MkdirAll(dir, 0755)
		return dir
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Dir(exe)
	}
	return "."
}

func DefaultConfigPath() string {
	target := filepath.Join(AppDataDir(), "config.json")
	// One-time non-destructive migration from legacy portable config.json beside the executable
	if _, err := os.Stat(target); os.IsNotExist(err) {
		if exe, err := os.Executable(); err == nil {
			legacy := filepath.Join(filepath.Dir(exe), "config.json")
			if legacy != target {
				if data, rerr := os.ReadFile(legacy); rerr == nil && len(data) > 0 {
					_ = os.MkdirAll(filepath.Dir(target), 0755)
					_ = os.WriteFile(target, data, 0644)
				}
			}
		}
	}
	return target
}

func Load(path string) *Store {
	s := &Store{
		path: path,
		cfg: AppConfig{
			Mode:          "smart",
			ShowVirtual:   false,
			Interfaces:    make(map[string]InterfacePref),
			BypassDomains: DefaultBypassDomains(),
		},
	}

	data, err := os.ReadFile(path)
	if err == nil {
		var loaded AppConfig
		if json.Unmarshal(data, &loaded) == nil {
			if loaded.Mode != "" {
				s.cfg.Mode = loaded.Mode
			}
			s.cfg.ShowVirtual = loaded.ShowVirtual
			s.cfg.Language = strings.TrimSpace(loaded.Language)
			if loaded.Interfaces != nil {
				s.cfg.Interfaces = loaded.Interfaces
			}
			if len(loaded.BypassDomains) > 0 {
				s.cfg.BypassDomains = CleanDomains(loaded.BypassDomains)
			}
		}
	}
	return s
}

func CleanDomains(in []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(in))
	for _, raw := range in {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		key := strings.ToLower(d)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

func (s *Store) Get() AppConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := AppConfig{
		Mode:          s.cfg.Mode,
		ShowVirtual:   s.cfg.ShowVirtual,
		Language:      s.cfg.Language,
		Interfaces:    make(map[string]InterfacePref, len(s.cfg.Interfaces)),
		BypassDomains: append([]string(nil), s.cfg.BypassDomains...),
	}
	for k, v := range s.cfg.Interfaces {
		cp.Interfaces[k] = v
	}
	return cp
}

func (s *Store) Update(fn func(*AppConfig)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	if s.cfg.Interfaces == nil {
		s.cfg.Interfaces = make(map[string]InterfacePref)
	}
	s.cfg.BypassDomains = CleanDomains(s.cfg.BypassDomains)
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
