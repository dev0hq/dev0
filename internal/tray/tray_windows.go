//go:build windows

package tray

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmAppTray     = 0x8001 // WM_APP + 1
	wmStop        = 0x8002 // WM_APP + 2
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	nimAdd        = 0x00000000
	nimDelete     = 0x00000002
	nifMessage    = 0x00000001
	nifIcon       = 0x00000002
	nifTip        = 0x00000004
	mfString      = 0x00000000
	mfSeparator   = 0x00000800
	tpmRightBtn   = 0x0002
	tpmBottomAlgn = 0x0020
	imageIcon     = 1
	lrLoadFromFil = 0x0010
	lrDefaultSize = 0x0040
	idiApp        = 32512

	cmdShow     = 1001
	cmdStartAll = 1002
	cmdStopAll  = 1003
	cmdOpenDir  = 1004
	cmdExit     = 1005
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procPostMessageW       = user32.NewProc("PostMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procDestroyIcon        = user32.NewProc("DestroyIcon")
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procAppendMenuW        = user32.NewProc("AppendMenuW")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procSetForegroundWin   = user32.NewProc("SetForegroundWindow")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procLoadImageW         = user32.NewProc("LoadImageW")
	procLoadIconW          = user32.NewProc("LoadIconW")
	procShellNotifyIconW   = shell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procExtractIconW       = shell32.NewProc("ExtractIconW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     windows.Handle
	hIcon         windows.Handle
	hCursor       windows.Handle
	hbrBackground windows.Handle
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       windows.Handle
}

type point struct {
	x, y int32
}

type msg struct {
	hwnd    windows.Handle
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             windows.Handle
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            windows.Handle
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uTimeoutOrVer    uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     windows.Handle
}

// Callbacks connects tray menu actions to the Wails application facade.
type Callbacks struct {
	OnShow     func()
	OnStartAll func()
	OnStopAll  func()
	OnOpenDir  func()
	OnExit     func()
}

// Tray owns a pure-Go Windows notification-area icon on a dedicated Win32 message-loop thread.
type Tray struct {
	mu       sync.Mutex
	hwnd     windows.Handle
	nid      notifyIconDataW
	cb       Callbacks
	stopped  bool
	ownsIcon bool
	done     chan struct{}
}

var (
	activeTrayMu sync.RWMutex
	activeTray   *Tray
	wndProcOnce  sync.Once
	wndProcPtr   uintptr
)

func getActiveTray() *Tray {
	activeTrayMu.RLock()
	t := activeTray
	activeTrayMu.RUnlock()
	return t
}

func setActiveTray(t *Tray) {
	activeTrayMu.Lock()
	activeTray = t
	activeTrayMu.Unlock()
}

func clearActiveTray(t *Tray) {
	activeTrayMu.Lock()
	if activeTray == t {
		activeTray = nil
	}
	activeTrayMu.Unlock()
}

func getWndProc() uintptr {
	wndProcOnce.Do(func() {
		wndProcPtr = syscall.NewCallback(wndProc)
	})
	return wndProcPtr
}

// Start launches the system tray icon asynchronously without blocking Wails' main thread.
func Start(tooltip string, cb Callbacks) *Tray {
	t := &Tray{cb: cb, done: make(chan struct{})}
	setActiveTray(t)
	go t.run(tooltip)
	return t
}

func (t *Tray) run(tooltip string) {
	defer close(t.done)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		clearActiveTray(t)
		return
	}
	t.mu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("dev0TrayWindowClass")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   getWndProc(),
		hInstance:     windows.Handle(hInst),
		lpszClassName: clsName,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(clsName)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		clearActiveTray(t)
		return
	}

	hIcon, ownsIcon := loadTrayIcon(windows.Handle(hInst))
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = windows.Handle(hwnd)
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmAppTray
	nid.hIcon = hIcon
	tipUTF16, err := syscall.UTF16FromString(tooltip)
	if err != nil {
		tipUTF16, _ = syscall.UTF16FromString("dev0")
	}
	if len(tipUTF16) >= len(nid.szTip) {
		copy(nid.szTip[:len(nid.szTip)-1], tipUTF16)
		nid.szTip[len(nid.szTip)-1] = 0
	} else {
		copy(nid.szTip[:], tipUTF16)
	}

	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		if ownsIcon && hIcon != 0 {
			_, _, _ = procDestroyIcon.Call(uintptr(hIcon))
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		clearActiveTray(t)
		return
	}
	t.hwnd = windows.Handle(hwnd)
	t.nid = nid
	t.ownsIcon = ownsIcon
	t.mu.Unlock()

	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func loadTrayIcon(hInst windows.Handle) (windows.Handle, bool) {
	if exe, err := os.Executable(); err == nil {
		exePtr, _ := syscall.UTF16PtrFromString(exe)
		// First try the icon embedded right inside dev0.exe.
		h, _, _ := procExtractIconW.Call(uintptr(hInst), uintptr(unsafe.Pointer(exePtr)), 0)
		if h > 1 {
			return windows.Handle(h), true
		}
		// Fallback to build/windows/icon.ico when running via wails dev.
		icoPath := filepath.Join(filepath.Dir(exe), "..", "..", "build", "windows", "icon.ico")
		if _, statErr := os.Stat(icoPath); statErr == nil {
			p, _ := syscall.UTF16PtrFromString(icoPath)
			h2, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(p)), imageIcon, 32, 32, lrLoadFromFil|lrDefaultSize)
			if h2 != 0 {
				return windows.Handle(h2), true
			}
		}
	}
	hDef, _, _ := procLoadIconW.Call(0, idiApp)
	return windows.Handle(hDef), false
}

func wndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	t := getActiveTray()
	switch uMsg {
	case wmAppTray:
		switch lParam {
		case wmLButtonUp, wmLButtonDbl:
			if t != nil && t.cb.OnShow != nil {
				go t.cb.OnShow()
			}
		case wmRButtonUp:
			showContextMenu(windows.Handle(hwnd))
		}
		return 0
	case wmCommand:
		if t != nil {
			switch wParam {
			case cmdShow:
				if t.cb.OnShow != nil {
					go t.cb.OnShow()
				}
			case cmdStartAll:
				if t.cb.OnStartAll != nil {
					go t.cb.OnStartAll()
				}
			case cmdStopAll:
				if t.cb.OnStopAll != nil {
					go t.cb.OnStopAll()
				}
			case cmdOpenDir:
				if t.cb.OnOpenDir != nil {
					go t.cb.OnOpenDir()
				}
			case cmdExit:
				if t.cb.OnExit != nil {
					go t.cb.OnExit()
				}
			}
		}
		return 0
	case wmStop:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if t != nil {
			t.mu.Lock()
			nid := t.nid
			ownsIcon := t.ownsIcon
			t.nid.hIcon = 0
			t.nid.hWnd = 0
			t.ownsIcon = false
			t.hwnd = 0
			t.mu.Unlock()
			if nid.hWnd != 0 {
				_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
			}
			if ownsIcon && nid.hIcon != 0 {
				_, _, _ = procDestroyIcon.Call(uintptr(nid.hIcon))
			}
			clearActiveTray(t)
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func showContextMenu(hwnd windows.Handle) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer func() { _, _, _ = procDestroyMenu.Call(menu) }()

	appendItem := func(id uintptr, label string) {
		txt, _ := syscall.UTF16PtrFromString(label)
		_, _, _ = procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(txt)))
	}
	appendItem(cmdShow, "Open dev0")
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendItem(cmdStartAll, "Start all services")
	appendItem(cmdStopAll, "Stop all services")
	appendItem(cmdOpenDir, "Open config folder")
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendItem(cmdExit, "Exit dev0")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWin.Call(uintptr(hwnd))
	_, _, _ = procTrackPopupMenu.Call(menu, tpmRightBtn|tpmBottomAlgn, uintptr(pt.x), uintptr(pt.y), 0, uintptr(hwnd), 0)
	_, _, _ = procPostMessageW.Call(uintptr(hwnd), 0, 0, 0)
}

// Stop removes the tray icon and terminates its message loop.
func (t *Tray) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	alreadyStopped := t.stopped
	t.stopped = true
	hwnd := t.hwnd
	done := t.done
	t.mu.Unlock()

	if !alreadyStopped && hwnd != 0 {
		_, _, _ = procPostMessageW.Call(uintptr(hwnd), wmStop, 0, 0)
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}
