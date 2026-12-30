package config

import (
	"path/filepath"
	"testing"
)

func TestConfigPersistAndReload(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")

	st := Load(p)
	if st.Get().Mode != "smart" {
		t.Fatalf("expected default mode smart, got %s", st.Get().Mode)
	}
	if len(st.Get().BypassDomains) < 20 {
		t.Fatalf("expected curated default bypass domains, got %d", len(st.Get().BypassDomains))
	}

	err := st.Update(func(c *AppConfig) {
		c.Mode = "balance"
		c.ShowVirtual = true
		c.Language = "ja"
		c.Interfaces["Wi-Fi"] = InterfacePref{Enabled: true, Weight: 7}
		c.Interfaces["Wi-Fi 2"] = InterfacePref{Enabled: true, Weight: 5}
		c.BypassDomains = append(c.BypassDomains, "*.example.com", " *.example.com ")
	})
	if err != nil {
		t.Fatalf("save failed: %v", err)
	}

	reloaded := Load(p).Get()
	if reloaded.Mode != "balance" || !reloaded.ShowVirtual || reloaded.Language != "ja" {
		t.Fatalf("unexpected reloaded settings: %+v", reloaded)
	}
	if reloaded.Interfaces["Wi-Fi"].Weight != 7 || reloaded.Interfaces["Wi-Fi 2"].Weight != 5 {
		t.Fatalf("unexpected reloaded interfaces: %+v", reloaded.Interfaces)
	}
	found := 0
	for _, d := range reloaded.BypassDomains {
		if d == "*.example.com" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("expected deduplicated *.example.com once, got %d", found)
	}
}
