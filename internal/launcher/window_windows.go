//go:build windows

package launcher

import (
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
	"multiwan/internal/ui"
)

const (
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsThickFrame  = 0x00040000
	wsMinimizeBox = 0x00020000
	wsMaximizeBox = 0x00010000

	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020

	swHide     = 0
	swShow     = 5
	swMinimize = 6
	swMaximize = 3
	swRestore  = 9

	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1

	dwmwaWindowCornerPreference = 33
	dwmwcpRound                 = 2
	dwmwaBorderColor            = 34
)

var (
	user32Win = syscall.NewLazyDLL("user32.dll")
	dwmapiWin = syscall.NewLazyDLL("dwmapi.dll")

	procIsWindow                 = user32Win.NewProc("IsWindow")
	procGetWindowLongPtrW        = user32Win.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW        = user32Win.NewProc("SetWindowLongPtrW")
	procSetWindowPos             = user32Win.NewProc("SetWindowPos")
	procShowWindow               = user32Win.NewProc("ShowWindow")
	procIsZoomed                 = user32Win.NewProc("IsZoomed")
	procGetWindowRect            = user32Win.NewProc("GetWindowRect")
	procGetCursorPosWin          = user32Win.NewProc("GetCursorPos")
	procSetForegroundWin         = user32Win.NewProc("SetForegroundWindow")
	procSendMessageWinW          = user32Win.NewProc("SendMessageW")
	procCreateIconFromResourceEx = user32Win.NewProc("CreateIconFromResourceEx")
	procDestroyIconWin           = user32Win.NewProc("DestroyIcon")
	procDwmSetWindowAttr         = dwmapiWin.NewProc("DwmSetWindowAttribute")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winPoint struct {
	X int32
	Y int32
}

var (
	uiWinMu      sync.Mutex
	uiWV         webview2.WebView
	uiWinHWND    uintptr
	uiWinURL     string
	uiWinIcon    uintptr
	dragStartWin winPoint
	dragStartCur winPoint
	dragActive   bool
)

func applyWindowIcon(hwnd uintptr) {
	pngBytes := ui.TrayIconPNG
	if len(pngBytes) == 0 {
		return
	}
	hIcon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&pngBytes[0])),
		uintptr(len(pngBytes)),
		1,
		0x00030000,
		32, 32,
		0,
	)
	if hIcon != 0 {
		uiWinIcon = hIcon
		_, _, _ = procSendMessageWinW.Call(hwnd, wmSetIcon, iconBig, hIcon)
		_, _, _ = procSendMessageWinW.Call(hwnd, wmSetIcon, iconSmall, hIcon)
	}
}

func applyFramelessToHWND(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	idx := ^uintptr(15) // GWL_STYLE (-16)
	style, _, _ := procGetWindowLongPtrW.Call(hwnd, idx)
	if style != 0 {
		newStyle := (style &^ (wsCaption | wsSysMenu)) | wsThickFrame | wsMinimizeBox | wsMaximizeBox
		if newStyle != style {
			_, _, _ = procSetWindowLongPtrW.Call(hwnd, idx, newStyle)
		}
	}

	// Windows 11 rounded corners + subtle dark border (BGR: #1e2d4a -> 0x004a2d1e)
	cornerPref := uint32(dwmwcpRound)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))
	borderColor := uint32(0x004a2d1e)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderColor)), unsafe.Sizeof(borderColor))

	_, _, _ = procSetWindowPos.Call(
		hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged,
	)
}

