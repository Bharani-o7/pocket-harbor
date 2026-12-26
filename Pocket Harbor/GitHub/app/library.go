package main

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Game struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	DiscID      string `json:"discId"`
	System      string `json:"system"`
	Kind        string `json:"kind"`
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	HasIcon     bool   `json:"hasIcon"`
	HasBack     bool   `json:"hasBack"`
	LastPlay    int64  `json:"lastPlay"`
	Seconds     int64  `json:"seconds"`
	Resume      bool   `json:"resume"` // it continues where it was left
	OwnControls bool   `json:"ownControls"`
	icon        []byte
	back        []byte
	boot        string // what the emulator opens, when that isn't Path
	modified    int64
	guess       bool // listed by its name only, because it couldn't be read
}

const readTimeout = 4 * time.Second

// A file that is stuck, such as one OneDrive can't download, must not hold up
// the others, so reading gets a time limit. Tests replace readMetaFile.
var readMetaFile = readMeta

var stuckFiles sync.Map

func readMetaSoon(p string) (Meta, error) {
	type result struct {
		m   Meta
		err error
	}
	if _, stuck := stuckFiles.Load(p); stuck {
		return Meta{}, errStuck
	}
	c := make(chan result, 1)
	go func() { m, err := readMetaFile(p); c <- result{m, err} }()
	select {
	case r := <-c:
		return r.m, r.err
	case <-time.After(readTimeout):
		stuckFiles.Store(p, true) // don't wait for it again until the next start
		return Meta{}, errStuck
	}
}

// readGame reads what the file says about itself. PSP games in .cso files are
// listed even if that fails: nothing else uses that format, and the emulator
// can explain what is wrong when the game is opened.
func readGame(p string, st os.FileInfo) (m Meta, guess bool, err error) {
	if onlyInCloud(st) {
		err = errCloud // reading it would download it
	} else {
		m, err = readMetaSoon(p)
	}
	if err != nil && strings.EqualFold(filepath.Ext(p), ".cso") && st.Size() > 1<<20 {
		note(p, err)
		return Meta{System: "PSP"}, true, nil
	}
	if err != nil && !errors.Is(err, errFormat) {
		note(p, err)
	}
	return m, false, err
}

var (
	errStuck = errors.New("reading it took too long")
	errCloud = errors.New("only in the cloud")

	notesMu sync.Mutex
	notes   = map[string]string{}
)

// note keeps the reason a file couldn't be read, for data/scan.txt.
func note(p string, err error) {
	notesMu.Lock()
	defer notesMu.Unlock()
	notes[p] = err.Error()
}

func gameID(path string) string {
	h := sha1.Sum([]byte(filepath.Clean(path)))
	return hex.EncodeToString(h[:8])
}

const maxGames, maxDepth = 3000, 6

// scan finds PSP games below the given folders. Files that haven't changed
// since the previous scan aren't read again.
func scan(dirs []string, before []*Game) []*Game {
	known := map[string]*Game{}
	for _, g := range before {
		known[g.ID] = g
	}
	seen := map[string]*Game{}
	for _, root := range dirs {
		root = filepath.Clean(root)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if len(seen) >= maxGames {
				return fs.SkipAll
			}
			if d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				if p != root && (strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "$") ||
					strings.Count(rel, string(filepath.Separator)) >= maxDepth) {
					return fs.SkipDir
				}
				for _, sfo := range []string{filepath.Join(p, "PS3_GAME", "PARAM.SFO"), filepath.Join(p, "PARAM.SFO")} {
					st, err := os.Stat(sfo)
					if err != nil {
						continue
					}
					id := gameID(p)
					if g := known[id]; g != nil && g.modified == st.ModTime().UnixNano() {
						seen[id] = g
						return fs.SkipDir
					}
					if m, boot, err := ps3Game(p); err == nil {
						g := &Game{ID: id, Title: m.Title, DiscID: m.DiscID, System: "PS3", Kind: "FOLDER", Path: p, boot: boot,
							modified: st.ModTime().UnixNano(), icon: m.Icon, HasIcon: m.Icon != nil, HasBack: m.Back != nil}
						if g.Title == "" {
							g.Title = d.Name()
						}
						seen[id] = g
						return fs.SkipDir
					}
				}
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			switch ext {
			case ".iso", ".cso", ".chd", ".bin":
			case ".pbp":
				if !strings.EqualFold(d.Name(), "EBOOT.PBP") {
					return nil
				}
			default:
				return nil
			}
			st, err := d.Info()
			if err == nil && !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink != 0 {
				st, err = os.Stat(p)
			}
			if err != nil {
				return nil
			}
			if g := known[gameID(p)]; g != nil && !g.guess && g.Size == st.Size() && g.modified == st.ModTime().UnixNano() {
				seen[g.ID] = g
				return nil
			}
			m, guess, err := readGame(p, st)
			if err != nil {
				return nil // some other file, not a game
			}
			if m.System == "PS3" {
				m.Back, m.hasBack = nil, m.Back != nil // large: read when it's shown
			}
			if ext == ".pbp" && m.Icon == nil { // from the homebrew shelf
				b, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "ICON0.PNG"))
				m.Icon = asPNG(b)
			}
			g := &Game{ID: gameID(p), Title: m.Title, DiscID: m.DiscID, System: m.System, Path: p, guess: guess,
				Size: st.Size(), modified: st.ModTime().UnixNano(),
				Kind: strings.ToUpper(ext[1:]), icon: m.Icon, back: m.Back,
				HasIcon: m.Icon != nil, HasBack: m.Back != nil || m.hasBack}
			if g.Title == "" {
				if ext == ".pbp" {
					g.Title = filepath.Base(filepath.Dir(p))
				} else {
					g.Title = nameFrom(d.Name())
				}
			}
			seen[g.ID] = g
			return nil
		})
	}
	out := make([]*Game, 0, len(seen))
	for _, g := range seen {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		if a != b {
			return a < b
		}
		return out[i].Path < out[j].Path
	})
	return out
}
