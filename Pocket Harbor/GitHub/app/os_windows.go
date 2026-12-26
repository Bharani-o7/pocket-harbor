package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

const engineExe = "HarborCore.exe"

func fatal(msg string) {
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString("Pocket Harbor")
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10)
	os.Exit(1)
}

func browserPath() string {
	for _, rel := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
			if base := os.Getenv(env); base != "" {
				if p := filepath.Join(base, rel); exists(p) {
					return p
				}
			}
		}
	}
	return ""
}

func roots() []string {
	var out []string
	mask, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetLogicalDrives").Call()
	for i := 0; i < 26; i++ {
		if mask>>i&1 == 1 {
			out = append(out, string(rune('A'+i))+`:\`)
		}
	}
	return out
}

// localDrives leaves out network and disc drives.
func localDrives() []string {
	var out []string
	for _, d := range roots() {
		p, _ := syscall.UTF16PtrFromString(d)
		if kind, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW").Call(uintptr(unsafe.Pointer(p))); kind == 2 || kind == 3 {
			out = append(out, d)
		}
	}
	return out
}

// onlyInCloud is true for OneDrive files that Windows would download on opening.
func onlyInCloud(st os.FileInfo) bool {
	const offline, recallOnOpen, recallOnData = 0x1000, 0x40000, 0x400000
	d, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(offline|recallOnOpen|recallOnData) != 0
}

func openFolder(p string) error { return exec.Command("explorer.exe", p).Start() }

var user32 = syscall.NewLazyDLL("user32.dll")

// menuWindow finds the menu by its exact title and the browser's window class.
func menuWindow() uintptr {
	class, _ := syscall.UTF16PtrFromString("Chrome_WidgetWin_1")
	title, _ := syscall.UTF16PtrFromString("Pocket Harbor")
	h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)))
	return h
}

func focusWindow() bool {
	h := menuWindow()
	if h == 0 {
		return false
	}
	if min, _, _ := user32.NewProc("IsIconic").Call(h); min != 0 {
		user32.NewProc("ShowWindow").Call(h, 9) // SW_RESTORE
	}
	user32.NewProc("SetForegroundWindow").Call(h)
	return true
}

func closeWindow() {
	if h := menuWindow(); h != 0 {
		user32.NewProc("PostMessageW").Call(h, 0x10, 0, 0) // WM_CLOSE
	}
}
