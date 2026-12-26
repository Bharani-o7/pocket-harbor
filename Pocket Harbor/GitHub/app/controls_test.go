package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewControls(t *testing.T) {
	a := &App{base: t.TempDir()}
	a.load()
	data := filepath.Join(a.base, "data")
	os.MkdirAll(data, 0o755)
	keys := filepath.Join(data, "controls.ini")
	os.WriteFile(keys, []byte("Up = 1-111"), 0o644)
	a.newControls()
	if old, _ := os.ReadFile(filepath.Join(data, "controls-old.ini")); exists(keys) || string(old) != "Up = 1-111" {
		t.Fatal("the old keys weren't put aside")
	}
	os.WriteFile(keys, []byte("mine"), 0o644)
	b := &App{base: a.base}
	b.load()
	b.newControls()
	if !exists(keys) {
		t.Fatal("keys chosen since then were thrown away")
	}
}
