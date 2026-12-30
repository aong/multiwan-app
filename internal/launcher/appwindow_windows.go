//go:build windows

package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"multiwan/internal/config"
)

func dataDir() string {
	return config.AppDataDir()
}

func findExecutable(candidates []string) string {
	for _, p := range candidates {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func findEdge() string {
	pf := os.Getenv("ProgramFiles")
	pf86 := os.Getenv("ProgramFiles(x86)")
	local := os.Getenv("LOCALAPPDATA")
	return findExecutable([]string{
		filepath.Join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
		filepath.Join(local, "Microsoft", "Edge", "Application", "msedge.exe"),
	})
}

func findChrome() string {
	pf := os.Getenv("ProgramFiles")
	pf86 := os.Getenv("ProgramFiles(x86)")
	local := os.Getenv("LOCALAPPDATA")
	return findExecutable([]string{
		filepath.Join(pf, "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(local, "Google", "Chrome", "Application", "chrome.exe"),
	})
}

// OpenAppWindow opens (or reveals) the MultiWAN dashboard in a Native Win32 Frameless WebView2 window,
// falling back to Edge/Chrome App Mode only if WebView2 runtime is unavailable.
func OpenAppWindow(url string) error {
	if ShowNativeWindow(url) {
		return nil
	}

	profileDir := filepath.Join(dataDir(), "ui-window-profile")
	args := []string{
		"--app=" + url,
		"--window-size=1100,800",
		"--user-data-dir=" + profileDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-features=msEdgeSidebarV2",
	}

	if edge := findEdge(); edge != "" {
		cmd := exec.Command(edge, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Start()
	}
	if chrome := findChrome(); chrome != "" {
		cmd := exec.Command(chrome, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Start()
	}

	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	return cmd.Start()
}

// LaunchDualWANChrome opens a dedicated browser window routed through proxyAddr
// WITHOUT touching Windows System Proxy (100% isolated from Antigravity, Store, Claude, etc.).
func LaunchDualWANChrome(proxyAddr string, bypassDomains []string) (string, error) {
	browser := findChrome()
	browserName := "Google Chrome"
	if browser == "" {
		browser = findEdge()
		browserName = "Microsoft Edge"
	}
	if browser == "" {
		return "", fmt.Errorf("ไม่พบ Google Chrome หรือ Microsoft Edge ในเครื่อง")
	}

	profileDir := filepath.Join(dataDir(), "chrome-dualwan-profile")
	bypassStr := strings.Join(bypassDomains, ";")
	args := []string{
		"--user-data-dir=" + profileDir,
		"--proxy-server=http://" + proxyAddr,
		"--proxy-bypass-list=" + bypassStr,
		"--no-first-run",
		"--no-default-browser-check",
		"https://fast.com",
	}
	cmd := exec.Command(browser, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	return browserName, nil
}

// LaunchDualWANEdge opens a dedicated Microsoft Edge window routed through proxyAddr
// WITHOUT touching Windows System Proxy.
func LaunchDualWANEdge(proxyAddr string, bypassDomains []string) (string, error) {
	edge := findEdge()
	if edge == "" {
		return "", fmt.Errorf("ไม่พบ Microsoft Edge ในเครื่อง")
	}

	profileDir := filepath.Join(dataDir(), "edge-dualwan-profile")
	bypassStr := strings.Join(bypassDomains, ";")
	args := []string{
		"--user-data-dir=" + profileDir,
		"--proxy-server=http://" + proxyAddr,
		"--proxy-bypass-list=" + bypassStr,
		"--no-first-run",
		"--no-default-browser-check",
		"https://fast.com",
	}
	cmd := exec.Command(edge, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	return "Microsoft Edge", nil
}
