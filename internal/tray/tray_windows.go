//go:build windows

package tray

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"multiwan/internal/ui"
)

const (
	wmUser          = 0x0400
	wmTrayCallback  = wmUser + 1
	wmDestroy       = 0x0002
	wmCommand       = 0x0111
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	idOpenUI     = 1001
	idOpenChrome = 1002
	idOpenEdge   = 1004
	idQuit       = 1003

	idiApplication = 32512
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procLoadIconW                = user32.NewProc("LoadIconW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procCreatePopupMenu      = user32.NewProc("CreatePopupMenu")
	procAppendMenuW          = user32.NewProc("AppendMenuW")
	procTrackPopupMenu       = user32.NewProc("TrackPopupMenu")
	procDestroyMenu          = user32.NewProc("DestroyMenu")
	procGetCursorPos         = user32.NewProc("GetCursorPos")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procRegisterWindowMsgW   = user32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW     = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

type Callbacks struct {
	OnOpenUI     func()
	OnOpenChrome func()
	OnOpenEdge   func()
	OnQuit       func()
}

type Tray struct {
	hwnd           uintptr
	hIcon          uintptr
	nid            notifyIconDataW
	cb             Callbacks
	taskbarCreated uint32
}

var activeTray *Tray

func loadCustomTrayIcon() uintptr {
	pngBytes := ui.TrayIconPNG
	if len(pngBytes) > 0 {
		// Windows Vista+ natively supports PNG bytes in CreateIconFromResourceEx (ver=0x00030000)
		hIcon, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&pngBytes[0])),
			uintptr(len(pngBytes)),
			1,          // TRUE = icon
			0x00030000, // version
			32, 32,     // desired width, height
			0,          // LR_DEFAULTCOLOR
		)
		if hIcon != 0 {
			return hIcon
		}
	}
	icon, _, _ := procLoadIconW.Call(0, uintptr(idiApplication))
	return icon
}

// Start runs the native Windows System Tray icon loop on a dedicated OS thread.
func Start(cb Callbacks) *Tray {
	t := &Tray{cb: cb}
	activeTray = t
	ready := make(chan struct{})

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		className, _ := syscall.UTF16PtrFromString("MultiWANTrayWindowClass")
		tbMsgName, _ := syscall.UTF16PtrFromString("TaskbarCreated")
		tbMsg, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(tbMsgName)))
		t.taskbarCreated = uint32(tbMsg)

		icon := loadCustomTrayIcon()
		t.hIcon = icon

		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(wndProc),
			hInstance:     hInst,
			hIcon:         icon,
			lpszClassName: className,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		hwnd, _, _ := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(className)),
			0, 0, 0, 0, 0,
			0, 0, hInst, 0,
		)
		t.hwnd = hwnd

		t.nid = notifyIconDataW{
			cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			hWnd:             hwnd,
			uID:              1,
			uFlags:           nifMessage | nifIcon | nifTip,
			uCallbackMessage: wmTrayCallback,
			hIcon:            icon,
		}
		tipUTF16, _ := syscall.UTF16FromString("MultiWAN Personal (Dual Wi-Fi) — คลิกเปิดหน้าต่าง")
		copy(t.nid.szTip[:], tipUTF16)

		// Retry Shell_NotifyIconW in case Explorer shell is still initializing at Windows boot
		for attempt := 0; attempt < 5; attempt++ {
			ret, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&t.nid)))
			if ret != 0 {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		close(ready)

		var m msg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&t.nid)))
		if t.hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(t.hIcon)
			t.hIcon = 0
		}
	}()

	<-ready
	return t
}

func (t *Tray) Stop() {
	if t != nil && t.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(t.hwnd, wmDestroy, 0, 0)
	}
}

func showMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	itemOpen, _ := syscall.UTF16PtrFromString("เปิดหน้าต่าง MultiWAN")
	itemChrome, _ := syscall.UTF16PtrFromString("เปิด Chrome โหมด 2 เน็ต (ปลอดภัย)")
	itemEdge, _ := syscall.UTF16PtrFromString("เปิด Edge โหมด 2 เน็ต (ปลอดภัย)")
	itemQuit, _ := syscall.UTF16PtrFromString("ปิดแอป & คืนค่าเน็ต Windows")

	_, _, _ = procAppendMenuW.Call(menu, mfString, idOpenUI, uintptr(unsafe.Pointer(itemOpen)))
	_, _, _ = procAppendMenuW.Call(menu, mfString, idOpenChrome, uintptr(unsafe.Pointer(itemChrome)))
	_, _, _ = procAppendMenuW.Call(menu, mfString, idOpenEdge, uintptr(unsafe.Pointer(itemEdge)))
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menu, mfString, idQuit, uintptr(unsafe.Pointer(itemQuit)))

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
}

func wndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	if activeTray != nil && activeTray.taskbarCreated != 0 && message == activeTray.taskbarCreated {
		_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&activeTray.nid)))
		return 0
	}
	switch message {
	case wmTrayCallback:
		switch uint32(lParam) {
		case wmLButtonUp, wmLButtonDblClk:
			if activeTray != nil && activeTray.cb.OnOpenUI != nil {
				go activeTray.cb.OnOpenUI()
			}
		case wmRButtonUp:
			showMenu(hwnd)
		}
		return 0
	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		if activeTray != nil {
			switch cmdID {
			case idOpenUI:
				if activeTray.cb.OnOpenUI != nil {
					go activeTray.cb.OnOpenUI()
				}
			case idOpenChrome:
				if activeTray.cb.OnOpenChrome != nil {
					go activeTray.cb.OnOpenChrome()
				}
			case idOpenEdge:
				if activeTray.cb.OnOpenEdge != nil {
					go activeTray.cb.OnOpenEdge()
				}
			case idQuit:
				if activeTray.cb.OnQuit != nil {
					go activeTray.cb.OnQuit()
				}
			}
		}
		return 0
	case wmDestroy:
		_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&activeTray.nid)))
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}
