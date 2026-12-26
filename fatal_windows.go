package main

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func messageBox(title, message string, flags uint32) int {
	text, _ := windows.UTF16PtrFromString(message)
	caption, _ := windows.UTF16PtrFromString(title)
	box := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	result, _, _ := box.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(caption)), uintptr(flags))
	return int(result)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	messageBox("我在地府打麻将 · 存档编辑器", err.Error(), 0x10)
	os.Exit(1)
}
