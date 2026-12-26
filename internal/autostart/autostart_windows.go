//go:build windows

package autostart

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

const (
	runKeyPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "MultiWANPersonal"
)

func IsEnabled() bool {
	cmd := exec.Command("reg", "query", runKeyPath, "/v", valueName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), strings.ToLower(valueName))
}

func Enable() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	val := fmt.Sprintf(`"%s" --minimized`, exe)
	cmd := exec.Command("reg", "add", runKeyPath, "/v", valueName, "/t", "REG_SZ", "/d", val, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to enable autostart: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func Disable() error {
	cmd := exec.Command("reg", "delete", runKeyPath, "/v", valueName, "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
	return nil
}