// ShowNativeWindow creates (on first call) or reveals the Native Win32 Frameless WebView2 window.
// Returns false if WebView2 runtime is unavailable so caller can fallback to Edge/Chrome app mode.
func ShowNativeWindow(url string) bool {
	uiWinMu.Lock()
	if uiWV != nil && uiWinHWND != 0 {
		ok, _, _ := procIsWindow.Call(uiWinHWND)
		if ok != 0 {
			wv := uiWV
			hwnd := uiWinHWND
			uiWinMu.Unlock()
			wv.Dispatch(func() {
				_, _, _ = procShowWindow.Call(hwnd, swShow)
				_, _, _ = procShowWindow.Call(hwnd, swRestore)
				_, _, _ = procSetForegroundWin.Call(hwnd)
			})
			return true
		}
		uiWV = nil
		uiWinHWND = 0
	}
	uiWinURL = url
	uiWinMu.Unlock()

	readyCh := make(chan bool, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		dataPath := filepath.Join(dataDir(), "webview2-data")
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			Debug:     false,
			AutoFocus: true,
			DataPath:  dataPath,
			WindowOptions: webview2.WindowOptions{
				Title:  "MultiWAN Personal",
				Width:  1120,
				Height: 800,
				Center: true,
			},
		})
		if w == nil {
			readyCh <- false
			return
		}

		hwnd := uintptr(w.Window())
		applyWindowIcon(hwnd)
		applyFramelessToHWND(hwnd)
		// Trigger WM_SIZE after stripping WS_CAPTION so WebView2 fills the entire frameless client area
		w.SetSize(1120, 800, webview2.HintNone)
		w.Navigate(url)

		uiWinMu.Lock()
		uiWV = w
		uiWinHWND = hwnd
		uiWinMu.Unlock()

		readyCh <- true

		w.Run()
		w.Destroy()

		uiWinMu.Lock()
		if uiWV == w {
			uiWV = nil
			uiWinHWND = 0
		}
		if uiWinIcon != 0 {
			_, _, _ = procDestroyIconWin.Call(uiWinIcon)
			uiWinIcon = 0
		}
		uiWinMu.Unlock()
	}()

	return <-readyCh
}

// ShutdownUIWindow cleanly terminates the native WebView2 window loop on application exit.
func ShutdownUIWindow() {
	uiWinMu.Lock()
	wv := uiWV
	uiWinMu.Unlock()
	if wv != nil {
		wv.Terminate()
	}
}

func currentHWND() uintptr {
	uiWinMu.Lock()
	hwnd := uiWinHWND
	uiWinMu.Unlock()
	if hwnd == 0 {
		return 0
	}
	ok, _, _ := procIsWindow.Call(hwnd)
	if ok == 0 {
		return 0
	}
	return hwnd
}

// ApplyFrameless re-applies frameless styles to the active native window.
func ApplyFrameless() bool {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false
	}
	applyFramelessToHWND(hwnd)
	return true
}

// MinimizeUIWindow minimizes the dashboard window to the taskbar.
func MinimizeUIWindow() bool {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false
	}
	_, _, _ = procShowWindow.Call(hwnd, swMinimize)
	return true
}

// ToggleMaximizeUIWindow toggles between maximized and normal window states.
func ToggleMaximizeUIWindow() (maximized bool, ok bool) {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false, false
	}
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	if zoomed != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
		return false, true
	}
	_, _, _ = procShowWindow.Call(hwnd, swMaximize)
	return true, true
}

// CloseUIWindow hides the dashboard window to the System Tray (keeps live telemetry running).
func CloseUIWindow() bool {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false
	}
	_, _, _ = procShowWindow.Call(hwnd, swHide)
	return true
}

// StartDragUIWindow captures the current Win32 cursor and window origin in the exact same DPI coordinate space.
func StartDragUIWindow() bool {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false
	}
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	if zoomed != 0 {
		return false
	}
	var rc winRect
	var pt winPoint
	r1, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	r2, _, _ := procGetCursorPosWin.Call(uintptr(unsafe.Pointer(&pt)))
	if r1 == 0 || r2 == 0 {
		return false
	}
	uiWinMu.Lock()
	dragStartWin = winPoint{X: rc.Left, Y: rc.Top}
	dragStartCur = pt
	dragActive = true
	uiWinMu.Unlock()
	return true
}

// UpdateDragUIWindow moves the window to match the current Win32 cursor delta.
func UpdateDragUIWindow() bool {
	hwnd := currentHWND()
	if hwnd == 0 {
		return false
	}
	uiWinMu.Lock()
	active := dragActive
	sw := dragStartWin
	sc := dragStartCur
	uiWinMu.Unlock()
	if !active {
		return false
	}
	var pt winPoint
	if r, _, _ := procGetCursorPosWin.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return false
	}
	nx := sw.X + (pt.X - sc.X)
	ny := sw.Y + (pt.Y - sc.Y)
	_, _, _ = procSetWindowPos.Call(
		hwnd, 0, uintptr(nx), uintptr(ny), 0, 0,
		swpNoSize|swpNoZOrder|swpNoActivate,
	)
	return true
}

// EndDragUIWindow clears drag state.
func EndDragUIWindow() {
	uiWinMu.Lock()
	dragActive = false
	uiWinMu.Unlock()
}
