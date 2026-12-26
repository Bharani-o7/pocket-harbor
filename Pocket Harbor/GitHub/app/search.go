package main

import (
	"archive/zip"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var gameFiles = map[string]bool{".iso": true, ".cso": true, ".chd": true, ".bin": true, ".pbp": true}

// foundFolder is a folder with games in it that isn't in the library yet.
type foundFolder struct {
	Path   string   `json:"path"`
	Titles []string `json:"titles"`
}

// Places that hold programs rather than games, and can be huge.
var notGames = map[string]bool{"windows": true, "program files": true, "program files (x86)": true, "programdata": true, "appdata": true,
	"node_modules": true, "system volume information": true, "recovery": true, "windows.old": true, "windowsapps": true, "msocache": true}

// searchPC looks for games below the given folders. It stops at the deadline,
// and says so. Files that are only in the cloud are left alone, because
// reading them would download them.
func searchPC(dirs []string, listed func(string) bool, deadline time.Time) (folders []foundFolder, zips []string, partial bool) {
	games, seen := map[string][]string{}, map[string]bool{}
	for _, root := range dirs {
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if time.Now().After(deadline) {
				partial = true
				return fs.SkipAll
			}
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				name := strings.ToLower(d.Name())
				if p != root && (notGames[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$")) || seen[p] {
					return fs.SkipDir
				}
				seen[p] = true
				if exists(filepath.Join(p, "PS3_GAME", "PARAM.SFO")) {
					if m, _, err := ps3Game(p); err == nil && !listed(p) {
						games[filepath.Dir(p)] = append(games[filepath.Dir(p)], titleOr(m.Title, d.Name()))
					}
					return fs.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if !gameFiles[ext] && ext != ".zip" || ext == ".pbp" && !strings.EqualFold(d.Name(), "EBOOT.PBP") || listed(p) {
				return nil
			}
			st, err := d.Info()
			if err != nil || onlyInCloud(st) && ext != ".cso" {
				return nil
			}
			if ext == ".zip" {
				if zipHasGame(p) {
					zips = append(zips, p)
				}
				return nil
			}
			m, _, err := readGame(p, st)
			if err != nil {
				return nil
			}
			dir, name := filepath.Dir(p), nameFrom(d.Name())
			if ext == ".pbp" { // these are all called EBOOT.PBP, each in a folder of its own
				dir, name = filepath.Dir(dir), filepath.Base(dir)
			}
			games[dir] = append(games[dir], titleOr(m.Title, name))
			return nil
		})
	}
	for dir, titles := range games {
		sort.Strings(titles)
		folders = append(folders, foundFolder{dir, titles})
	}
	sort.Slice(folders, func(i, j int) bool { return folders[i].Path < folders[j].Path })
	sort.Strings(zips)
	return
}

func titleOr(title, name string) string {
	if title == "" {
		return name
	}
	return title
}

// zipHasGame reads only the list of names at the end of the file.
func zipHasGame(p string) bool {
	z, err := zip.OpenReader(p)
	if err != nil {
		return false
	}
	defer z.Close()
	for _, f := range z.File {
		switch strings.ToLower(filepath.Ext(f.Name)) {
		case ".cso", ".chd":
			return true
		case ".iso":
			return !strings.Contains(strings.ToLower(f.Name), "windows")
		case ".pbp":
			if strings.EqualFold(f.Name[strings.LastIndexAny(f.Name, `/\`)+1:], "EBOOT.PBP") {
				return true
			}
		}
	}
	return false
}

// describeFile says what a file in the folder picker is, or "" to leave it out.
func describeFile(p string, st os.FileInfo) string {
	ext := strings.ToLower(filepath.Ext(p))
	switch {
	case ext == ".7z" || ext == ".rar":
		return "Extract it first"
	case ext == ".zip":
		if !onlyInCloud(st) && zipHasGame(p) {
			return "Extract it first"
		}
		return ""
	case !gameFiles[ext]:
		return ""
	case onlyInCloud(st) && ext != ".cso":
		return "Only in OneDrive"
	}
	m, _, err := readGame(p, st)
	if err == nil {
		return m.System + " game"
	}
	if ext == ".bin" || ext == ".pbp" {
		return ""
	}
	return "Not a game"
}

func (a *App) search(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	games, base := a.games, a.gamesDir()
	a.mu.Unlock()
	have := map[string]bool{}
	for _, g := range games {
		have[g.Path] = true
	}
	listed := func(p string) bool { return have[p] || strings.HasPrefix(p, base+string(filepath.Separator)) }
	var dirs []string
	if h, err := os.UserHomeDir(); err == nil { // the likeliest place goes first, in case time runs out
		dirs = append(dirs, h)
	}
	folders, zips, partial := searchPC(append(dirs, localDrives()...), listed, time.Now().Add(40*time.Second))
	if folders == nil {
		folders = []foundFolder{}
	}
	if zips == nil {
		zips = []string{}
	}
	reply(w, map[string]any{"folders": folders, "zips": zips, "partial": partial})
}
