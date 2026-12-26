package main

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Copies of the saves, in a folder that the player chose. Every copy is
// complete and has the date in its name, and the newest few are kept.

const (
	keepBackups = 5
	backupTime  = "2006-01-02 15.04.05"
	backupName  = "Pocket Harbor saves "
	backupMark  = "About this backup.txt"
)

var backupDir = regexp.MustCompile(`^Pocket Harbor saves (\d{4}-\d\d-\d\d \d\d\.\d\d\.\d\d)$`)

var errNoBackupDir = errors.New("The backup folder isn't there. Is its drive connected?")

// part is a file or folder that goes into a backup.
type part struct{ name, path string }

// saveParts lists what a backup holds. Call it with a.mu held.
func (a *App) saveParts() []part {
	psp, data := filepath.Join(a.stick(), "PSP"), filepath.Join(a.base, "data")
	parts := []part{
		{filepath.Join("PSP", "SAVEDATA"), filepath.Join(psp, "SAVEDATA")},
		{filepath.Join("PSP", "PPSSPP_STATE"), filepath.Join(psp, "PPSSPP_STATE")},
		{"resume", filepath.Join(data, "resume")},
		{"controls", filepath.Join(data, "controls")},
		{"controls.ini", filepath.Join(data, "controls.ini")},
	}
	for _, s := range shelf { // these write their saves next to the game
		for _, f := range s.saves {
			parts = append(parts, part{filepath.Join("Homebrew", s.Folder, f), filepath.Join(a.shelfDir(s), f)})
		}
	}
	return parts
}

