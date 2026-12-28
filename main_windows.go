package main

import (
	"syscall"
	"unsafe"

	"kiai/core"
)

const (
	mbIconError = 0x10
	mbIconInfo  = 0x40
)

func showError(text string) { messageBox(text, mbIconError) }

func showInfo(text string) { messageBox(text, mbIconInfo) }

func messageBox(text string, icon uintptr) {
	body, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	title, _ := syscall.UTF16PtrFromString(core.Name)
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), icon)
}
