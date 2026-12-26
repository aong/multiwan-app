//go:build windows

package sysproxy

import (
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

const (
	regPath                   = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	internetOptionSettingsChg = 39
	internetOptionRefresh     = 37
)

var (
	wininet                  = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOptionW   = wininet.NewProc("InternetSetOptionW")
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleCtrlHandle = kernel32.NewProc("SetConsoleCtrlHandler")
	mu                       sync.Mutex
	managedEnabled           bool
	originalSaved            bool
	originalProxyEnable      string
	originalProxyServer      string
	originalProxyOverride    string
)

// RegisterConsoleCleanup hooks Windows CTRL_CLOSE_EVENT / LOGOFF / SHUTDOWN
// so clicking the 'X' button on the console window still disables System Proxy cleanly.
func RegisterConsoleCleanup() {
	cb := syscall.NewCallback(func(ctrlType uint32) uintptr {
		// 0=CTRL_C, 1=CTRL_BREAK, 2=CTRL_CLOSE, 5=CTRL_LOGOFF, 6=CTRL_SHUTDOWN
		if ctrlType == 2 || ctrlType == 5 || ctrlType == 6 {
			Cleanup()
		}
		return 0 // allow default handler / Go signal handler to continue
	})
	_, _, _ = procSetConsoleCtrlHandle.Call(cb, 1)
}

func notifyWinInet() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChg, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}

func regQuery(valueName string) (string, bool) {
	cmd := exec.Command("reg", "query", regPath, "/v", valueName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), strings.ToLower(valueName)) {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				return strings.Join(fields[2:], " "), true
			}
		}
	}
	return "", false
}

func regSet(valueName, regType, data string) error {
	cmd := exec.Command("reg", "add", regPath, "/v", valueName, "/t", regType, "/d", data, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("reg add %s failed: %w (%s)", valueName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Enable turns on Windows System Proxy pointing to proxyAddr (e.g. "127.0.0.1:8888")
// using the provided bypassDomains list.
func Enable(proxyAddr string, bypassDomains []string) error {
	mu.Lock()
	defer mu.Unlock()

	if !originalSaved {
		if v, ok := regQuery("ProxyEnable"); ok {
			originalProxyEnable = v
		} else {
			originalProxyEnable = "0x0"
		}
		if v, ok := regQuery("ProxyServer"); ok {
			originalProxyServer = v
		}
		if v, ok := regQuery("ProxyOverride"); ok {
			originalProxyOverride = v
		}
		originalSaved = true
	}

	if err := regSet("ProxyServer", "REG_SZ", proxyAddr); err != nil {
		return err
	}
	bypass := strings.Join(bypassDomains, ";")
	if bypass == "" {
		bypass = "localhost;127.*;<local>"
	}
	if err := regSet("ProxyOverride", "REG_SZ", bypass); err != nil {
		return err
	}
	if err := regSet("ProxyEnable", "REG_DWORD", "1"); err != nil {
		return err
	}

	notifyWinInet()
	managedEnabled = true
	return nil
}

// UpdateBypass updates ProxyOverride in-place if System Proxy is currently enabled.
func UpdateBypass(bypassDomains []string) error {
	mu.Lock()
	defer mu.Unlock()
	if !managedEnabled {
		return nil
	}
	bypass := strings.Join(bypassDomains, ";")
	if bypass == "" {
		bypass = "localhost;127.*;<local>"
	}
	if err := regSet("ProxyOverride", "REG_SZ", bypass); err != nil {
		return err
	}
	notifyWinInet()
	return nil
}

// Disable turns off Windows System Proxy and restores previous settings if saved.
func Disable() error {
	mu.Lock()
	defer mu.Unlock()

	if err := regSet("ProxyEnable", "REG_DWORD", "0"); err != nil {
		return err
	}
	if originalSaved && originalProxyServer != "" && !strings.Contains(originalProxyServer, "127.0.0.1:8888") {
		_ = regSet("ProxyServer", "REG_SZ", originalProxyServer)
	}
	if originalSaved && originalProxyOverride != "" {
		_ = regSet("ProxyOverride", "REG_SZ", originalProxyOverride)
	}
	notifyWinInet()
	managedEnabled = false
	return nil
}

// IsEnabled returns whether we currently enabled the system proxy.
func IsEnabled() bool {
	mu.Lock()
	defer mu.Unlock()
	return managedEnabled
}

// Cleanup ensures the system proxy is disabled on graceful app exit.
func Cleanup() {
	if IsEnabled() {
		_ = Disable()
	}
}
