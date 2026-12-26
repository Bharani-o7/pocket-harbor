package main

import (
	"fmt"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

func openSite(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

const picturesPerGame = 16

// takePictures now and then saves what a PS2 or PS3 game shows, for the menu.
// It only looks while the game's own window is in front and fills the screen.
func takePictures(pid uint32, dir string, done <-chan struct{}) {
	wait := 45 * time.Second
	for {
		select {
		case <-done:
			return
		case <-time.After(wait):
		}
		wait = 10 * time.Second
		img := captureGame(pid)
		if img == nil {
			continue
		}
		wait = 40 * time.Second
		slot := rand.IntN(picturesPerGame)
		for i := range picturesPerGame {
			if !exists(filepath.Join(dir, fmt.Sprintf("%02d.jpg", i))) {
				slot = i
				break
			}
		}
		os.MkdirAll(dir, 0o755)
		if f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%02d.jpg", slot))); err == nil {
			jpeg.Encode(f, img, &jpeg.Options{Quality: 88})
			f.Close()
		}
	}
}

func captureGame(pid uint32) image.Image {
	call := func(dll *syscall.LazyDLL, name string, args ...uintptr) uintptr {
		r, _, _ := dll.NewProc(name).Call(args...)
		return r
	}
	gdi32 := syscall.NewLazyDLL("gdi32.dll")
	h := call(user32, "GetForegroundWindow")
	var owner uint32
	call(user32, "GetWindowThreadProcessId", h, uintptr(unsafe.Pointer(&owner)))
	if h == 0 || owner != pid {
		return nil
	}
	var r struct{ left, top, right, bottom int32 }
	call(user32, "GetWindowRect", h, uintptr(unsafe.Pointer(&r)))
	w, ht := int(r.right-r.left), int(r.bottom-r.top)
	if w < int(call(user32, "GetSystemMetrics", 0)) || ht < int(call(user32, "GetSystemMetrics", 1)) {
		return nil
	}
	const outW = 960
	outH := outW * ht / w
	screen := call(user32, "GetDC", 0)
	if screen == 0 {
		return nil
	}
	defer call(user32, "ReleaseDC", 0, screen)
	mem := call(gdi32, "CreateCompatibleDC", screen)
	defer call(gdi32, "DeleteDC", mem)
	bmp := call(gdi32, "CreateCompatibleBitmap", screen, outW, uintptr(outH))
	defer call(gdi32, "DeleteObject", bmp)
	old := call(gdi32, "SelectObject", mem, bmp)
	call(gdi32, "SetStretchBltMode", mem, 4) // HALFTONE
	const srcCopy = 0x00CC0020
	ok := call(gdi32, "StretchBlt", mem, 0, 0, outW, uintptr(outH), screen, uintptr(r.left), uintptr(r.top), uintptr(w), uintptr(ht), srcCopy)
	call(gdi32, "SelectObject", mem, old)
	if ok == 0 {
		return nil
	}
	info := struct {
		size                 uint32
		w, h                 int32
		planes, bits         uint16
		compression, imgSize uint32
		_                    [4]uint32
		_                    [4]uint32 // colour table, unused
	}{size: 40, w: outW, h: int32(-outH), planes: 1, bits: 32}
	img := image.NewRGBA(image.Rect(0, 0, outW, outH))
	if call(gdi32, "GetDIBits", screen, bmp, 0, uintptr(outH), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&info)), 0) == 0 {
		return nil
	}
	for i := 0; i < len(img.Pix); i += 4 { // Windows gives blue first
		img.Pix[i], img.Pix[i+2], img.Pix[i+3] = img.Pix[i+2], img.Pix[i], 255
	}
	return img
}
