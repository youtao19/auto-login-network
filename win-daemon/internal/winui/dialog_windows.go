//go:build windows

package winui

import (
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"auto-login-network-win/internal/config"
)

const (
	idEditUsername = 101
	idEditPassword = 102
	idChkShowPass  = 103
	idComboISP     = 104
	idEditPortal   = 105
	idEditInterval = 106
	idChkAutoStart = 107
	idBtnDiagnose  = 108
)

var ispOptions = []struct {
	label string
	value string
}{
	{"中国移动 (@cmcc)", "@cmcc"},
	{"中国电信 (@telecom)", "@telecom"},
	{"中国联通 (@unicom)", "@unicom"},
	{"校园网/无后缀 (空)", ""},
}

// SettingsDialog manages a native Win32 settings popup window.
type SettingsDialog struct {
	mu           sync.Mutex
	open         bool
	hwnd         uintptr
	hFont        uintptr
	hUserEdit    uintptr
	hPassEdit    uintptr
	hShowPassChk uintptr
	hISPCombo    uintptr
	hPortalEdit  uintptr
	hIntvEdit    uintptr
	hAutoChk     uintptr
	currentCfg   config.Config
	onSave       func(config.Config) error
	onDiagnose   func(hwnd uintptr)
}

var (
	settingsDlgMu    sync.Mutex
	activeSettings   *SettingsDialog
	settingsRegOnce  sync.Once
	settingsProcPtr  uintptr
	settingsClassStr = "AutoLoginNetworkSettingsWnd"
)

// NewSettingsDialog creates a reusable SettingsDialog controller.
func NewSettingsDialog(onSave func(config.Config) error, onDiagnose func(hwnd uintptr)) *SettingsDialog {
	return &SettingsDialog{
		onSave:     onSave,
		onDiagnose: onDiagnose,
	}
}

// Show opens the settings window or focuses it if already open.
func (d *SettingsDialog) Show(cfg config.Config) {
	d.mu.Lock()
	if d.open && d.hwnd != 0 {
		hwnd := d.hwnd
		d.mu.Unlock()
		_, _, _ = procShowWindow.Call(hwnd, swShowNorm)
		_, _, _ = procSetForegroundWindow.Call(hwnd)
		return
	}
	d.open = true
	d.currentCfg = cfg
	d.mu.Unlock()

	go d.runWindow()
}

