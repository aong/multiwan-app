//go:build windows

package tray

import (
	"testing"
	"unsafe"
)

func TestNotifyIconSizeAndCustomIcon(t *testing.T) {
	sz := unsafe.Sizeof(notifyIconDataW{})
	if sz != 976 {
		t.Fatalf("struct size mismatch: got %d, want 976", sz)
	}
	hIcon := loadCustomTrayIcon()
	if hIcon == 0 {
		t.Fatalf("loadCustomTrayIcon returned 0")
	}
	_, _, _ = procDestroyIcon.Call(hIcon)
}
