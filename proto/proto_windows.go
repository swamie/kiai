//go:build windows

package proto

import (
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"

	"kiai/winreg"
)

const createNoWindow = 0x08000000

func reg(args ...string) error {
	cmd := exec.Command("reg.exe", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Run()
}

func Supported() bool { return true }

func Registered() bool {
	exe, err := executable()
	return err == nil && strings.EqualFold(winreg.Default(syscall.HKEY_CURRENT_USER, commandKey), openCommand(exe))
}

func Register() error {
	exe, err := executable()
	if err != nil {
		return err
	}
	for _, args := range regAddArgs(exe) {
		if err := reg(args...); err != nil {
			return errors.New("Windows did not let Kiai open links from osucollector.com.")
		}
	}
	return nil
}

func Unregister() error {
	if !Registered() {
		return nil
	}
	if err := reg(regDeleteArgs()...); err != nil {
		return errors.New("Windows did not let Kiai turn off links from osucollector.com.")
	}
	return nil
}

// OpenBrowser asks the shell directly. rundll32 url.dll hides failures.
func OpenBrowser(url string) error {
	target, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	const showNormal = 1
	code, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0,
		uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, showNormal)
	if code <= 32 { // documented as the failure range
		return errors.New("Windows could not open the browser.")
	}
	return nil
}