func (d *SettingsDialog) runWindow() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	settingsDlgMu.Lock()
	activeSettings = d
	settingsDlgMu.Unlock()

	defer func() {
		d.mu.Lock()
		d.open = false
		d.hwnd = 0
		if d.hFont != 0 {
			_, _, _ = procDeleteObject.Call(d.hFont)
			d.hFont = 0
		}
		d.mu.Unlock()

		settingsDlgMu.Lock()
		if activeSettings == d {
			activeSettings = nil
		}
		settingsDlgMu.Unlock()
	}()

	hInst := getModuleHandle()
	clsPtr, _ := syscall.UTF16PtrFromString(settingsClassStr)

	settingsRegOnce.Do(func() {
		settingsProcPtr = syscall.NewCallback(settingsWndProc)
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		icon, _, _ := procLoadIconW.Call(0, idiApp)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   settingsProcPtr,
			hInstance:     hInst,
			hIcon:         icon,
			hCursor:       cursor,
			hbrBackground: uintptr(colorBtnF + 1),
			lpszClassName: clsPtr,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	dpi := systemDPI()
	s := func(v int32) uintptr { return uintptr(scaleDPI(v, dpi)) }

	winW := scaleDPI(460, dpi)
	winH := scaleDPI(420, dpi)
	scrW, _, _ := procGetSystemMetrics.Call(smCxScreen)
	scrH, _, _ := procGetSystemMetrics.Call(smCyScreen)
	posX := (int32(scrW) - winW) / 2
	posY := (int32(scrH) - winH) / 2
	if posX < 0 {
		posX = 40
	}
	if posY < 0 {
		posY = 40
	}

	titlePtr, _ := syscall.UTF16PtrFromString("AutoLogin 校园网设置")
	style := uintptr(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExAppWindow,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		uintptr(posX),
		uintptr(posY),
		uintptr(winW),
		uintptr(winH),
		0,
		0,
		hInst,
		0,
	)
	if hwnd == 0 {
		return
	}

	d.mu.Lock()
	d.hwnd = hwnd
	d.hFont = createDialogFont(dpi)
	d.mu.Unlock()

	d.createControls(hwnd, hInst, s)
	d.populateControls()

	_, _, _ = procShowWindow.Call(hwnd, swShowNorm)
	_, _, _ = procUpdateWindow.Call(hwnd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procSetFocus.Call(d.hUserEdit)

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		handled, _, _ := procIsDialogMessageW.Call(hwnd, uintptr(unsafe.Pointer(&m)))
		if handled == 0 {
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

func (d *SettingsDialog) createControls(hwnd, hInst uintptr, s func(int32) uintptr) {
	labelW := s(105)
	ctrlX := s(130)
	ctrlW := s(292)
	rowH := s(26)

	y := int32(22)
	d.newLabel(hwnd, hInst, "账号 (学号):", s(20), s(y+3), labelW, s(22))
	d.hUserEdit = d.newEdit(hwnd, hInst, idEditUsername, ctrlX, s(y), ctrlW, rowH, wsTabStop|esAutoHScroll)

	y += 42
	d.newLabel(hwnd, hInst, "密码:", s(20), s(y+3), labelW, s(22))
	d.hPassEdit = d.newEdit(hwnd, hInst, idEditPassword, ctrlX, s(y), s(198), rowH, wsTabStop|esPassword|esAutoHScroll)
	d.hShowPassChk = d.newCheckbox(hwnd, hInst, idChkShowPass, "显示密码", s(336), s(y+2), s(90), s(22))

	y += 42
	d.newLabel(hwnd, hInst, "运营商 (ISP):", s(20), s(y+3), labelW, s(22))
	d.hISPCombo = d.newComboBox(hwnd, hInst, idComboISP, ctrlX, s(y), ctrlW, s(160))
	for _, opt := range ispOptions {
		p, _ := syscall.UTF16PtrFromString(opt.label)
		_, _, _ = procSendMessageW.Call(d.hISPCombo, cbAddString, 0, uintptr(unsafe.Pointer(p)))
	}

	y += 42
	d.newLabel(hwnd, hInst, "认证地址:", s(20), s(y+3), labelW, s(22))
	d.hPortalEdit = d.newEdit(hwnd, hInst, idEditPortal, ctrlX, s(y), ctrlW, rowH, wsTabStop|esAutoHScroll)

	y += 42
	d.newLabel(hwnd, hInst, "探活间隔 (秒):", s(20), s(y+3), labelW, s(22))
	d.hIntvEdit = d.newEdit(hwnd, hInst, idEditInterval, ctrlX, s(y), s(90), rowH, wsTabStop|esNumber|esAutoHScroll)
	d.newLabel(hwnd, hInst, "建议 3~10 秒（默认 5 秒）", s(230), s(y+3), s(195), s(22))

	y += 42
	d.hAutoChk = d.newCheckbox(hwnd, hInst, idChkAutoStart, "开机自动启动（推荐）", ctrlX, s(y), s(240), s(24))

	y += 46
	d.newLabel(hwnd, hInst, "提示: 密码使用 Windows DPAPI 加密存储在本地。", s(20), s(y), s(405), s(20))

	btnY := s(328)
	d.newButton(hwnd, hInst, idBtnDiagnose, "导出诊断", s(20), btnY, s(100), s(32), wsTabStop|bsPushButton)
	d.newButton(hwnd, hInst, idOK, "保存并检测", s(222), btnY, s(112), s(32), wsTabStop|bsDefPushButton)
	d.newButton(hwnd, hInst, idCancel, "取消", s(344), btnY, s(78), s(32), wsTabStop|bsPushButton)
}

func (d *SettingsDialog) populateControls() {
	d.mu.Lock()
	cfg := d.currentCfg
	d.mu.Unlock()

	setWindowTextString(d.hUserEdit, cfg.Username)
	setWindowTextString(d.hPassEdit, cfg.Password)
	setWindowTextString(d.hPortalEdit, cfg.PortalURL)
	setWindowTextString(d.hIntvEdit, strconv.Itoa(cfg.CheckIntervalSec))

	selIdx := 0
	for i, opt := range ispOptions {
		if strings.EqualFold(opt.value, cfg.ISP) {
			selIdx = i
			break
		}
	}
	_, _, _ = procSendMessageW.Call(d.hISPCombo, cbSetCurSel, uintptr(selIdx), 0)

	chkVal := uintptr(bstUnchecked)
	if cfg.AutoStart {
		chkVal = uintptr(bstChecked)
	}
	_, _, _ = procSendMessageW.Call(d.hAutoChk, bmSetCheck, chkVal, 0)
}

func (d *SettingsDialog) handleSave(hwnd uintptr) {
	d.mu.Lock()
	next := d.currentCfg
	d.mu.Unlock()

	next.Username = strings.TrimSpace(getWindowTextString(d.hUserEdit))
	next.Password = getWindowTextString(d.hPassEdit)
	next.PortalURL = strings.TrimSpace(getWindowTextString(d.hPortalEdit))

	idx, _, _ := procSendMessageW.Call(d.hISPCombo, cbGetCurSel, 0, 0)
	if int(idx) >= 0 && int(idx) < len(ispOptions) {
		next.ISP = ispOptions[int(idx)].value
	}

	intvText := strings.TrimSpace(getWindowTextString(d.hIntvEdit))
	if intvText == "" {
		next.CheckIntervalSec = config.DefaultInterval
	} else {
		n, err := strconv.Atoi(intvText)
		if err != nil {
			ShowMessageBox(hwnd, "参数错误", "探活间隔必须是整数（2~300 秒）。", mbOk|mbIconError|mbSetForegrnd)
			return
		}
		next.CheckIntervalSec = n
	}

	chkState, _, _ := procSendMessageW.Call(d.hAutoChk, bmGetCheck, 0, 0)
	next.AutoStart = chkState == bstChecked

	if err := config.Validate(next); err != nil {
		ShowMessageBox(hwnd, "请完善配置", err.Error(), mbOk|mbIconError|mbSetForegrnd)
		return
	}
	next.Normalize()

	if d.onSave != nil {
		if err := d.onSave(next); err != nil {
			ShowMessageBox(hwnd, "保存失败", err.Error(), mbOk|mbIconError|mbSetForegrnd)
			return
		}
	}

	_, _, _ = procDestroyWindow.Call(hwnd)
}

func (d *SettingsDialog) toggleShowPassword() {
	chkState, _, _ := procSendMessageW.Call(d.hShowPassChk, bmGetCheck, 0, 0)
	var mask uintptr = '*'
	if chkState == bstChecked {
		mask = 0
	}
	_, _, _ = procSendMessageW.Call(d.hPassEdit, emSetPasswordChar, mask, 0)
	_, _, _ = procInvalidateRect.Call(d.hPassEdit, 0, 1)
}

func (d *SettingsDialog) applyFont(ctrl uintptr) {
	if ctrl != 0 && d.hFont != 0 {
		_, _, _ = procSendMessageW.Call(ctrl, wmSetFont, d.hFont, 1)
	}
}

func (d *SettingsDialog) newLabel(parent, hInst uintptr, text string, x, y, w, h uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString("STATIC")
	txt, _ := syscall.UTF16PtrFromString(text)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		wsChild|wsVisible|ssLeft,
		x, y, w, h,
		parent, 0, hInst, 0,
	)
	d.applyFont(hwnd)
	return hwnd
}

func (d *SettingsDialog) newEdit(parent, hInst, id, x, y, w, h, extraStyle uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString("EDIT")
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExClientEdge,
		uintptr(unsafe.Pointer(cls)),
		0,
		wsChild|wsVisible|wsBorder|extraStyle,
		x, y, w, h,
		parent, id, hInst, 0,
	)
	d.applyFont(hwnd)
	return hwnd
}

func (d *SettingsDialog) newCheckbox(parent, hInst, id uintptr, text string, x, y, w, h uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString("BUTTON")
	txt, _ := syscall.UTF16PtrFromString(text)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		wsChild|wsVisible|wsTabStop|bsAutoCheckBox,
		x, y, w, h,
		parent, id, hInst, 0,
	)
	d.applyFont(hwnd)
	return hwnd
}

func (d *SettingsDialog) newComboBox(parent, hInst, id, x, y, w, h uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString("COMBOBOX")
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		0,
		wsChild|wsVisible|wsTabStop|wsVScroll|cbsDropDownList,
		x, y, w, h,
		parent, id, hInst, 0,
	)
	d.applyFont(hwnd)
	return hwnd
}