// eachFile calls do for every file of the parts. Half-written files are skipped.
func eachFile(parts []part, do func(name, path string, st fs.FileInfo) error) error {
	for _, p := range parts {
		err := filepath.WalkDir(p.path, func(f string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() || strings.HasSuffix(f, ".tmp") {
				return nil
			}
			st, err := d.Info()
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(p.path, f)
			return do(filepath.Join(p.name, rel), f, st)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// signature changes when any of the files does. It is empty if there are none.
func signature(parts []part) (string, error) {
	h, n := sha1.New(), 0
	err := eachFile(parts, func(name, _ string, st fs.FileInfo) error {
		n++
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", name, st.Size(), st.ModTime().Unix())
		return nil
	})
	if n == 0 || err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(from, to string, when time.Time) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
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
	if err == nil {
		os.Chtimes(to, when, when)
	}
	return err
}

// writeBackup copies the parts to a new dated folder in dir. The folder only
// gets its real name once everything is in it.
func writeBackup(dir string, parts []part, now time.Time) (string, error) {
	to := filepath.Join(dir, backupName+now.Format(backupTime))
	tmp := to + ".part"
	if exists(to) {
		return to, nil
	}
	os.RemoveAll(tmp)
	err := eachFile(parts, func(name, path string, st fs.FileInfo) error {
		return copyFile(path, filepath.Join(tmp, name), st.ModTime())
	})
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, backupMark), []byte("Saves from Pocket Harbor, "+now.Format("January 2, 2006, 15:04")+
			".\r\nTo use them again, open Settings, Save backup in Pocket Harbor.\r\n"), 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.RemoveAll(tmp)
	}
	return to, err
}

type backup struct {
	Path string `json:"path"`
	Time int64  `json:"time"`
	Undo bool   `json:"undo"` // made just before a restore
}

// listBackups returns the finished backups in dir, newest first.
func listBackups(dir string) []backup {
	out := []backup{}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		m := backupDir.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || !exists(filepath.Join(dir, e.Name(), backupMark)) {
			continue
		}
		if t, err := time.ParseInLocation(backupTime, m[1], time.Local); err == nil {
			out = append(out, backup{Path: filepath.Join(dir, e.Name()), Time: t.Unix()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

func thinOut(dir string) {
	for i, b := range listBackups(dir) {
		if i >= keepBackups {
			os.RemoveAll(b.Path)
		}
	}
}

func (a *App) undoDir() string { return filepath.Join(a.base, "data", "before restoring") }

// backUp makes a copy if there is a folder for it and something changed since
// the last one, or if now is true.
func (a *App) backUp(always bool) error {
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	a.mu.Lock()
	dir, last, parts := a.set.BackupDir, a.set.BackupSig, a.saveParts()
	a.mu.Unlock()
	if dir == "" {
		return nil
	}
	err := func() error {
		if !exists(dir) {
			return errNoBackupDir
		}
		sig, err := signature(parts)
		if err != nil {
			return err
		}
		if sig == "" {
			if always {
				return errors.New("There are no saves to copy yet.")
			}
			return nil
		}
		if sig == last && !always && len(listBackups(dir)) > 0 {
			return nil
		}
		if _, err = writeBackup(dir, parts, time.Now()); err != nil {
			return fmt.Errorf("The backup didn't work: %w", err)
		}
		thinOut(dir)
		a.mu.Lock()
		defer a.mu.Unlock()
		a.set.BackupSig = sig
		return a.save()
	}()
	a.mu.Lock()
	a.backupErr = ""
	if err != nil {
		a.backupErr = err.Error()
	}
	a.mu.Unlock()
	return err
}

func (a *App) backups() []backup {
	a.mu.Lock()
	dir := a.set.BackupDir
	a.mu.Unlock()
	out := []backup{}
	if dir != "" {
		out = listBackups(dir)
	}
	for _, b := range listBackups(a.undoDir()) {
		b.Undo = true
		out = append(out, b)
	}
	return out
}

// restore puts the saves of a backup back. What it replaces is copied first.
func (a *App) restore(path string) error {
	known := false
	for _, b := range a.backups() {
		known = known || b.Path == path
	}
	if !known {
		return errors.New("That backup isn't there anymore.")
	}
	a.backupMu.Lock()
	defer a.backupMu.Unlock()
	a.mu.Lock()
	if a.running != "" || a.restoring {
		a.mu.Unlock()
		return errors.New("Close the game first.")
	}
	a.restoring = true // no game starts meanwhile
	parts := a.saveParts()
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.restoring = false; a.mu.Unlock() }()

	sig, err := signature(parts)
	if err != nil {
		return err
	}
	if sig != "" {
		if _, err := writeBackup(a.undoDir(), parts, time.Now()); err != nil {
			return fmt.Errorf("Nothing was changed, because your present saves couldn't be copied first: %w", err)
		}
	}
	// Copy everything next to its place before anything is swapped.
	type swap struct{ now, new, old string }
	var swaps []swap
	defer func() {
		for _, s := range swaps {
			os.RemoveAll(s.new)
		}
	}()
	for _, p := range parts {
		from := filepath.Join(path, p.name)
		st, err := os.Stat(from)
		// Without a spot to continue from, a later one must not hide these saves.
		empty := err != nil && p.name == "resume"
		if err != nil && !empty {
			continue
		}
		s := swap{p.path, p.path + ".restoring", p.path + ".replaced"}
		os.RemoveAll(s.new)
		swaps = append(swaps, s)
		err = nil
		if empty || st.IsDir() {
			err = os.MkdirAll(s.new, 0o755)
		}
		if err == nil {
			err = eachFile([]part{{"", from}}, func(name, f string, st fs.FileInfo) error {
				return copyFile(f, filepath.Join(s.new, name), st.ModTime())
			})
		}
		if err != nil {
			return fmt.Errorf("Nothing was changed, because the backup couldn't be read: %w", err)
		}
	}
	for i, s := range swaps {
		os.RemoveAll(s.old)
		err := os.Rename(s.now, s.old)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			if err = os.Rename(s.new, s.now); err != nil {
				os.Rename(s.old, s.now)
			}
		}
		if err != nil { // in use: put back what was already swapped
			for _, d := range swaps[:i] {
				os.RemoveAll(d.now)
				os.Rename(d.old, d.now)
			}
			return fmt.Errorf("Nothing was changed, because a save is in use: %w", err)
		}
	}
	for _, s := range swaps {
		os.RemoveAll(s.old)
	}
	thinOut(a.undoDir())
	return nil
}

// checkBackupDir refuses folders where the copies would end up in the saves, or
// the other way round. Call it with a.mu held.
func (a *App) checkBackupDir(dir string) error {
	real := func(p string) string {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	inside := func(p, dir string) bool {
		rel, err := filepath.Rel(real(dir), real(p))
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	for _, d := range []string{a.stick(), filepath.Join(a.base, "data"), filepath.Join(a.base, "System")} {
		if inside(dir, d) {
			return errors.New("Choose a folder outside your saves, best on another drive or in OneDrive.")
		}
	}
	return nil
}
