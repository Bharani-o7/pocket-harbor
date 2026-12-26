package main

import (
	"archive/zip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Games by fans that their authors give away under a free license. They are
// downloaded from the author's own page, and only the exact file that was
// checked is accepted. Nothing here is part of a commercial game.

//go:embed shelf
var shelfFiles embed.FS

type shelfGame struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Author  string `json:"author"`
	License string `json:"license"`
	About   string `json:"about"`
	Site    string `json:"site"`
	Size    int64  `json:"size"`
	Folder  string `json:"-"`
	url     string
	sum     string
	zipDir  string   // the game's folder in the zip file; empty for a plain EBOOT.PBP
	saves   []string // what the game writes in its own folder
}

const mit = "MIT license"

var shelf = []shelfGame{
	{ID: "tuxracer", Title: "Extreme Tux Racer", Author: "Extreme Tux Racer team, PSP version by chriopter", License: "GPL 2.0 or later",
		About: "Slide a penguin down snowy mountains and catch fish", Site: "https://github.com/chriopter/psp-tuxracer", Size: 42812532, Folder: "Extreme Tux Racer",
		url:    "https://github.com/chriopter/psp-tuxracer/releases/download/v1.0.0/extremetuxracer-psp.zip",
		sum:    "ab67da5902f27fdcf41d444d581a0107b5e14ce09c387680ef3195cfb4321c5e",
		zipDir: "PSP/GAME/ExtremeTuxRacer/", saves: []string{"config"}},
	{ID: "rubido", Title: "Rubido", Author: "Willems Davy (joyrider3774)", License: mit,
		About: "Peg solitaire: jump over the pegs until one is left", Site: "https://github.com/joyrider3774/rubido_embedded", Size: 1190468, Folder: "Rubido",
		url: "https://github.com/joyrider3774/rubido_embedded/releases/download/v1.1/PSP_Rubido.PBP",
		sum: "55d2ceea3ec6287eaaa7eecb248d12b26da8f16ff4b3cbbe6092eb06e947cb2b", saves: []string{"Rubido.sav"}},
	{ID: "mazethingie", Title: "Mazethingie", Author: "Willems Davy (joyrider3774)", License: mit,
		About: "Find the way out of mazes that get bigger and bigger", Site: "https://github.com/joyrider3774/mazethingie_embedded", Size: 976844, Folder: "Mazethingie",
		url: "https://github.com/joyrider3774/mazethingie_embedded/releases/download/v1.1/PSP_Mazethingie.PBP",
		sum: "a684377a5968a5ed53ff3dd142af69796b09707687d2851f9e5fc49b3ad66458", saves: []string{"Mazethingie.sav"}},
	{ID: "formula1", Title: "Formula 1", Author: "Willems Davy (joyrider3774)", License: mit,
		About: "Dodge the other cars, like on an old pocket LCD game", Site: "https://github.com/joyrider3774/formula1_embedded", Size: 1031340, Folder: "Formula 1",
		url: "https://github.com/joyrider3774/formula1_embedded/releases/download/v1.1/PSP_Formula1.PBP",
		sum: "b4718dc9f76c45c036a5061f697dc68edfa02f8c91372876a505d6ce736eee01", saves: []string{"Formula1.sav"}},
}

// The games can't be in a PSP\GAME folder: Extreme Tux Racer doesn't start there.
func (a *App) shelfDir(s shelfGame) string {
	return filepath.Join(a.gamesDir(), "Homebrew", s.Folder)
}

type shelfItem struct {
	shelfGame
	Game string `json:"game"` // its ID in the library, once it's installed
	Done int    `json:"done"` // percent while downloading, otherwise -1
}

// shelfState describes the shelf. Call it with a.mu held.
func (a *App) shelfState() []shelfItem {
	out := make([]shelfItem, len(shelf))
	for i, s := range shelf {
		out[i] = shelfItem{s, "", -1}
		if g := a.find(gameID(filepath.Join(a.shelfDir(s), "EBOOT.PBP"))); g != nil {
			out[i].Game = g.ID
		}
		if n, busy := a.loading[s.ID]; busy {
			out[i].Done = int(n * 100 / s.Size)
		}
	}
	return out
}

