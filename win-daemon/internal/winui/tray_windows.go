//go:build windows

package winui

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"auto-login-network-win/internal/daemon"
	"auto-login-network-win/internal/icons"
)

const (
	trayIconID    = 1
	wmTrayEvent   = wmApp + 1
	wmUpdateTray  = wmApp + 2
	trayClassName = "AutoLoginNetworkTrayWnd"
)

const (
	menuStatusID = 2001
	menuSettings = 2002
	menuCheckNow = 2003
	menuPause    = 2004
	menuAutoRun  = 2005
	menuDiagnose = 2006
	menuOpenLog  = 2007
	menuQuit     = 2008
)

// TrayCallbacks defines actions invoked from the system tray menu.
type TrayCallbacks struct {
	OnOpenSettings func()
	OnCheckNow     func()
	OnTogglePause  func()
	OnToggleAuto   func()
	IsAutoStart    func() bool
	OnDiagnose     func()
	OnOpenLog      func()
	OnQuit         func()
}

// TrayApp hosts a native Windows system tray icon and message loop.
type TrayApp struct {
	mu               sync.Mutex
	hwnd             uintptr
	snap             daemon.StatusSnapshot
	cb               TrayCallbacks
	wmTaskbarCreated uint32

	iconOnline       uintptr
	iconReconnecting uintptr
	iconPaused       uintptr
	iconError        uintptr
}

var (
	trayInstMu  sync.Mutex
	activeTray  *TrayApp
	trayRegOnce sync.Once
	trayProcPtr uintptr
)

// NewTrayApp constructs a TrayApp instance.
func NewTrayApp(cb TrayCallbacks) *TrayApp {
	return &TrayApp{cb: cb}
}

// UpdateStatus updates the tray icon and tooltip safely from any goroutine.
func (t *TrayApp) UpdateStatus(snap daemon.StatusSnapshot) {
	t.mu.Lock()
	t.snap = snap
	hwnd := t.hwnd
	t.mu.Unlock()

	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmUpdateTray, 0, 0)
	}
}

