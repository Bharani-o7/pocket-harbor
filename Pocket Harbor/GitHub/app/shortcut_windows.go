package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	ole32           = syscall.NewLazyDLL("ole32.dll")
	shell32         = syscall.NewLazyDLL("shell32.dll")
	clsidShellLink  = syscall.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLink    = syscall.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile  = syscall.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	folderDesktop   = syscall.GUID{Data1: 0xB4BFCC3A, Data2: 0xDB2C, Data3: 0x424C, Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41}}
	folderStartMenu = syscall.GUID{Data1: 0xA77F5D77, Data2: 0x2E2B, Data3: 0x44C3, Data4: [8]byte{0xA6, 0xA2, 0xAB, 0xA6, 0x01, 0x05, 0x4A, 0x51}}
)

// comObject is a pointer to a COM object; its first word points to its methods.
type comObject struct{ vtbl *[32]uintptr }

func (o *comObject) call(method int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	return nil
}

func knownFolder(id *syscall.GUID) (string, error) {
	var p *uint16
	hr, _, _ := shell32.NewProc("SHGetKnownFolderPath").Call(uintptr(unsafe.Pointer(id)), 0, 0, uintptr(unsafe.Pointer(&p)))
	if int32(hr) < 0 || p == nil {
		return "", errors.New("folder not found")
	}
	defer ole32.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(p)))
	return syscall.UTF16ToString(unsafe.Slice(p, 32768)[:wcslen(p)]), nil
}

func wcslen(p *uint16) (n int) {
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return
}

// addShortcuts puts Pocket Harbor in the Start menu and, if asked, on the desktop.
func addShortcuts(exe string, desktop bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole32.NewProc("CoInitializeEx").Call(0, 2)
	defer ole32.NewProc("CoUninitialize").Call()

	var link, file *comObject
	hr, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1,
		uintptr(unsafe.Pointer(&iidShellLink)), uintptr(unsafe.Pointer(&link)))
	if int32(hr) < 0 || link == nil {
		return syscall.Errno(hr)
	}
	defer link.call(2) // Release
	str := func(s string) uintptr { p, _ := syscall.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	// IShellLinkW: 7 SetDescription, 9 SetWorkingDirectory, 17 SetIconLocation, 20 SetPath
	for _, err := range []error{link.call(20, str(exe)), link.call(9, str(filepath.Dir(exe))),
		link.call(7, str("Play your PSP games")), link.call(17, str(exe), 0)} {
		if err != nil {
			return err
		}
	}
	if err := link.call(0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer file.call(2)
	where := []*syscall.GUID{&folderStartMenu}
	if desktop {
		where = append(where, &folderDesktop)
	}
	for _, id := range where {
		dir, err := knownFolder(id)
		if err != nil {
			return err
		}
		os.MkdirAll(dir, 0o755)
		if err := file.call(6, str(filepath.Join(dir, "Pocket Harbor.lnk")), 1); err != nil { // Save
			return err
		}
	}
	return nil
}
