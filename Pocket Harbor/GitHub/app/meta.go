package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Meta is what a game file says about itself.
type Meta struct {
	System        string // PSP, PS2 or PS3
	Title, DiscID string
	Category      string // PS3: what kind of folder it is
	Icon, Back    []byte
	hasBack       bool
}

const maxArt = 8 << 20

var errFormat = errors.New("unrecognised game file")

func readAt(r io.ReaderAt, off, n int64) ([]byte, error) {
	if n < 0 || n > maxArt || off < 0 {
		return nil, errFormat
	}
	b := make([]byte, n)
	got, err := r.ReadAt(b, off)
	if int64(got) == n {
		return b, nil
	}
	return nil, err
}

func readMeta(path string) (Meta, error) {
	f, err := os.Open(path)
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".pbp":
		return readPBP(f)
	case ".iso":
		return readISO(f)
	case ".bin":
		return readBin(f)
	case ".chd":
		return readCHD(f, path)
	case ".cso":
		c, err := newCSO(f)
		if err != nil {
			return Meta{}, err
		}
		return readISO(c)
	}
	return Meta{}, errFormat
}

func readPBP(f *os.File) (Meta, error) {
	h, err := readAt(f, 0, 40)
	if err != nil || string(h[:4]) != "\x00PBP" {
		return Meta{}, errFormat
	}
	var off [8]int64
	for i := range off {
		off[i] = int64(binary.LittleEndian.Uint32(h[8+4*i:]))
	}
	part := func(i int) []byte {
		b, _ := readAt(f, off[i], off[i+1]-off[i])
		return b
	}
	m := parseSFO(part(0))
	m.System = "PSP"
	m.Icon, m.Back = asPNG(part(1)), asPNG(part(4))
	return m, nil
}

func asPNG(b []byte) []byte {
	if bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return b
	}
	return nil
}

func parseSFO(b []byte) (m Meta) {
	if len(b) < 20 || string(b[:4]) != "\x00PSF" {
		return
	}
	u32 := func(o int) int { return int(binary.LittleEndian.Uint32(b[o:])) }
	keys, data, n := u32(8), u32(12), u32(16)
	for i := 0; i < n && 20+16*i+16 <= len(b); i++ {
		e := 20 + 16*i
		k, v, l := keys+int(binary.LittleEndian.Uint16(b[e:])), data+u32(e+12), u32(e+4)
		if k < 0 || k >= len(b) || v < 0 || l < 0 || v+l > len(b) {
			continue
		}
		key, _, _ := bytes.Cut(b[k:], []byte{0})
		val, _, _ := bytes.Cut(b[v:v+l], []byte{0})
		s := strings.Join(strings.Fields(strings.ToValidUTF8(string(val), "")), " ")
		switch string(key) {
		case "TITLE":
			m.Title = s
		case "CATEGORY":
			m.Category = s
		case "DISC_ID", "TITLE_ID":
			m.DiscID = s
		}
	}
	return
}

type isoEntry struct {
	off, size int64
	dir       bool
}

func isoDir(r io.ReaderAt, d isoEntry) map[string]isoEntry {
	out := map[string]isoEntry{}
	b, err := readAt(r, d.off, min(d.size, 1<<20))
	if err != nil {
		return out
	}
	for p := 0; p < len(b); {
		n := int(b[p])
		if n == 0 { // records never cross a sector, the rest is padding
			p = (p/2048 + 1) * 2048
			continue
		}
		if n < 34 || p+n > len(b) || 33+int(b[p+32]) > n {
			break
		}
		e := b[p : p+n]
		name, _, _ := strings.Cut(string(e[33:33+int(e[32])]), ";")
		out[strings.ToUpper(name)] = isoEntry{
			off:  int64(binary.LittleEndian.Uint32(e[2:])) * 2048,
			size: int64(binary.LittleEndian.Uint32(e[10:])),
			dir:  e[25]&2 != 0,
		}
		p += n
	}
	return out
}

func readISO(r io.ReaderAt) (Meta, error) {
	v, err := readAt(r, 16*2048, 2048)
	if err != nil || string(v[1:6]) != "CD001" {
		return Meta{}, errFormat
	}
	root := isoEntry{int64(binary.LittleEndian.Uint32(v[158:])) * 2048, int64(binary.LittleEndian.Uint32(v[166:])), true}
	top, system := isoDir(r, root), "PSP"
	g, ok := top["PSP_GAME"]
	if !ok {
		g, ok = top["PS3_GAME"]
		system = "PS3"
	}
	if cnf, ps2 := top["SYSTEM.CNF"]; !ok && ps2 {
		return readPS2(r, cnf)
	}
	if !ok || !g.dir {
		return Meta{}, errFormat
	}
	files := isoDir(r, g)
	get := func(n string) []byte {
		e, ok := files[n]
		if !ok {
			return nil
		}
		b, _ := readAt(r, e.off, e.size)
		return b
	}
	m := parseSFO(get("PARAM.SFO"))
	m.System = system
	m.Icon, m.Back = asPNG(get("ICON0.PNG")), asPNG(get("PIC1.PNG"))
	return m, nil
}

// cso reads the compressed disc format (version 1).
type cso struct {
	r            io.ReaderAt
	total, block int64
	align        uint
}

func newCSO(r io.ReaderAt) (*cso, error) {
	h, err := readAt(r, 0, 24)
	if err != nil || string(h[:4]) != "CISO" || h[20] > 1 {
		return nil, errFormat
	}
	c := &cso{r, int64(binary.LittleEndian.Uint64(h[8:])), int64(binary.LittleEndian.Uint32(h[16:])), uint(h[21])}
	if c.block < 512 || c.block > 1<<20 || c.align > 16 {
		return nil, errFormat
	}
	return c, nil
}

func (c *cso) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		if off >= c.total {
			return n, io.EOF
		}
		b, err := c.readBlock(off / c.block)
		if err != nil {
			return n, err
		}
		in := off % c.block
		if in >= int64(len(b)) {
			return n, io.ErrUnexpectedEOF
		}
		k := copy(p[n:], b[in:])
		n, off = n+k, off+int64(k)
	}
	return n, nil
}

func (c *cso) readBlock(i int64) ([]byte, error) {
	ix, err := readAt(c.r, 24+4*i, 8)
	if err != nil {
		return nil, err
	}
	a, b := binary.LittleEndian.Uint32(ix), binary.LittleEndian.Uint32(ix[4:])
	start, end := int64(a&0x7fffffff)<<c.align, int64(b&0x7fffffff)<<c.align
	if a>>31 == 1 {
		return readAt(c.r, start, c.block)
	}
	raw, err := readAt(c.r, start, end-start)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(raw)), c.block))
}
