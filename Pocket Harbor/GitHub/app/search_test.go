package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSearchPC(t *testing.T) {
	root := t.TempDir()
	put := func(p string, b []byte) string {
		p = filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	zipped := func(p, name string) string {
		p = put(p, nil)
		f, _ := os.Create(p)
		z := zip.NewWriter(f)
		w, _ := z.Create(name)
		w.Write([]byte("x"))
		z.Close()
		f.Close()
		return p
	}
	put("stuff/psp/a.iso", iso())
	put("stuff/psp/b.cso", toCSO(iso()))
	put("Windows.iso", make([]byte, 40*2048))
	put("Windows/c.iso", iso())
	put("AppData/d.iso", iso())
	have := put("mine/e.iso", iso())
	z := zipped("dl/game.zip", "Folder/Game.ISO")
	zipped("dl/photos.zip", "a.jpg")
	listed := func(p string) bool { return p == have }

	folders, zips, partial := searchPC([]string{filepath.Join(root, "stuff"), root}, listed, time.Now().Add(time.Minute))
	if partial || len(folders) != 1 || folders[0].Path != filepath.Join(root, "stuff", "psp") || len(folders[0].Titles) != 2 {
		t.Fatalf("got %+v %v", folders, partial)
	}
	if len(zips) != 1 || zips[0] != z {
		t.Fatalf("zips %v", zips)
	}
	if _, _, partial := searchPC([]string{root}, listed, time.Now().Add(-time.Second)); !partial {
		t.Fatal("the deadline was ignored")
	}
	for name, want := range map[string]string{"stuff/psp/a.iso": "PSP game", "Windows.iso": "Not a game", "dl/game.zip": "Extract it first", "dl/photos.zip": ""} {
		p := filepath.Join(root, name)
		st, _ := os.Stat(p)
		if got := describeFile(p, st); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// A file that never finishes reading used to keep every game off the screen.
func TestStuckFile(t *testing.T) {
	base, other := t.TempDir(), t.TempDir()
	big := make([]byte, 2<<20)
	os.MkdirAll(filepath.Join(base, "Games"), 0o755)
	os.WriteFile(filepath.Join(base, "Games", "good.cso"), toCSO(iso()), 0o644)
	os.WriteFile(filepath.Join(base, "Games", "Odd One (USA).cso"), big, 0o644)
	os.WriteFile(filepath.Join(other, "Windows.iso"), big, 0o644)
	readMetaFile = func(p string) (Meta, error) {
		if filepath.Base(p) == "Windows.iso" {
			select {}
		}
		return readMeta(p)
	}
	defer func() { readMetaFile = readMeta }()
	a := &App{base: base}
	a.set.Folders = []string{other}
	done := make(chan bool)
	go func() { a.rescan(); close(done) }()
	time.Sleep(readTimeout / 4)
	a.mu.Lock()
	early := len(a.games)
	a.mu.Unlock()
	<-done
	if early != 2 || len(a.games) != 2 || a.games[0].Title != "Odd One" {
		t.Fatalf("%d games while a file was stuck, then %d", early, len(a.games))
	}
}
