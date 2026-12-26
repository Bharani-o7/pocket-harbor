package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The menu shows pictures of a game while it is selected: the art on its disc,
// gameplay that the emulator saves while you play, and pictures of save states.

var plainID = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}$`)

// Nearly empty pictures (black loading screens) compress to less than this.
const minPicture = 20 << 10

// picturesDir is where the emulator puts gameplay pictures of g.
func (a *App) picturesDir(g *Game) string {
	return filepath.Join(a.base, "data", "pictures", gameKey(g))
}

// findPictures maps names to files. Call it with a.mu held.
func (a *App) findPictures(g *Game) map[string]string {
	out := map[string]string{}
	add := func(dir, prefix string) {
		files, _ := os.ReadDir(dir)
		for _, f := range files {
			ext := strings.ToLower(filepath.Ext(f.Name()))
			if f.IsDir() || !strings.HasPrefix(f.Name(), prefix) || ext != ".jpg" && ext != ".png" {
				continue
			}
			if st, err := f.Info(); err == nil && st.Size() >= minPicture {
				out[f.Name()] = filepath.Join(dir, f.Name())
			}
		}
	}
	add(a.picturesDir(g), "")
	if g.System == "PSP" && g.Kind != "PBP" && plainID.MatchString(g.DiscID) {
		stick := a.stick()
		add(filepath.Join(stick, "PSP", "PPSSPP_STATE"), g.DiscID+"_")
		add(filepath.Join(stick, "PSP", "SCREENSHOT"), g.DiscID+"_")
	}
	return out
}

func (a *App) pictures(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := []string{}
	if g := a.find(r.PathValue("id")); g != nil {
		if g.HasBack {
			list = append(list, "/art/"+g.ID+"/back")
		}
		for name, file := range a.findPictures(g) {
			if st, err := os.Stat(file); err == nil {
				list = append(list, "/picture/"+g.ID+"/"+url.PathEscape(name)+"?"+strconv.FormatInt(st.ModTime().UnixNano(), 36))
			}
		}
	}
	reply(w, list)
}

func (a *App) picture(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	file := ""
	if g := a.find(r.PathValue("id")); g != nil {
		file = a.findPictures(g)[r.PathValue("name")]
	}
	a.mu.Unlock()
	if file == "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, file)
}
