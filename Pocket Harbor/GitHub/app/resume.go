package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// What belongs to one game: its own keys, and the spot where it was left.

// gameKey names the files of g. Discs keep theirs when the file moves.
// Homebrew IDs aren't unique, so those use the path.
func gameKey(g *Game) string {
	if g.Kind != "PBP" && plainID.MatchString(g.DiscID) {
		return g.DiscID
	}
	return g.ID
}

func (a *App) controlsOf(g *Game) string {
	return filepath.Join(a.base, "data", "controls", gameKey(g)+".ini")
}

func (a *App) resumeOf(g *Game) string {
	return filepath.Join(a.base, "data", "resume", gameKey(g)+".ppst")
}

// stick is the folder that holds PSP\SAVEDATA. Call it with a.mu held.
func (a *App) stick() string {
	if a.set.SaveDir != "" {
		return a.set.SaveDir
	}
	return a.savesDir()
}

// savedLater is true if the game's own save was written after the resume file.
// That happens when the game or the PC crashed: the older spot would hide the save.
func savedLater(resume, stick, disc string) bool {
	st, err := os.Stat(resume)
	if err != nil || !plainID.MatchString(disc) {
		return false
	}
	dirs, _ := os.ReadDir(filepath.Join(stick, "PSP", "SAVEDATA"))
	later := false
	for _, d := range dirs {
		if !strings.HasPrefix(d.Name(), disc) {
			continue
		}
		filepath.WalkDir(filepath.Join(stick, "PSP", "SAVEDATA", d.Name()), func(_ string, f fs.DirEntry, err error) error {
			if err == nil && !f.IsDir() {
				if s, err := f.Info(); err == nil && s.ModTime().After(st.ModTime()) {
					later = true
				}
			}
			return nil
		})
	}
	return later
}

// gameEnv tells the emulator where g keeps its things. Call it with a.mu held.
func (a *App) gameEnv(g *Game, fresh bool) []string {
	env := []string{"HARBOR_GAME_CONTROLS=" + a.controlsOf(g)}
	os.MkdirAll(filepath.Dir(a.controlsOf(g)), 0o755)
	if !a.set.NoRewind {
		env = append(env, "HARBOR_REWIND=2")
	}
	if a.set.NoResume {
		return env
	}
	file := a.resumeOf(g)
	os.MkdirAll(filepath.Dir(file), 0o755)
	env = append(env, "HARBOR_RESUME="+file, "HARBOR_CONTINUE_LATER=1")
	if !fresh && exists(file) && (g.Kind == "PBP" || !savedLater(file, a.stick(), g.DiscID)) {
		env = append(env, "HARBOR_CONTINUE=1")
	}
	return env
}

// playClock counts the time a game is open. A long gap means the PC slept.
type playClock struct{ last time.Time }

const tick = time.Minute

func (c *playClock) add(now time.Time) int64 {
	d := now.Round(0).Sub(c.last.Round(0)) // the clock on the wall, which also runs during sleep
	if d < 0 || d > 2*tick {
		d = 0
	}
	d = d.Truncate(time.Second)
	if d == 0 {
		c.last = now
	} else {
		c.last = c.last.Add(d)
	}
	return int64(d / time.Second)
}

var rewindLine, keyB = regexp.MustCompile(`(?m)^Rewind[ \t]*=[ \t]*(\r?)$`), regexp.MustCompile(`(?m)[ =,:]1-30(\D|$)`)

// addRewind gives rewind the B key in a list of keys from before it had one,
// unless B already does something else.
func addRewind(ini string) string {
	if keyB.MatchString(ini) {
		return ini
	}
	return rewindLine.ReplaceAllString(ini, "Rewind = 1-30$1")
}