func (d *SettingsDialog) newButton(parent, hInst, id uintptr, text string, x, y, w, h, style uintptr) uintptr {
	cls, _ := syscall.UTF16PtrFromString("BUTTON")
	txt, _ := syscall.UTF16PtrFromString(text)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		wsChild|wsVisible|style,
		x, y, w, h,
		parent, id, hInst, 0,
	)
	d.applyFont(hwnd)
	return hwnd
}

func createDialogFont(dpi int32) uintptr {
	face, _ := syscall.UTF16PtrFromString("Microsoft YaHei UI")
	height := -scaleDPI(14, dpi)
	hFont, _, _ := procCreateFontW.Call(
		uintptr(height),
		0, 0, 0,
		400, // FW_NORMAL
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0, 5, 0,
		uintptr(unsafe.Pointer(face)),
	)
	return hFont
}

func settingsWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	settingsDlgMu.Lock()
	dlg := activeSettings
	settingsDlgMu.Unlock()

	switch uMsg {
	case wmCtlColorStatic:
		_, _, _ = procSetBkMode.Call(wParam, transparent)
		brush, _, _ := procGetSysColorBrush.Call(colorBtnF)
		return brush

	case wmCommand:
		cmdID := uint16(wParam & 0xFFFF)
		if dlg != nil {
			switch cmdID {
			case idChkShowPass:
				dlg.toggleShowPassword()
				return 0
			case idBtnDiagnose:
				if dlg.onDiagnose != nil {
					dlg.onDiagnose(hwnd)
				}
				return 0
			case idOK:
				dlg.handleSave(hwnd)
				return 0
			case idCancel:
				_, _, _ = procDestroyWindow.Call(hwnd)
				return 0
			}
		}

	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}
