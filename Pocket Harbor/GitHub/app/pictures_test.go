package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPictures(t *testing.T) {
	a := &App{base: t.TempDir()}
	disc := &Game{ID: "aa", DiscID: "UCUS12345", System: "PSP", Kind: "ISO", HasBack: true}
	home := &Game{ID: "bb", DiscID: "UCUS12345", System: "PSP", Kind: "PBP"}
	a.games = []*Game{disc, home}
	put := func(size int, parts ...string) {
		p := filepath.Join(append([]string{a.base}, parts...)...)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(minPicture, "data", "pictures", "UCUS12345", "00.jpg")
	put(100, "data", "pictures", "UCUS12345", "01.jpg") // black
	put(minPicture, "Saves", "PSP", "PPSSPP_STATE", "UCUS12345_1.00_0.jpg")
	put(minPicture, "Saves", "PSP", "PPSSPP_STATE", "UCUS99999_1.00_0.jpg")
	put(minPicture, "Saves", "PSP", "PPSSPP_STATE", "UCUS12345_1.00_0.ppst")
	if n := len(a.findPictures(disc)); n != 2 {
		t.Errorf("disc game has %d pictures, want 2", n)
	}
	if n := len(a.findPictures(home)); n != 0 {
		t.Errorf("homebrew has %d pictures, want 0", n)
	}
	for name, want := range map[string]int{"00.jpg": 200, "01.jpg": 404, "../../settings.json": 404} {
		r, w := httptest.NewRequest("GET", "/", nil), httptest.NewRecorder()
		r.SetPathValue("id", "aa")
		r.SetPathValue("name", name)
		a.picture(w, r)
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", name, w.Code, want)
		}
	}
	r, w := httptest.NewRequest("GET", "/", nil), httptest.NewRecorder()
	r.SetPathValue("id", "aa")
	a.pictures(w, r)
	if strings.Count(w.Body.String(), "/picture/aa/") != 2 || !strings.Contains(w.Body.String(), "/art/aa/back") {
		t.Errorf("list: %s", w.Body)
	}
}
