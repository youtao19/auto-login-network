//go:build !windows

package winui

import (
	"errors"

	"auto-login-network-win/internal/config"
	"auto-login-network-win/internal/daemon"
)

const (
	mbOk          = 0
	mbIconError   = 0
	mbIconInfo    = 0
	mbSetForegrnd = 0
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

// SettingsDialog is a non-Windows compile stub.
type SettingsDialog struct{}

// NewSettingsDialog creates a stub SettingsDialog.
func NewSettingsDialog(_ func(config.Config) error, _ func(hwnd uintptr)) *SettingsDialog {
	return &SettingsDialog{}
}

// Show is a no-op stub on non-Windows platforms.
func (d *SettingsDialog) Show(_ config.Config) {}

// TrayApp is a non-Windows compile stub.
type TrayApp struct{}

// NewTrayApp creates a stub TrayApp.
func NewTrayApp(_ TrayCallbacks) *TrayApp {
	return &TrayApp{}
}

// UpdateStatus is a no-op stub on non-Windows platforms.
func (t *TrayApp) UpdateStatus(_ daemon.StatusSnapshot) {}

// Run returns an error indicating Windows is required.
func (t *TrayApp) Run() error {
	return errors.New("auto-login-network-win tray UI only runs on Windows")
}

// EnableDPIAware is a no-op stub on non-Windows platforms.
func EnableDPIAware() {}

// AcquireSingleInstanceMutex is a no-op stub on non-Windows platforms.
func AcquireSingleInstanceMutex(_ string) (uintptr, bool) { return 0, true }

// ReleaseHandle is a no-op stub on non-Windows platforms.
func ReleaseHandle(_ uintptr) {}

// OpenWithShell is a no-op stub on non-Windows platforms.
func OpenWithShell(_ string) error { return nil }

// ShowMessageBox is a no-op stub on non-Windows platforms.
func ShowMessageBox(_ uintptr, _, _ string, _ uint32) int32 { return 0 }

// ShowInfo is a no-op stub on non-Windows platforms.
func ShowInfo(_ uintptr, _, _ string) {}

// ShowError is a no-op stub on non-Windows platforms.
func ShowError(_ uintptr, _, _ string) {}
