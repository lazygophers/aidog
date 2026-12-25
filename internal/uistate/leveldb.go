package uistate

// A read-only reader of the LevelDB directory Chromium keeps localStorage in: every log and table
// file, the highest sequence number of a key wins. Formats: leveldb doc/log_format.md and
// table_format.md; keys and values: Chromium local_storage_leveldb.cc and cached_storage_area.cc.

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/s2"
	"github.com/klauspost/compress/zstd"
)

type entry struct {
	seq   uint64
	value []byte // nil for a deletion
}

type ldb map[string]entry

func (m ldb) put(key []byte, seq uint64, value []byte) {
	if old, ok := m[string(key)]; !ok || seq >= old.seq {
		m[string(key)] = entry{seq, value}
	}
}

// levelDBItems returns script key to value of every origin; the app's own origin wins over the
// dev server's.
func levelDBItems(dir string) (map[string]string, error) {
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := ldb{}
	for _, n := range names {
		read := m.readLog
		switch filepath.Ext(n.Name()) {
		case ".log":
		case ".ldb", ".sst":
			read = m.readTable
		default:
			continue
		}
		path := filepath.Join(dir, n.Name())
		b, err := os.ReadFile(path)
		if err == nil {
			err = guard(func() { read(b) })
		}
		if err != nil {
			slog.Warn("old webview storage file not readable", "path", path, "error", err)
		}
	}
	out := map[string]string{}
	for k, e := range m {
		// "_<origin>\x00<format byte><key>", values "<format byte><text>".
		rest, ok := strings.CutPrefix(k, "_")
		origin, key, ok2 := strings.Cut(rest, "\x00")
		if !ok || !ok2 || e.value == nil {
			continue
		}
		name, value := chromiumString([]byte(key)), chromiumString(e.value)
		if _, have := out[name]; !have || origin == "http://tauri.localhost" {
			out[name] = value
		}
	}
	return out, nil
}

// guard turns an out of range read of a damaged file into an error.
func guard(f func()) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("damaged: %v", p)
		}
	}()
	f()
	return nil
}

// chromiumString decodes format 0 (UTF-16LE) or 1 (Latin-1).
func chromiumString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if b[0] == 0 {
		return utf16LE(b[1:])
	}
	r := make([]rune, len(b)-1)
	for i, c := range b[1:] {
		r[i] = rune(c)
	}
	return string(r)
}

// cursor panics when the data ends early; guard catches it.
type cursor struct{ b []byte }

func (c *cursor) uvarint() int {
	v, n := binary.Uvarint(c.b)
	c.b = c.b[n:]
	return int(v)
}

func (c *cursor) next(n int) []byte {
	out := c.b[:n:n]
	c.b = c.b[n:]
	return out
}

func (m ldb) readLog(b []byte) {
	const block, header = 32768, 7
	var pending []byte
	for off := 0; off+header <= len(b); {
		if left := block - off%block; left < header {
			off += left
			continue
		}
		n, kind := int(binary.LittleEndian.Uint16(b[off+4:])), b[off+6]
		if off+header+n > len(b) || kind == 0 {
			return // the unfinished tail of the last write
		}
		data := b[off+header : off+header+n]
		off += header + n
		switch kind {
		case 1: // full
			m.readBatch(data)
		case 2: // first
			pending = append([]byte(nil), data...)
		case 3: // middle
			pending = append(pending, data...)
		case 4: // last
			m.readBatch(append(pending, data...))
			pending = nil
		}
	}
}

func (m ldb) readBatch(b []byte) {
	c := cursor{b}
	seq := binary.LittleEndian.Uint64(c.next(8))
	count := binary.LittleEndian.Uint32(c.next(4))
	for i := range uint64(count) {
		tag := c.next(1)[0]
		key := c.next(c.uvarint())
		var value []byte
		if tag == 1 {
			value = c.next(c.uvarint())
		}
		m.put(key, seq+i, value)
	}
}

func (m ldb) readTable(b []byte) {
	footer := cursor{b[len(b)-48:]}
	footer.uvarint() // metaindex handle
	footer.uvarint()
	off := footer.uvarint()
	index := readBlock(b, off, footer.uvarint())
	blockEntries(index, func(_, handle []byte) {
		h := cursor{handle}
		at := h.uvarint()
		blockEntries(readBlock(b, at, h.uvarint()), func(key, value []byte) {
			// internal key: user key, then sequence<<8 | type (0 deletion)
			tail := binary.LittleEndian.Uint64(key[len(key)-8:])
			if tail&0xff == 0 {
				value = nil
			}
			m.put(key[:len(key)-8], tail>>8, value)
		})
	})
}

// readBlock returns the block of size n at off, decompressed: the byte after it names the codec.
func readBlock(b []byte, off, n int) []byte {
	data := b[off : off+n]
	var err error
	switch b[off+n] {
	case 1: // snappy
		data, err = s2.Decode(nil, data)
	case 2: // zstd, Chromium's addition
		var z *zstd.Decoder
		if z, err = zstd.NewReader(nil); err == nil {
			defer z.Close()
			data, err = z.DecodeAll(data, nil)
		}
	}
	if err != nil {
		panic(err)
	}
	return data
}

func blockEntries(b []byte, f func(key, value []byte)) {
	restarts := int(binary.LittleEndian.Uint32(b[len(b)-4:]))
	c := cursor{b[:len(b)-4-4*restarts]}
	var key []byte
	for len(c.b) > 0 {
		shared, unshared, n := c.uvarint(), c.uvarint(), c.uvarint()
		key = append(key[:shared:shared], c.next(unshared)...)
		f(key, c.next(n))
	}
}
