// Pocket Harbor: a console-style home menu for PSP games, played with
// HarborCore, our build of the PPSSPP emulator. It also starts PS2 and PS3 games
// in PCSX2 and RPCS3.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var ui embed.FS

type Play struct {
	Last    int64 `json:"last"`
	Seconds int64 `json:"seconds"`
}

type Settings struct {
	Folders   []string          `json:"folders"`
	SaveDir   string            `json:"saveDir"`
	Scale     int               `json:"resolution"`
	Sound     bool              `json:"sound"`
	Theme     string            `json:"theme"`
	Emulators map[string]string `json:"emulators,omitempty"` // folders picked for PCSX2 and RPCS3
	PlainGTA  bool              `json:"plainGTA"`            // the PSP's own buttons in GTA games too
	Controls  int               `json:"controls"`            // which default keys controls.ini started from
	Shortcut  bool              `json:"shortcut"`            // the desktop shortcut was made once
	NoResume  bool              `json:"noResume,omitempty"`  // games start from the beginning
	NoRewind  bool              `json:"noRewind,omitempty"`
	BackupDir string            `json:"backupDir,omitempty"`
	BackupSig string            `json:"backupSig,omitempty"` // what the last backup held
	Plays     map[string]*Play  `json:"plays"`
}

type App struct {
	mu, scanMu          sync.Mutex
	base, engine, token string
	host                string
	set                 Settings
	games               []*Game
	running             string
	engineErr, lastErr  string
	ready               bool
	windows             int               // open menu windows
	leftAt              time.Time         // when the last one went away
	consoleExe          map[string]string // where PCSX2 and RPCS3 are
	backupMu            sync.Mutex        // taken before mu; held while saves are copied
	restoring           bool
	backupErr, shelfErr string
	loading             map[string]int64 // bytes of the homebrew that is downloading
	quit                chan struct{}
	quitOnce            sync.Once
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func (a *App) settingsFile() string { return filepath.Join(a.base, "data", "settings.json") }

func (a *App) load() {
	a.set = Settings{Sound: true, Theme: "midnight", Scale: 8}
	if b, err := os.ReadFile(a.settingsFile()); err == nil {
		json.Unmarshal(b, &a.set)
	}
	if a.set.Plays == nil {
		a.set.Plays = map[string]*Play{}
	}
}

// newControls brings keys saved by an older version up to date: the ones from
// before version 2 are put aside, later ones get a key for rewind.
func (a *App) newControls() {
	const current = 3
	if a.set.Controls >= current {
		return
	}
	keys := filepath.Join(a.base, "data", "controls.ini")
	if a.set.Controls < 2 {
		if err := os.Rename(keys, strings.TrimSuffix(keys, ".ini")+"-old.ini"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return // in use: try again next time
		}
	} else if b, err := os.ReadFile(keys); err == nil {
		if ini := addRewind(string(b)); ini != string(b) && os.WriteFile(keys, []byte(ini), 0o644) != nil {
			return
		}
	}
	a.set.Controls = current
	a.save()
}

// save must be called with the lock held.
func (a *App) save() error {
	b, _ := json.MarshalIndent(a.set, "", "  ")
	f := a.settingsFile()
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(f+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

func (a *App) gamesDir() string { return filepath.Join(a.base, "Games") }

func (a *App) rescan() {
	a.mu.Lock()
	dirs := append([]string{a.gamesDir()}, a.set.Folders...)
	found := map[string]string{}
	for system := range consoles {
		found[system] = a.findConsole(system)
	}
	a.consoleExe = found
	if exe := found["PS3"]; exe != "" { // games installed in RPCS3
		dirs = append(dirs, filepath.Join(filepath.Dir(exe), "dev_hdd0", "game"), filepath.Join(filepath.Dir(exe), "games"))
	}
	a.mu.Unlock()
	a.scanMu.Lock()
	defer a.scanMu.Unlock()
	// Only rescan writes a.games, under scanMu. What the first folders hold is
	// shown while the rest are read.
	before := a.games
	for i := range dirs {
		g := scan(dirs[:i+1], before)
		if i < len(dirs)-1 {
			if len(g) <= len(before) {
				continue
			}
			before = g
		}
		a.mu.Lock()
		a.games = g
		a.mu.Unlock()
	}
	a.writeNotes(dirs)
}

// writeNotes leaves a list of what was looked at, to find out why a game is missing.
func (a *App) writeNotes(dirs []string) {
	var b strings.Builder
	for _, d := range dirs {
		fmt.Fprintf(&b, "folder  %s\n", d)
	}
	for _, g := range a.games {
		fmt.Fprintf(&b, "%s  %s  %s\n", g.System, g.Path, g.Title)
	}
	notesMu.Lock()
	for p, why := range notes {
		fmt.Fprintf(&b, "problem  %s: %s\n", p, why)
	}
	clear(notes)
	notesMu.Unlock()
	os.WriteFile(filepath.Join(a.base, "data", "scan.txt"), []byte(b.String()), 0o644)
}

// tidy brings saves over from versions that ran the official PPSSPP, and
// then removes that copy of it.
func (a *App) tidy() {
	old, saves := filepath.Join(a.base, "engine"), a.savesDir()
	if stick := filepath.Join(old, "memstick"); exists(filepath.Join(stick, "PSP")) && !exists(saves) {
		if os.Rename(stick, saves) != nil {
			return // still in use: try again next time
		}
		os.RemoveAll(filepath.Join(saves, "PSP", "SYSTEM")) // its settings and caches, not saves
	}
	os.MkdirAll(saves, 0o755)
	if exists(filepath.Join(old, "PPSSPPWindows64.exe")) && !exists(filepath.Join(old, "memstick", "PSP")) {
		os.RemoveAll(old)
	}
	for _, dir := range []string{a.base, filepath.Join(a.base, "System")} {
		os.Remove(filepath.Join(dir, "PPSSPP-v2.0.2-Windows-x64.zip"))
	}
}

func (a *App) savesDir() string { return filepath.Join(a.base, "Saves") }

// findEngine checks that the emulator is where it belongs.
func (a *App) findEngine() error {
	a.engine = filepath.Join(a.base, "System", "core", engineExe)
	if e := os.Getenv("POCKET_HARBOR_ENGINE"); e != "" {
		a.engine = e
	}
	if !exists(a.engine) {
		return errors.New("The emulator is missing. Extract the whole Pocket Harbor folder again, including System.")
	}
	return nil
}

// run starts a game where it was left, or from the beginning if fresh is true.
// With no game it opens the emulator's own settings.
func (a *App) run(id string, fresh bool) error {
	a.mu.Lock()
	g := a.find(id)
	if id != "" && (g == nil || !exists(g.Path)) {
		a.mu.Unlock()
		return errors.New("That game file is gone. Rescan your library.")
	}
	if g != nil && g.System != "PSP" {
		exe, path := a.consoleExe[g.System], g.Path
		if g.boot != "" {
			path = g.boot
		}
		a.mu.Unlock()
		if exe == "" {
			return errors.New(consoles[g.System].Name + " games need " + consoles[g.System].Emulator + ". Set it up in Settings.")
		}
		c := exec.Command(exe, append(append([]string{}, consoles[g.System].args...), path)...)
		c.Dir = filepath.Dir(exe)
		return a.start(c, g.Title, id, true)
	}
	if !a.ready {
		a.mu.Unlock()
		return errors.New("The emulator isn't ready yet.")
	}
	stick := a.stick()
	// The emulator's settings stay with the app, so every game gets the same
	// controls wherever its saves are.
	args := []string{"--memstick=" + stick, "--config=" + filepath.Join(a.base, "data", "emulator.ini"),
		"--controlconfig=" + filepath.Join(a.base, "data", "controls.ini")}
	label := "Emulator settings"
	if g != nil {
		label = g.Title
		args = append(args, "--pause-menu-exit")
		if a.set.Scale > 0 {
			args = append(args, "--resolution-scale="+strconv.Itoa(a.set.Scale))
		}
		args = append(args, "--fullscreen", g.Path)
	} else {
		args = append(args, "--pause-menu-exit", "--fullscreen", "--start-screen=gamesettings")
	}
	c := exec.Command(a.engine, args...)
	c.Dir = filepath.Dir(a.engine)
	// The game opens inside the menu's window.
	c.Env = append(os.Environ(), "HARBOR_WINDOW="+strconv.FormatUint(uint64(menuWindow()), 10))
	if g != nil {
		c.Env = append(c.Env, "HARBOR_PICTURES="+a.picturesDir(g), "HARBOR_REPORT="+filepath.Join(a.base, "data", "gta-controls.txt"))
		c.Env = append(c.Env, a.gameEnv(g, fresh)...)
		if a.set.PlainGTA {
			c.Env = append(c.Env, "HARBOR_PC_CONTROLS=0")
		}
	}
	a.mu.Unlock()
	return a.start(c, label, id, false)
}

// start runs an emulator and keeps track of it until it closes.
func (a *App) start(c *exec.Cmd, label, id string, pictures bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running != "" {
		return errors.New("A game is already running.")
	}
	if a.restoring {
		return errors.New("Your saves are being put back. Try again in a moment.")
	}
	if err := c.Start(); err != nil {
		return errors.New("The emulator didn't start: " + err.Error())
	}
	a.running, a.lastErr = label, ""
	start := time.Now()
	if id != "" {
		a.play(id).Last = start.Unix()
		a.save()
	}
	done := make(chan struct{})
	if g := a.find(id); pictures && g != nil {
		go takePictures(uint32(c.Process.Pid), a.picturesDir(g), done)
	}
	clock := playClock{start}
	go func() { // keep the time even if the PC is switched off during a game
		for id != "" {
			select {
			case <-done:
				return
			case now := <-time.After(tick):
				a.mu.Lock()
				if a.running != "" {
					a.play(id).Seconds += clock.add(now)
					a.save()
				}
				a.mu.Unlock()
			}
		}
	}()
	go func() {
		err := c.Wait()
		go a.backUp(false) // it starts once this has let go of the lock
		a.mu.Lock()
		defer a.mu.Unlock()
		close(done)
		a.running = ""
		if !a.leftAt.IsZero() {
			a.leftAt = time.Now()
		}
		focusWindow()
		if id != "" {
			a.play(id).Seconds += clock.add(time.Now())
			a.save()
		}
		if err != nil && time.Since(start) < 10*time.Second {
			a.lastErr = "The emulator closed straight away (" + err.Error() + ")."
		}
	}()
	return nil
}

func (a *App) find(id string) *Game {
	for _, g := range a.games {
		if g.ID == id {
			return g
		}
	}
	return nil
}

func (a *App) play(id string) *Play {
	p := a.set.Plays[id]
	if p == nil {
		p = &Play{}
		a.set.Plays[id] = p
	}
	return p
}

func (a *App) state(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	names := func(dir string) map[string]bool {
		out := map[string]bool{}
		es, _ := os.ReadDir(filepath.Join(a.base, "data", dir))
		for _, e := range es {
			out[strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))] = !strings.HasSuffix(e.Name(), ".tmp")
		}
		return out
	}
	resume, controls := names("resume"), names("controls")
	list := make([]Game, 0, len(a.games))
	for _, g := range a.games {
		c := *g
		if p := a.set.Plays[g.ID]; p != nil {
			c.LastPlay, c.Seconds = p.Last, p.Seconds
		}
		if g.System == "PSP" {
			c.Resume, c.OwnControls = resume[gameKey(g)] && !a.set.NoResume, controls[gameKey(g)]
		}
		list = append(list, c)
	}
	s := a.set
	reply(w, map[string]any{"games": list, "running": a.running, "ready": a.ready, "engineError": a.engineErr,
		"lastError": a.lastErr, "gamesDir": a.gamesDir(), "folders": append([]string{}, s.Folders...),
		"saveDir": s.SaveDir, "scale": s.Scale, "sound": s.Sound, "theme": s.Theme, "plainGTA": s.PlainGTA, "consoles": a.consoleExe,
		"resume": !s.NoResume, "rewind": !s.NoRewind, "backupDir": s.BackupDir, "backupError": a.backupErr,
		"shelf": a.shelfState(), "shelfError": a.shelfErr})
}

// alive stays open for as long as the menu window does, which tells the app
// when to stop. The browser process can't be used for that: Edge often hands
// the window to another process and exits straight away.
func (a *App) alive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, ": hello\n\n")
	http.NewResponseController(w).Flush()
	a.mu.Lock()
	a.windows++
	a.mu.Unlock()
	select {
	case <-r.Context().Done():
	case <-a.quit:
	}
	a.mu.Lock()
	a.windows--
	a.leftAt = time.Now()
	a.mu.Unlock()
}