func (a *App) startDownload(id string) error {
	for _, s := range shelf {
		if s.ID != id {
			continue
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if _, busy := a.loading[id]; busy {
			return nil
		}
		if a.loading == nil {
			a.loading = map[string]int64{}
		}
		a.loading[id] = 0
		go func() {
			err := a.install(s, http.DefaultClient)
			if err == nil {
				a.rescan()
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			delete(a.loading, id)
			a.shelfErr = ""
			if err != nil {
				a.shelfErr = s.Title + ": " + err.Error()
			}
		}()
		return nil
	}
	return errors.New("That game isn't on the shelf.")
}

type counter struct {
	a  *App
	id string
}

func (c counter) Write(b []byte) (int, error) {
	c.a.mu.Lock()
	c.a.loading[c.id] += int64(len(b))
	c.a.mu.Unlock()
	return len(b), nil
}

// install downloads s, checks that it is the expected file, and unpacks it.
func (a *App) install(s shelfGame, client *http.Client) error {
	home := filepath.Dir(a.shelfDir(s))
	if err := os.MkdirAll(home, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(home, ".download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, "file")
	if err := a.download(s, client, file); err != nil {
		return err
	}
	dir := filepath.Join(tmp, "game")
	if s.zipDir == "" {
		err = os.MkdirAll(dir, 0o755)
		if err == nil {
			err = os.Rename(file, filepath.Join(dir, "EBOOT.PBP"))
		}
	} else {
		err = unzip(file, s.zipDir, dir)
	}
	if err != nil {
		return err
	}
	pic, _ := shelfFiles.ReadFile("shelf/" + s.ID + ".png")
	os.WriteFile(filepath.Join(dir, "ICON0.PNG"), pic, 0o644)
	about := s.Title + "\r\nBy " + s.Author + "\r\n" + s.License + "\r\nDownloaded from " + s.Site + "\r\n"
	if s.License == mit {
		text, _ := shelfFiles.ReadFile("shelf/mit.txt")
		about += "\r\n" + string(text)
	}
	if err := os.WriteFile(filepath.Join(dir, "License.txt"), []byte(about), 0o644); err != nil {
		return err
	}
	to := a.shelfDir(s)
	if exists(filepath.Join(to, "EBOOT.PBP")) {
		return nil
	}
	if exists(to) { // left over without the game: keep it, it may hold saves
		if err := os.Rename(to, to+" "+time.Now().Format("2006-01-02 15.04.05")); err != nil {
			return err
		}
	}
	return os.Rename(dir, to)
}

func (a *App) download(s shelfGame, client *http.Client, to string) error {
	noNet := errors.New("The download didn't work. Check your internet connection and try again.")
	c := *client
	c.Timeout = 15 * time.Minute
	r, err := c.Get(s.url)
	if err != nil {
		return noNet
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("The author's page didn't give the file (error %d).", r.StatusCode)
	}
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h, counter{a, s.ID}), io.LimitReader(r.Body, s.Size+1))
	if e := f.Close(); e != nil {
		return e
	}
	if err != nil {
		return noNet
	}
	if n != s.Size || hex.EncodeToString(h.Sum(nil)) != s.sum {
		return errors.New("The file on the author's page isn't the one that was checked, so it was thrown away.")
	}
	return nil
}

// unzip unpacks the game's folder of a zip file, and the licenses that come with it.
func unzip(file, from, to string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, from)
		if !ok {
			if name = f.Name; !strings.HasPrefix(name, "LICENSES/") {
				continue
			}
		}
		if f.FileInfo().IsDir() || name == "" {
			continue
		}
		name = filepath.FromSlash(name)
		if !filepath.IsLocal(name) || !f.Mode().IsRegular() {
			return errors.New("The download has a file in an unexpected place.")
		}
		if err := extract(f, filepath.Join(to, name)); err != nil {
			return err
		}
	}
	return nil
}

func extract(f *zip.File, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

func (a *App) shelfPicture(w http.ResponseWriter, r *http.Request) {
	b, err := shelfFiles.ReadFile("shelf/" + r.PathValue("id") + ".png")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}
