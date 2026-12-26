//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

// Only used to develop and test the app away from Windows.
const engineExe = "PPSSPP"

func fatal(msg string) { fmt.Fprintln(os.Stderr, msg); os.Exit(1) }

func browserPath() string { p, _ := exec.LookPath("google-chrome"); return p }

func roots() []string { return []string{"/"} }

func addShortcuts(string, bool) error { return nil }

func menuWindow() uintptr { return 0 }

func focusWindow() bool { return false }

func closeWindow() {}

func openSite(url string) error { return exec.Command("xdg-open", url).Start() }

func takePictures(uint32, string, <-chan struct{}) {}

func localDrives() []string { return nil }

func onlyInCloud(os.FileInfo) bool { return false }

func openFolder(p string) error { return exec.Command("xdg-open", p).Start() }
