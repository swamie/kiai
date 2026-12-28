// Package winreg reads the Windows registry directly. The output of reg.exe is
// in the console code page, which garbles paths with other characters.
package winreg

import (
	"syscall"
	"unsafe"
)

// Default returns the default string value of a key, or "" if there is none.
func Default(root syscall.Handle, path string) string {
	sub, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var key syscall.Handle
	if syscall.RegOpenKeyEx(root, sub, 0, syscall.KEY_READ, &key) != nil {
		return ""
	}
	defer syscall.RegCloseKey(key)
	var kind uint32
	buf := make([]uint16, 4096)
	size := uint32(len(buf) * 2)
	err = syscall.RegQueryValueEx(key, nil, nil, &kind, (*byte)(unsafe.Pointer(&buf[0])), &size)
	if err != nil || kind != syscall.REG_SZ && kind != syscall.REG_EXPAND_SZ {
		return ""
	}
	return syscall.UTF16ToString(buf[:size/2])
}
