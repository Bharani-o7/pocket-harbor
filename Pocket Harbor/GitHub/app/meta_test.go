package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

var png = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 3000)...)

func sfo(kv ...string) []byte {
	var keys, data, idx []byte
	for i := 0; i < len(kv); i += 2 {
		e := make([]byte, 16)
		binary.LittleEndian.PutUint16(e, uint16(len(keys)))
		binary.LittleEndian.PutUint32(e[4:], uint32(len(kv[i+1])+1))
		binary.LittleEndian.PutUint32(e[12:], uint32(len(data)))
		idx, keys, data = append(idx, e...), append(keys, kv[i]+"\x00"...), append(data, kv[i+1]+"\x00"...)
	}
	h := make([]byte, 20)
	copy(h, "\x00PSF")
	binary.LittleEndian.PutUint32(h[8:], uint32(20+len(idx)))
	binary.LittleEndian.PutUint32(h[12:], uint32(20+len(idx)+len(keys)))
	binary.LittleEndian.PutUint32(h[16:], uint32(len(kv)/2))
	return bytes.Join([][]byte{h, idx, keys, data}, nil)
}

func rec(name string, sector, size int, dir bool) []byte {
	b := make([]byte, 33+len(name)+(len(name)+1)%2)
	b[0], b[32] = byte(len(b)), byte(len(name))
	binary.LittleEndian.PutUint32(b[2:], uint32(sector))
	binary.LittleEndian.PutUint32(b[10:], uint32(size))
	if dir {
		b[25] = 2
	}
	copy(b[33:], name)
	return b
}

func iso() []byte {
	img := make([]byte, 40*2048)
	pvd := img[16*2048:]
	copy(pvd, "\x01CD001")
	copy(pvd[156:], rec("\x00", 20, 2048, true))
	copy(img[20*2048:], rec("PSP_GAME", 21, 2048, true))
	s := sfo("DISC_ID", "TEST00001", "TITLE", "Test\nGame™")
	copy(img[21*2048:], bytes.Join([][]byte{rec("PARAM.SFO;1", 22, len(s), false), rec("ICON0.PNG", 23, len(png), false), rec("PIC1.PNG", 26, len(png), false)}, nil))
	copy(img[22*2048:], s)
	copy(img[23*2048:], png)
	copy(img[26*2048:], png)
	return img
}

func toCSO(img []byte) []byte {
	n := len(img) / 2048
	h := make([]byte, 24)
	copy(h, "CISO")
	binary.LittleEndian.PutUint64(h[8:], uint64(len(img)))
	binary.LittleEndian.PutUint32(h[16:], 2048)
	h[20] = 1
	idx, body := []byte{}, []byte{}
	for i := 0; i <= n; i++ {
		at := uint32(24 + 4*(n+1) + len(body))
		if i%5 == 0 {
			at |= 1 << 31
		}
		idx = binary.LittleEndian.AppendUint32(idx, at)
		if i == n {
			break
		}
		if b := img[i*2048 : (i+1)*2048]; i%5 == 0 {
			body = append(body, b...)
		} else {
			var z bytes.Buffer
			w, _ := flate.NewWriter(&z, 9)
			w.Write(b)
			w.Close()
			body = append(body, z.Bytes()...)
		}
	}
	return bytes.Join([][]byte{h, idx, body}, nil)
}

func chd(unit uint32, size uint64) []byte {
	b := make([]byte, 124)
	copy(b, "MComprHD")
	binary.BigEndian.PutUint32(b[12:], 5)
	binary.BigEndian.PutUint64(b[32:], size)
	binary.BigEndian.PutUint32(b[60:], unit)
	return b
}

func ps2ISO(cnf string) []byte {
	img := make([]byte, 24*2048)
	pvd := img[16*2048:]
	copy(pvd, "\x01CD001")
	copy(pvd[156:], rec("\x00", 20, 2048, true))
	copy(img[20*2048:], rec("SYSTEM.CNF;1", 21, len(cnf), false))
	copy(img[21*2048:], cnf)
	return img
}