// waitForWindow returns once the menu is closed, or says it never opened.
func (a *App) waitForWindow() (opened bool) {
	started := time.Now()
	for {
		select {
		case <-a.quit:
			return true
		case <-time.After(500 * time.Millisecond):
		}
		a.mu.Lock()
		gone := a.windows == 0 && a.running == ""
		left := a.leftAt
		a.mu.Unlock()
		if gone && left.IsZero() && time.Since(started) > 90*time.Second {
			return false
		}
		if gone && !left.IsZero() && time.Since(left) > 6*time.Second {
			return true
		}
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

type request struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (a *App) apply(r request) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	isDir := func(p string) bool { st, err := os.Stat(p); return filepath.IsAbs(p) && err == nil && st.IsDir() }
	switch r.Key {
	case "addFolder":
		if !isDir(r.Value) {
			return errors.New("That folder can't be opened.")
		}
		p := filepath.Clean(r.Value)
		for _, f := range a.set.Folders {
			if f == p {
				return nil
			}
		}
		a.set.Folders = append(a.set.Folders, p)
	case "removeFolder":
		keep := []string{}
		for _, f := range a.set.Folders {
			if f != r.Value {
				keep = append(keep, f)
			}
		}
		a.set.Folders = keep
	case "saveDir":
		if r.Value != "" && !isDir(r.Value) {
			return errors.New("That folder can't be opened.")
		}
		a.set.SaveDir = r.Value
	case "emulatorPS2", "emulatorPS3":
		system := strings.TrimPrefix(r.Key, "emulator")
		if !exists(filepath.Join(r.Value, consoles[system].Exe)) {
			return errors.New(consoles[system].Exe + " isn't in that folder.")
		}
		if a.set.Emulators == nil {
			a.set.Emulators = map[string]string{}
		}
		a.set.Emulators[system] = r.Value
	case "scale":
		n, err := strconv.Atoi(r.Value)
		if err != nil || n < 1 || n > 10 {
			return errors.New("Unknown resolution.")
		}
		a.set.Scale = n
	case "resume":
		a.set.NoResume = r.Value != "true"
	case "rewind":
		a.set.NoRewind = r.Value != "true"
	case "backupDir":
		if r.Value != "" {
			if !isDir(r.Value) {
				return errors.New("That folder can't be opened.")
			}
			if err := a.checkBackupDir(r.Value); err != nil {
				return err
			}
		}
		a.set.BackupDir, a.set.BackupSig, a.backupErr = r.Value, "", ""
	case "sound":
		a.set.Sound = r.Value == "true"
	case "plainGTA":
		a.set.PlainGTA = r.Value == "true"
	case "theme":
		a.set.Theme = r.Value
	default:
		return errors.New("Unknown setting.")
	}
	return a.save()
}

func (a *App) action(w http.ResponseWriter, r *http.Request) {
	var q request
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&q) != nil {
		http.Error(w, "bad request", 400)
		return
	}
	var err error
	switch r.PathValue("do") {
	case "launch":
		if q.ID == "" {
			err = errors.New("No game chosen.")
		} else {
			err = a.run(q.ID, q.Value == "fresh")
		}
	case "engine":
		err = a.run("", false)
	case "set":
		if err = a.apply(q); err == nil && (strings.HasSuffix(q.Key, "Folder") || strings.HasPrefix(q.Key, "emulator")) {
			a.rescan()
		}
		if err == nil && q.Key == "backupDir" && q.Value != "" {
			go a.backUp(false)
		}
	case "backup":
		err = a.backUp(true)
	case "restore":
		err = a.restore(q.Value)
	case "download":
		err = a.startDownload(q.ID)
	case "usualControls":
		a.mu.Lock()
		if g := a.find(q.ID); g != nil && a.running == "" {
			if err = os.Remove(a.controlsOf(g)); errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		a.mu.Unlock()
	case "console":
		if _, ok := consoles[q.ID]; !ok {
			err = errors.New("Unknown console.")
		} else {
			err = a.openConsole(q.ID)
		}
	case "getConsole":
		if c, ok := consoles[q.ID]; ok {
			err = openSite(c.Site)
		}
	case "openFolder":
		if q.Value == "" {
			q.Value = a.gamesDir()
			os.MkdirAll(q.Value, 0o755)
		}
		if st, e := os.Stat(q.Value); e != nil || !filepath.IsAbs(q.Value) || !st.IsDir() {
			err = errors.New("That folder can't be opened.")
		} else {
			err = openFolder(q.Value)
		}
	case "rescan":
		a.rescan()
	case "quit":
		a.quitOnce.Do(func() { close(a.quit) })
	default:
		http.NotFound(w, r)
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	reply(w, map[string]string{"error": msg})
}

func (a *App) art(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	g := a.find(r.PathValue("id"))
	a.mu.Unlock()
	var b []byte
	if g != nil {
		b = g.icon
		if r.PathValue("kind") == "back" {
			b = g.back
			if g.HasBack && b == nil {
				if g.boot != "" {
					m, _, _ := ps3Game(g.Path)
					b = m.Back
				} else if m, err := readMeta(g.Path); err == nil {
					b = m.Back
				}
			}
		}
	}
	if b == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Write(b)
}

// browse lists folders so one can be picked with a controller.
func (a *App) browse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	type item struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	type file struct {
		Name string `json:"name"`
		What string `json:"what"`
	}
	items, files := []item{}, []file{}
	if p == "" {
		if h, err := os.UserHomeDir(); err == nil {
			for _, n := range []string{"Desktop", "Documents", "Downloads", "Saved Games"} {
				if d := filepath.Join(h, n); exists(d) {
					items = append(items, item{n, d})
				}
				if d := filepath.Join(h, "OneDrive", n); exists(d) { // a PC can have both
					items = append(items, item{n + " in OneDrive", d})
				}
			}
			items = append(items, item{"Home folder", h})
		}
		for _, d := range roots() {
			items = append(items, item{d, d})
		}
		reply(w, map[string]any{"path": "", "items": items})
		return
	}
	es, err := os.ReadDir(p)
	if err != nil {
		reply(w, map[string]any{"path": p, "items": items, "error": "Windows won't open that folder."})
		return
	}
	for _, e := range es {
		full := filepath.Join(p, e.Name())
		dir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			st, err := os.Stat(full)
			dir = err == nil && st.IsDir()
		}
		if dir && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "$") {
			items = append(items, item{e.Name(), full})
		} else if !dir && len(files) < 100 {
			if st, err := e.Info(); err == nil {
				if what := describeFile(full, st); what != "" {
					files = append(files, file{e.Name(), what})
				}
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	reply(w, map[string]any{"path": p, "items": items, "files": files})
}

// guard keeps other web pages and programs from driving the app.
func (a *App) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != a.host {
			http.Error(w, "forbidden", 403)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path == "/start" && r.URL.Query().Get("t") == a.token {
			http.SetCookie(w, &http.Cookie{Name: "harbor", Value: a.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		if c, err := r.Cookie("harbor"); err != nil || c.Value != a.token {
			http.Error(w, "Open Pocket Harbor from its own icon.", 403)
			return
		}
		if o := r.Header.Get("Origin"); r.Method == "POST" && o != "http://"+a.host {
			http.Error(w, "forbidden", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		fatal(err.Error())
	}
	if focusWindow() { // already open
		return
	}
	a := &App{base: filepath.Dir(exe), quit: make(chan struct{})}
	if b := os.Getenv("POCKET_HARBOR_HOME"); b != "" {
		a.base = b
	}
	if err := os.MkdirAll(a.gamesDir(), 0o755); err != nil {
		fatal("Pocket Harbor can't write to its own folder. Move the folder somewhere like Documents and try again.")
	}
	a.tidy()
	a.load()
	a.newControls()
	if addShortcuts(exe, !a.set.Shortcut) == nil && !a.set.Shortcut {
		a.set.Shortcut = true
		a.save()
	}
	var key [24]byte
	rand.Read(key[:])
	a.token = hex.EncodeToString(key[:])
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fatal(err.Error())
	}
	a.host = ln.Addr().String()

	mux := http.NewServeMux()
	files := http.FileServerFS(ui)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { r.URL.Path = "/ui/"; files.ServeHTTP(w, r) })
	mux.Handle("GET /ui/", files)
	mux.HandleFunc("GET /api/state", a.state)
	mux.HandleFunc("GET /api/alive", a.alive)
	mux.HandleFunc("GET /api/browse", a.browse)
	mux.HandleFunc("GET /api/search", a.search)
	mux.HandleFunc("GET /art/{id}/{kind}", a.art)
	mux.HandleFunc("GET /api/pictures/{id}", a.pictures)
	mux.HandleFunc("GET /picture/{id}/{name}", a.picture)
	mux.HandleFunc("GET /api/backups", func(w http.ResponseWriter, _ *http.Request) { reply(w, a.backups()) })
	mux.HandleFunc("GET /shelf/{id}", a.shelfPicture)
	mux.HandleFunc("POST /api/{do}", a.action)
	go http.Serve(ln, a.guard(mux))

	go a.rescan()
	go a.backUp(false)
	go func() {
		err := a.findEngine()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.ready = err == nil
		if err != nil {
			a.engineErr = err.Error()
		}
	}()

	url := "http://" + a.host + "/start?t=" + a.token
	if os.Getenv("POCKET_HARBOR_NO_WINDOW") != "" {
		println(url)
		<-a.quit
		a.backupMu.Lock()
		return
	}
	b := browserPath()
	if b == "" {
		fatal("Pocket Harbor needs Microsoft Edge or Google Chrome to show its menu.")
	}
	args := []string{"--app=" + url, "--user-data-dir=" + filepath.Join(a.base, "data", "window"),
		"--no-first-run", "--no-default-browser-check", "--disable-sync", "--autoplay-policy=no-user-gesture-required",
		"--start-fullscreen", "--window-size=1280,720"}
	if runtime.GOOS == "linux" {
		args = append(args, "--no-sandbox")
	}
	win := exec.Command(b, args...)
	if err := win.Start(); err != nil {
		fatal("The menu window didn't open: " + err.Error())
	}
	go win.Wait()
	if !a.waitForWindow() {
		fatal("The menu window didn't open. Close any Pocket Harbor windows and try again.")
	}
	time.Sleep(200 * time.Millisecond) // let the last reply reach the page
	closeWindow()
	a.backupMu.Lock() // let a backup finish
}
