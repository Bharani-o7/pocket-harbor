package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, text string, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func text(p string) string { b, _ := os.ReadFile(p); return string(b) }

func newApp(t *testing.T) *App {
	a := &App{base: t.TempDir()}
	a.load()
	return a
}

func TestAddRewind(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Up = 1-19\r\nRewind = \r\nPause = 1-111\r\n", "Up = 1-19\r\nRewind = 1-30\r\nPause = 1-111\r\n"},
		{"Rewind =\nUp = 1-19\n", "Rewind = 1-30\nUp = 1-19\n"},
		{"Up = 1-19,1-30\nRewind = \n", "Up = 1-19,1-30\nRewind = \n"}, // B is taken
		{"Up = 1-301\nRewind = \n", "Up = 1-301\nRewind = 1-30\n"},     // that isn't B
		{"Rewind = 1-45\n", "Rewind = 1-45\n"},                         // chosen by the player
	} {
		if got := addRewind(c.in); got != c.want {
			t.Errorf("addRewind(%q) = %q", c.in, got)
		}
	}
}

func TestGameEnv(t *testing.T) {
	a := newApp(t)
	g := &Game{ID: "aa", DiscID: "ULUS10160", System: "PSP", Kind: "CSO"}
	has := func(fresh bool, name string) bool {
		for _, e := range a.gameEnv(g, fresh) {
			if strings.HasPrefix(e, name+"=") {
				return true
			}
		}
		return false
	}
	if has(false, "HARBOR_CONTINUE") {
		t.Error("continues without a file")
	}
	file := put(t, "x", a.resumeOf(g))
	if !has(false, "HARBOR_CONTINUE") || has(true, "HARBOR_CONTINUE") || !has(true, "HARBOR_RESUME") {
		t.Error("wrong choice between continuing and starting over")
	}
	save := put(t, "x", a.savesDir(), "PSP", "SAVEDATA", "ULUS10160S0", "DATA.BIN")
	os.Chtimes(file, time.Now(), time.Now().Add(-time.Hour))
	if has(false, "HARBOR_CONTINUE") {
		t.Error("an old spot hides a newer save")
	}
	os.Chtimes(save, time.Now(), time.Now().Add(-2*time.Hour))
	if !has(false, "HARBOR_CONTINUE") {
		t.Error("doesn't continue after an older save")
	}
	a.set.NoResume, a.set.NoRewind = true, true
	if has(false, "HARBOR_RESUME") || has(false, "HARBOR_REWIND") || has(false, "HARBOR_CONTINUE_LATER") {
		t.Error("settings are ignored")
	}
}

func TestPlayClock(t *testing.T) {
	start := time.Now()
	c := playClock{start}
	n := int64(0)
	for i := 1; i <= 10; i++ {
		n += c.add(start.Add(time.Duration(i) * 1700 * time.Millisecond))
	}
	if n != 17 {
		t.Errorf("counted %d seconds, want 17", n)
	}
	if n := c.add(start.Add(9 * time.Hour)); n != 0 {
		t.Errorf("counted %d seconds of sleep", n)
	}
	if n := c.add(start.Add(9*time.Hour + time.Minute)); n != 60 {
		t.Errorf("counted %d seconds after sleep, want 60", n)
	}
}