func TestConsoles(t *testing.T) {
	d := t.TempDir()
	put := func(name string, b []byte) {
		p := filepath.Join(d, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	ps2 := ps2ISO("BOOT2 = cdrom0:\\SLUS_203.12;1\r\nVER = 1.00\r\n")
	var raw []byte
	for i := 0; i < len(ps2); i += 2048 {
		raw = append(append(append(raw, make([]byte, 24)...), ps2[i:i+2048]...), make([]byte, 280)...)
	}
	put("Dvd_Game (USA) [v1].iso", ps2)
	put("Cd Game.bin", raw)
	put("One.iso", ps2ISO("BOOT = cdrom:\\SLUS_000.01;1")) // PlayStation 1
	put("data.bin", make([]byte, 60000))
	put("Big.chd", chd(2048, 4<<30))
	put("Cd.chd", chd(2448, 600<<20))
	put("PS2/Small.chd", chd(2048, 900<<20))
	put("Umd.chd", chd(2048, 900<<20))
	put("Disc/PS3_GAME/PARAM.SFO", sfo("TITLE", "Disc Three", "TITLE_ID", "BLUS30443", "CATEGORY", "DG"))
	put("Disc/PS3_GAME/PIC1.PNG", png)
	put("Disc/PS3_GAME/USRDIR/EBOOT.BIN", []byte("x"))
	put("hdd/NPUB30001/PARAM.SFO", sfo("TITLE", "Net Three", "TITLE_ID", "NPUB30001", "CATEGORY", "HG"))
	put("hdd/NPUB30001/USRDIR/EBOOT.BIN", []byte("x"))
	put("hdd/BLUS30443/PARAM.SFO", sfo("TITLE", "Update", "TITLE_ID", "BLUS30443", "CATEGORY", "GD"))
	put("hdd/BLUS30443/USRDIR/EBOOT.BIN", []byte("x"))
	want := map[string]string{"Dvd Game": "PS2 SLUS20312", "Cd Game": "PS2 SLUS20312", "Big": "PS2 ", "Cd": "PS2 ", "Small": "PS2 ",
		"Umd": "PSP ", "Disc Three": "PS3 BLUS30443", "Net Three": "PS3 NPUB30001"}
	games := scan([]string{d}, nil)
	for range 2 { // the second pass uses what the first one found
		if len(games) != len(want) {
			t.Errorf("want %d games, got %d", len(want), len(games))
		}
		for _, g := range games {
			if got := g.System + " " + g.DiscID; want[g.Title] != got {
				t.Errorf("%q: got %q, want %q", g.Title, got, want[g.Title])
			}
			if g.System == "PS3" && !exists(g.boot) {
				t.Errorf("%q has no boot file", g.Title)
			}
			if (g.Title == "Disc Three") != g.HasBack {
				t.Errorf("%q: HasBack is %v", g.Title, g.HasBack)
			}
		}
		games = scan([]string{d}, games)
	}
}

func TestScan(t *testing.T) {
	d := t.TempDir()
	put := func(name string, b []byte) {
		p := filepath.Join(d, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, b, 0o644)
	}
	put("a/one.iso", iso())
	put("a/two.CSO", toCSO(iso()))
	put("linux.iso", append(make([]byte, 16*2048), append([]byte("\x01CD001"), make([]byte, 40000)...)...))
	put("junk.cso", []byte("CISO"))
	put("Racer.chd", chd(2048, 900<<20))
	put("x/EBOOT.PBP", []byte("not a pbp"))
	got := scan([]string{d, filepath.Join(d, "a")}, nil)
	if len(got) != 3 {
		t.Fatalf("want 3 games, got %d", len(got))
	}
	if got[0].Title != "Racer" {
		t.Errorf("chd title %q", got[0].Title)
	}
	for _, g := range got[1:] {
		if g.Title != "Test Game™" || g.DiscID != "TEST00001" || !bytes.Equal(g.icon, png) || !bytes.Equal(g.back, png) {
			t.Errorf("bad metadata for %s: %q %q icon %d back %d", g.Path, g.Title, g.DiscID, len(g.icon), len(g.back))
		}
	}
}

func TestRescan(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "a.iso"), iso(), 0o644)
	os.WriteFile(filepath.Join(d, "b.iso"), iso(), 0o644)
	first := scan([]string{d}, nil)
	os.Remove(filepath.Join(d, "b.iso"))
	os.WriteFile(filepath.Join(d, "c.iso"), iso(), 0o644)
	next := scan([]string{d}, first)
	if len(first) != 2 || len(next) != 2 || next[0] != first[0] || filepath.Base(next[1].Path) != "c.iso" {
		t.Fatalf("rescan got %d then %d games", len(first), len(next))
	}
}

// Damaged files must be skipped, never crash the app.
func TestDamaged(t *testing.T) {
	for _, src := range [][]byte{iso(), toCSO(iso()), sfo("TITLE", "x")} {
		for i := 0; i < len(src); i += 1 + len(src)/4000 {
			b := bytes.Clone(src)
			b[i] ^= 0xff
			r := bytes.NewReader(b)
			readISO(r)
			parseSFO(b)
			if c, err := newCSO(r); err == nil {
				readISO(c)
			}
		}
	}
}