// Run creates the hidden tray host window and runs the Win32 message loop until quit.
func (t *TrayApp) Run() error {
	trayInstMu.Lock()
	activeTray = t
	trayInstMu.Unlock()

	defer func() {
		t.destroyIcons()
		trayInstMu.Lock()
		if activeTray == t {
			activeTray = nil
		}
		trayInstMu.Unlock()
	}()

	t.iconOnline = createIconFromPNG(icons.OnlinePNG())
	t.iconReconnecting = createIconFromPNG(icons.ReconnectingPNG())
	t.iconPaused = createIconFromPNG(icons.PausedPNG())
	t.iconError = createIconFromPNG(icons.ErrorPNG())

	tbStr, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	tbMsg, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(tbStr)))
	t.wmTaskbarCreated = uint32(tbMsg)

	hInst := getModuleHandle()
	clsPtr, _ := syscall.UTF16PtrFromString(trayClassName)

	trayRegOnce.Do(func() {
		trayProcPtr = syscall.NewCallback(trayWndProc)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   trayProcPtr,
			hInstance:     hInst,
			lpszClassName: clsPtr,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	// Hidden top-level window (NOT HWND_MESSAGE) so WM_TASKBARCREATED is received.
	titlePtr, _ := syscall.UTF16PtrFromString("AutoLoginNetworkTray")
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsOverlapped,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("create tray window failed: %w", err)
	}

	t.mu.Lock()
	t.hwnd = hwnd
	t.mu.Unlock()

	t.addTrayIcon()
	t.applyTrayUpdate()

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func (t *TrayApp) addTrayIcon() {
	nid := t.buildNotifyData(t.currentIcon(), t.buildTooltip())
	nid.uFlags = nifMessage | nifIcon | nifTip
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	nid.uVersion = notifyIconV4
	_, _, _ = procShellNotifyIconW.Call(nimSetVersion, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayApp) applyTrayUpdate() {
	nid := t.buildNotifyData(t.currentIcon(), t.buildTooltip())
	nid.uFlags = nifIcon | nifTip
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayApp) removeTrayIcon() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	nid := notifyIconDataW{
		cbSize: uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:   hwnd,
		uID:    trayIconID,
	}
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (t *TrayApp) buildNotifyData(hIcon uintptr, tip string) notifyIconDataW {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()

	nid := notifyIconDataW{
		cbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
		hWnd:             hwnd,
		uID:              trayIconID,
		uCallbackMessage: wmTrayEvent,
		hIcon:            hIcon,
	}
	copyUTF16Fixed(nid.szTip[:], tip)
	return nid
}

func (t *TrayApp) currentIcon() uintptr {
	t.mu.Lock()
	state := t.snap.State
	t.mu.Unlock()

	switch state {
	case daemon.StateOnline:
		return t.iconOnline
	case daemon.StateReconnecting, daemon.StateStarting:
		return t.iconReconnecting
	case daemon.StatePaused, daemon.StateNotCampus:
		return t.iconPaused
	default:
		return t.iconError
	}
}

func (t *TrayApp) buildTooltip() string {
	t.mu.Lock()
	snap := t.snap
	t.mu.Unlock()

	label := stateLabel(snap.State)
	if snap.ReconnectCount > 0 {
		return fmt.Sprintf("校园网守护: %s (已重连 %d 次)", label, snap.ReconnectCount)
	}
	return fmt.Sprintf("校园网守护: %s", label)
}

func stateLabel(st daemon.State) string {
	switch st {
	case daemon.StateStarting:
		return "检测中"
	case daemon.StateOnline:
		return "在线"
	case daemon.StateReconnecting:
		return "正在重连"
	case daemon.StateNotCampus:
		return "非校园网"
	case daemon.StatePaused:
		return "已暂停"
	case daemon.StateUnconfigured:
		return "未配置"
	case daemon.StateError:
		return "重连失败"
	default:
		return "未知"
	}
}

func (t *TrayApp) showContextMenu() {
	t.mu.Lock()
	hwnd := t.hwnd
	snap := t.snap
	t.mu.Unlock()

	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	statusText := fmt.Sprintf("状态: %s (重连 %d 次)", stateLabel(snap.State), snap.ReconnectCount)
	appendMenuItem(hMenu, mfString|mfGrayed, menuStatusID, statusText)
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, menuSettings, "账号与设置...")
	appendMenuItem(hMenu, mfString, menuCheckNow, "立即检测并登录")

	pauseLabel := "暂停自动重连"
	if snap.Paused {
		pauseLabel = "恢复自动重连"
	}
	appendMenuItem(hMenu, mfString, menuPause, pauseLabel)

	autoFlags := uintptr(mfString)
	if t.cb.IsAutoStart != nil && t.cb.IsAutoStart() {
		autoFlags |= mfChecked
	}
	appendMenuItem(hMenu, autoFlags, menuAutoRun, "开机自动启动")

	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, menuDiagnose, "导出认证页诊断")
	appendMenuItem(hMenu, mfString, menuOpenLog, "查看运行日志")
	appendMenuItem(hMenu, mfSeparator, 0, "")
	appendMenuItem(hMenu, mfString, menuQuit, "退出")

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(
		hMenu,
		tpmLeftAlign|tpmBottomAlign|tpmRightButton,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
}

func (t *TrayApp) destroyIcons() {
	for _, h := range []uintptr{t.iconOnline, t.iconReconnecting, t.iconPaused, t.iconError} {
		if h != 0 {
			_, _, _ = procDestroyIcon.Call(h)
		}
	}
	t.iconOnline = 0
	t.iconReconnecting = 0
	t.iconPaused = 0
	t.iconError = 0
}

func appendMenuItem(hMenu, flags, id uintptr, text string) {
	if flags&mfSeparator != 0 {
		_, _, _ = procAppendMenuW.Call(hMenu, flags, 0, 0)
		return
	}
	p, _ := syscall.UTF16PtrFromString(text)
	_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(p)))
}

func trayWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	trayInstMu.Lock()
	t := activeTray
	trayInstMu.Unlock()

	if t != nil && t.wmTaskbarCreated != 0 && uMsg == t.wmTaskbarCreated {
		t.addTrayIcon()
		t.applyTrayUpdate()
		return 0
	}

	switch uMsg {
	case wmUpdateTray:
		if t != nil {
			t.applyTrayUpdate()
		}
		return 0

	case wmTrayEvent:
		if t != nil {
			event := uint32(lParam & 0xFFFF)
			switch event {
			case wmLButtonDblClk:
				if t.cb.OnOpenSettings != nil {
					t.cb.OnOpenSettings()
				}
			case wmRButtonUp:
				t.showContextMenu()
			}
		}
		return 0

	case wmCommand:
		if t != nil {
			switch uint16(wParam & 0xFFFF) {
			case menuSettings:
				if t.cb.OnOpenSettings != nil {
					t.cb.OnOpenSettings()
				}
			case menuCheckNow:
				if t.cb.OnCheckNow != nil {
					t.cb.OnCheckNow()
				}
			case menuPause:
				if t.cb.OnTogglePause != nil {
					t.cb.OnTogglePause()
				}
			case menuAutoRun:
				if t.cb.OnToggleAuto != nil {
					t.cb.OnToggleAuto()
				}
			case menuDiagnose:
				if t.cb.OnDiagnose != nil {
					t.cb.OnDiagnose()
				}
			case menuOpenLog:
				if t.cb.OnOpenLog != nil {
					t.cb.OnOpenLog()
				}
			case menuQuit:
				t.removeTrayIcon()
				_, _, _ = procDestroyWindow.Call(hwnd)
			}
		}
		return 0

	case wmDestroy:
		if t != nil {
			t.removeTrayIcon()
			if t.cb.OnQuit != nil {
				t.cb.OnQuit()
			}
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}