func TestBackup(t *testing.T) {
	a := newApp(t)
	dir := t.TempDir()
	a.set.BackupDir = dir
	if err := a.backUp(false); err != nil || len(listBackups(dir)) != 0 {
		t.Fatal("made a backup of nothing", err)
	}
	save := put(t, "one", a.savesDir(), "PSP", "SAVEDATA", "ULUS10160S0", "DATA.BIN")
	put(t, "keys", a.base, "data", "controls", "ULUS10160.ini")
	home := put(t, "score", a.gamesDir(), "Homebrew", "Rubido", "Rubido.sav")
	other := put(t, "mine", dir, "Pocket Harbor saves", "x.txt")
	for i := 0; i < 2; i++ {
		if err := a.backUp(false); err != nil {
			t.Fatal(err)
		}
	}
	list := listBackups(dir)
	if len(list) != 1 {
		t.Fatalf("%d backups, want 1", len(list))
	}
	first := list[0].Path
	if text(filepath.Join(first, "PSP", "SAVEDATA", "ULUS10160S0", "DATA.BIN")) != "one" || text(filepath.Join(first, "Homebrew", "Rubido", "Rubido.sav")) != "score" {
		t.Fatal("files are missing from the backup")
	}

	os.WriteFile(save, []byte("two!"), 0o644)
	os.WriteFile(home, []byte("less"), 0o644)
	resume := put(t, "spot", a.base, "data", "resume", "ULUS10160.ppst")
	added := put(t, "new", a.savesDir(), "PSP", "SAVEDATA", "ULUS99999", "DATA.BIN")
	if a.restore(filepath.Join(dir, "Pocket Harbor saves")) == nil {
		t.Fatal("restored something that isn't a backup")
	}
	a.running = "A game"
	if a.restore(first) == nil {
		t.Fatal("restored during a game")
	}
	a.running = ""
	if err := a.restore(first); err != nil {
		t.Fatal(err)
	}
	if text(save) != "one" || text(home) != "score" || exists(added) || exists(resume) {
		t.Fatal("the saves weren't put back")
	}
	undo := listBackups(a.undoDir())
	if len(undo) != 1 {
		t.Fatal("no copy of the replaced saves")
	}
	if err := a.restore(undo[0].Path); err != nil || text(save) != "two!" || !exists(added) || text(resume) != "spot" {
		t.Fatal("a restore can't be undone", err)
	}
	left, _ := filepath.Glob(filepath.Join(a.savesDir(), "PSP", "*.re*"))
	if len(left) > 0 {
		t.Error("left behind:", left)
	}

	for i := 1; i <= 8; i++ {
		if _, err := writeBackup(dir, a.saveParts(), time.Now().Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	thinOut(dir)
	if n := len(listBackups(dir)); n != keepBackups || exists(first) || text(other) != "mine" {
		t.Errorf("%d backups left", n)
	}
	os.RemoveAll(dir)
	if a.backUp(false) == nil || a.backupErr == "" {
		t.Error("a missing backup folder goes unnoticed")
	}
}

func TestBackupFolder(t *testing.T) {
	a := newApp(t)
	in := filepath.Join(a.savesDir(), "PSP")
	os.MkdirAll(in, 0o755)
	if a.apply(request{Key: "backupDir", Value: in}) == nil || a.apply(request{Key: "backupDir", Value: a.savesDir()}) == nil {
		t.Error("took a folder inside the saves")
	}
	if err := a.apply(request{Key: "backupDir", Value: t.TempDir()}); err != nil {
		t.Error(err)
	}
}

func TestShelf(t *testing.T) {
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for _, n := range []string{"PSP/GAME/X/EBOOT.PBP", "PSP/GAME/X/data/a.txt", "LICENSES/GPL.txt", "INSTALL.txt"} {
		f, _ := w.Create(n)
		f.Write([]byte(n))
	}
	w.Close()
	body := z.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer srv.Close()
	sum := sha256.Sum256(body)
	a := newApp(t)
	a.loading = map[string]int64{}
	s := shelfGame{ID: "tuxracer", Title: "X", Folder: "X", url: srv.URL, sum: strings.Repeat("0", 64), Size: int64(len(body)), zipDir: "PSP/GAME/X/"}
	if a.install(s, srv.Client()) == nil || exists(a.shelfDir(s)) {
		t.Fatal("took a file with the wrong checksum")
	}
	s.sum = hex.EncodeToString(sum[:])
	if err := a.install(s, srv.Client()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"EBOOT.PBP", "data/a.txt", "LICENSES/GPL.txt", "ICON0.PNG", "License.txt"} {
		if !exists(filepath.Join(a.shelfDir(s), f)) {
			t.Error("missing", f)
		}
	}
	if left, _ := os.ReadDir(filepath.Dir(a.shelfDir(s))); len(left) != 1 {
		t.Error("the download was left behind")
	}
	for _, s := range shelf {
		if _, err := shelfFiles.ReadFile("shelf/" + s.ID + ".png"); err != nil || len(s.sum) != 64 || !strings.HasPrefix(s.url, "https://github.com/") {
			t.Error(s.Title, "isn't complete")
		}
	}
}
