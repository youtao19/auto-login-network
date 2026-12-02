//go:build windows

package winui

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW              = kernel32.NewProc("CreateMutexW")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procShowWindow                = user32.NewProc("ShowWindow")
	procUpdateWindow              = user32.NewProc("UpdateWindow")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procIsDialogMessageW          = user32.NewProc("IsDialogMessageW")
	procPostQuitMessage           = user32.NewProc("PostQuitMessage")
	procPostMessageW              = user32.NewProc("PostMessageW")
	procSendMessageW              = user32.NewProc("SendMessageW")
	procSetWindowTextW            = user32.NewProc("SetWindowTextW")
	procGetWindowTextW            = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW      = user32.NewProc("GetWindowTextLengthW")
	procSetForegroundWindow       = user32.NewProc("SetForegroundWindow")
	procSetFocus                  = user32.NewProc("SetFocus")
	procGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	procGetCursorPos              = user32.NewProc("GetCursorPos")
	procCreatePopupMenu           = user32.NewProc("CreatePopupMenu")
	procAppendMenuW               = user32.NewProc("AppendMenuW")
	procTrackPopupMenu            = user32.NewProc("TrackPopupMenu")
	procDestroyMenu               = user32.NewProc("DestroyMenu")
	procMessageBoxW               = user32.NewProc("MessageBoxW")
	procLoadIconW                 = user32.NewProc("LoadIconW")
	procLoadCursorW               = user32.NewProc("LoadCursorW")
	procCreateIconFromResourceEx  = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon               = user32.NewProc("DestroyIcon")
	procInvalidateRect            = user32.NewProc("InvalidateRect")
	procGetSysColorBrush          = user32.NewProc("GetSysColorBrush")
	procRegisterWindowMessageW    = user32.NewProc("RegisterWindowMessageW")
	procSetProcessDpiAware        = user32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem           = user32.NewProc("GetDpiForSystem")
	procShellNotifyIconW          = shell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW             = shell32.NewProc("ShellExecuteW")
	procCreateFontW               = gdi32.NewProc("CreateFontW")
	procDeleteObject              = gdi32.NewProc("DeleteObject")
	procSetBkMode                 = gdi32.NewProc("SetBkMode")
)

const (
	errorAlreadyExists = 183

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsTabStop     = 0x00010000
	wsVScroll     = 0x00200000
	wsBorder      = 0x00800000

	wsExClientEdge = 0x00000200
	wsExAppWindow  = 0x00040000

	esAutoHScroll = 0x0080
	esPassword    = 0x0020
	esNumber      = 0x2000

	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsAutoCheckBox  = 0x00000003

	cbsDropDownList = 0x0003

	ssLeft = 0x00000000

	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSetFont        = 0x0030
	wmCommand        = 0x0111
	wmCtlColorStatic = 0x0138
	wmApp            = 0x8000

	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	swShow      = 5
	swShowNorm  = 1
	idcArrow    = 32512
	idiApp      = 32512
	colorBtnF   = 15
	transparent = 1

	smCxScreen = 0
	smCyScreen = 1

	mbOk          = 0x00000000
	mbIconError   = 0x00000010
	mbIconInfo    = 0x00000040
	mbSetForegrnd = 0x00010000

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfGrayed    = 0x00000001
	mfChecked   = 0x00000008

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmLeftAlign   = 0x0000

	nimAdd        = 0x00000000
	nimModify     = 0x00000001
	nimDelete     = 0x00000002
	nimSetVersion = 0x00000004
	nifMessage    = 0x00000001
	nifIcon       = 0x00000002
	nifTip        = 0x00000004
	notifyIconV4  = 4

	bmGetCheck        = 0x00F0
	bmSetCheck        = 0x00F1
	bstUnchecked      = 0
	bstChecked        = 1
	emSetPasswordChar = 0x00CC
	cbAddString       = 0x0143
	cbGetCurSel       = 0x0147
	cbSetCurSel       = 0x014E

	idOK     = 1
	idCancel = 2
)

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

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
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
	guidItem         guid
	hBalloonIcon     uintptr
}

// EnableDPIAware turns on Per-Monitor v2 DPI awareness when available.
func EnableDPIAware() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 == (HANDLE)-4
	if procSetProcessDpiAwareContext.Find() == nil {
		const perMonitorAwareV2 = ^uintptr(3)
		r, _, _ := procSetProcessDpiAwareContext.Call(perMonitorAwareV2)
		if r != 0 {
			return
		}
	}
	if procSetProcessDpiAware.Find() == nil {
		_, _, _ = procSetProcessDpiAware.Call()
	}
}

func systemDPI() int32 {
	if procGetDpiForSystem.Find() == nil {
		dpi, _, _ := procGetDpiForSystem.Call()
		if dpi >= 96 {
			return int32(dpi)
		}
	}
	return 96
}

func scaleDPI(px, dpi int32) int32 {
	return (px*dpi + 48) / 96
}

// AcquireSingleInstanceMutex ensures only one instance of the app runs per user session.
func AcquireSingleInstanceMutex(name string) (uintptr, bool) {
	u16, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, true
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16)))
	if h == 0 {
		return 0, true
	}
	if callErr == syscall.Errno(errorAlreadyExists) {
		_, _, _ = procCloseHandle.Call(h)
		return 0, false
	}
	return h, true
}

// ReleaseHandle closes a Win32 kernel handle.
func ReleaseHandle(h uintptr) {
	if h != 0 {
		_, _, _ = procCloseHandle.Call(h)
	}
}

// OpenWithShell opens a file or directory using Windows default shell association.
func OpenWithShell(target string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		0,
		swShow,
	)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW failed (%d): %w", r, callErr)
	}
	return nil
}

// ShowMessageBox displays a native Windows message box.
func ShowMessageBox(hwnd uintptr, title, text string, flags uint32) int32 {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	mPtr, _ := syscall.UTF16PtrFromString(text)
	r, _, _ := procMessageBoxW.Call(
		hwnd,
		uintptr(unsafe.Pointer(mPtr)),
		uintptr(unsafe.Pointer(tPtr)),
		uintptr(flags),
	)
	return int32(r)
}

// ShowInfo displays an informational message box.
func ShowInfo(hwnd uintptr, title, text string) {
	ShowMessageBox(hwnd, title, text, mbOk|mbIconInfo|mbSetForegrnd)
}

// ShowError displays an error message box.
func ShowError(hwnd uintptr, title, text string) {
	ShowMessageBox(hwnd, title, text, mbOk|mbIconError|mbSetForegrnd)
}

func getModuleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

func createIconFromPNG(pngData []byte) uintptr {
	if len(pngData) > 0 && procCreateIconFromResourceEx.Find() == nil {
		h, _, _ := procCreateIconFromResourceEx.Call(
			uintptr(unsafe.Pointer(&pngData[0])),
			uintptr(len(pngData)),
			1,
			0x00030000,
			32,
			32,
			0,
		)
		if h != 0 {
			return h
		}
	}
	h, _, _ := procLoadIconW.Call(0, idiApp)
	return h
}

func getWindowTextString(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	_, _, _ = procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func setWindowTextString(hwnd uintptr, s string) {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return
	}
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

func copyUTF16Fixed(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	for i := range dst {
		dst[i] = 0
	}
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u16) > len(dst) {
		copy(dst[:len(dst)-1], u16[:len(dst)-1])
		dst[len(dst)-1] = 0
		return
	}
	copy(dst, u16)
}
