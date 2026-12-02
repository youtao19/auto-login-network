//go:build windows

package autostart

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	hkeyCurrentUser   = uintptr(0x80000001)
	regRunSubkey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	regValueName      = "AutoLoginNetwork"
	keyRead           = 0x20019
	keySetValue       = 0x0002
	keyWrite          = 0x20006
	regSZ             = 1
	errorFileNotFound = 2
)

var (
	advapi32            = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW   = advapi32.NewProc("RegOpenKeyExW")
	procRegSetValueExW  = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW = advapi32.NewProc("RegDeleteValueW")
	procRegQueryValueEx = advapi32.NewProc("RegQueryValueExW")
	procRegCloseKey     = advapi32.NewProc("RegCloseKey")
)

// IsEnabled checks whether AutoLoginNetwork is registered in HKCU Run.
func IsEnabled() bool {
	subkey, err := syscall.UTF16PtrFromString(regRunSubkey)
	if err != nil {
		return false
	}
	valName, err := syscall.UTF16PtrFromString(regValueName)
	if err != nil {
		return false
	}

	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subkey)),
		0,
		keyRead,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return false
	}
	defer procRegCloseKey.Call(hKey)

	var valType uint32
	var size uint32
	r, _, _ = procRegQueryValueEx.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		uintptr(unsafe.Pointer(&valType)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	return r == 0 && size > 0
}

// SetEnabled adds or removes AutoLoginNetwork from HKCU Run.
func SetEnabled(enable bool) error {
	subkey, err := syscall.UTF16PtrFromString(regRunSubkey)
	if err != nil {
		return err
	}
	valName, err := syscall.UTF16PtrFromString(regValueName)
	if err != nil {
		return err
	}

	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subkey)),
		0,
		keyWrite|keySetValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return fmt.Errorf("RegOpenKeyExW failed: %w", syscall.Errno(r))
	}
	defer procRegCloseKey.Call(hKey)

	if !enable {
		r, _, _ = procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valName)))
		if r != 0 && r != errorFileNotFound {
			return fmt.Errorf("RegDeleteValueW failed: %w", syscall.Errno(r))
		}
		return nil
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	cmdLine := `"` + exePath + `"`
	u16, err := syscall.UTF16FromString(cmdLine)
	if err != nil {
		return err
	}
	byteLen := uint32(len(u16) * 2)

	r, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valName)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(byteLen),
	)
	if r != 0 {
		return fmt.Errorf("RegSetValueExW failed: %w", syscall.Errno(r))
	}
	return nil
}
