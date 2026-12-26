package main

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// PS2 and PS3 games run in their own emulators, PCSX2 and RPCS3. They aren't
// part of Pocket Harbor: people install the official ones and we start them.
type console struct {
	Name, Emulator, Exe, Site string
	args                      []string // before the game's path
}

var consoles = map[string]console{
	"PS2": {"PS2", "PCSX2", "pcsx2-qt.exe", "https://pcsx2.net/downloads", []string{"-batch", "-nogui", "-fullscreen", "--"}},
	"PS3": {"PS3", "RPCS3", "rpcs3.exe", "https://rpcs3.net/download", []string{"--no-gui", "--fullscreen"}},
}

// findConsole returns the emulator's program, or "". A folder picked in the
// settings wins over the usual places. Call it with a.mu held.
func (a *App) findConsole(system string) string {
	c := consoles[system]
	if dir := a.set.Emulators[system]; dir != "" {
		if p := filepath.Join(dir, c.Exe); exists(p) {
			return p
		}
	}
	name := strings.ToLower(c.Emulator)
	dirs := []string{a.base, filepath.Dir(a.base), filepath.Join(a.base, "System")}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA", "SystemDrive"} {
		if v := os.Getenv(env); v != "" {
			dirs = append(dirs, v+string(filepath.Separator), filepath.Join(v, "Programs"))
		}
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, h)
		for _, n := range []string{"Desktop", "Downloads", "Documents", "Games"} {
			dirs = append(dirs, filepath.Join(h, n), filepath.Join(h, "OneDrive", n))
		}
	}
	for _, d := range dirs {
		es, _ := os.ReadDir(d)
		for _, e := range es {
			if !e.IsDir() || !strings.Contains(strings.ToLower(e.Name()), name) {
				continue
			}
			// Archives often unpack to a folder inside a folder of the same name.
			for _, pattern := range []string{c.Exe, filepath.Join("*", c.Exe)} {
				if m, _ := filepath.Glob(filepath.Join(d, e.Name(), pattern)); len(m) > 0 {
					return m[0]
				}
			}
		}
	}
	return ""
}

// openConsole opens the emulator itself, for its settings and first set-up.
func (a *App) openConsole(system string) error {
	a.mu.Lock()
	exe := a.consoleExe[system]
	a.mu.Unlock()
	if exe == "" {
		return errors.New(consoles[system].Emulator + " isn't on this PC yet.")
	}
	c := exec.Command(exe)
	c.Dir = filepath.Dir(exe)
	return a.start(c, consoles[system].Emulator, "", false)
}

// ps3Game reads a game folder: a disc copy (with PS3_GAME) or an installed game.
func ps3Game(dir string) (Meta, string, error) {
	in := filepath.Join(dir, "PS3_GAME")
	if !exists(filepath.Join(in, "PARAM.SFO")) {
		in = dir
	}
	boot := filepath.Join(in, "USRDIR", "EBOOT.BIN")
	sfo, err := os.ReadFile(filepath.Join(in, "PARAM.SFO"))
	if err != nil || !exists(boot) {
		return Meta{}, "", errFormat
	}
	m := parseSFO(sfo)
	if m.Category == "GD" { // an update for a disc game, not a game
		return Meta{}, "", errFormat
	}
	m.System = "PS3"
	icon, _ := os.ReadFile(filepath.Join(in, "ICON0.PNG"))
	back, _ := os.ReadFile(filepath.Join(in, "PIC1.PNG"))
	m.Icon, m.Back = asPNG(icon), asPNG(back)
	return m, boot, nil
}

var ps2Boot = regexp.MustCompile(`(?i)BOOT2\s*=\s*cdrom0?:\\*([^;\s]+)`)
var ps2Serial = regexp.MustCompile(`^([A-Z]{4})_([0-9]{3})\.([0-9]{2})$`)

func readPS2(r io.ReaderAt, cnf isoEntry) (Meta, error) {
	b, err := readAt(r, cnf.off, min(cnf.size, 4096))
	if err != nil {
		return Meta{}, errFormat
	}
	boot := ps2Boot.FindSubmatch(b)
	if boot == nil { // a PlayStation 1 disc says BOOT
		return Meta{}, errFormat
	}
	m := Meta{System: "PS2"}
	if id := ps2Serial.FindStringSubmatch(strings.ToUpper(string(boot[1]))); id != nil {
		m.DiscID = id[1] + id[2] + id[3]
	}
	return m, nil
}

// rawCD shows the 2048 data bytes of each 2352-byte CD sector.
type rawCD struct {
	r      io.ReaderAt
	header int64
}

func (c rawCD) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		in := off % 2048
		want := min(int64(len(p)-n), 2048-in)
		k, err := c.r.ReadAt(p[n:n+int(want)], off/2048*2352+c.header+in)
		n, off = n+k, off+int64(k)
		if int64(k) < want {
			return n, err
		}
	}
	return n, nil
}

func readBin(f io.ReaderAt) (Meta, error) {
	for _, header := range []int64{24, 16} {
		if m, err := readISO(rawCD{f, header}); err == nil && m.System == "PS2" {
			return m, nil
		}
	}
	return Meta{}, errFormat
}

// readCHD can't look inside, so it goes by the size, the kind of disc and the name.
func readCHD(f io.ReaderAt, path string) (Meta, error) {
	h, err := readAt(f, 0, 64)
	if err != nil || string(h[:8]) != "MComprHD" {
		return Meta{}, errFormat
	}
	m := Meta{System: "PSP"}
	if binary.BigEndian.Uint32(h[12:]) == 5 {
		size, unit := binary.BigEndian.Uint64(h[32:]), binary.BigEndian.Uint32(h[60:])
		const largestUMD = 1900 << 20
		if unit != 2048 || size > largestUMD {
			m.System = "PS2"
		}
	}
	if strings.Contains(strings.ToLower(filepath.Join(filepath.Base(filepath.Dir(path)), filepath.Base(path))), "ps2") {
		m.System = "PS2"
	}
	return m, nil
}

var tags = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]`)

// nameFrom makes a title from a file name such as "Some_Game (USA) [v1.1].iso".
func nameFrom(file string) string {
	n := strings.TrimSuffix(file, filepath.Ext(file))
	if t := strings.TrimSpace(tags.ReplaceAllString(strings.ReplaceAll(n, "_", " "), "")); t != "" {
		return t
	}
	return n
}
