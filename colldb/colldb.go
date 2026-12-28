// Package colldb adds collections to osu! stable's collection.db.
package colldb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sync"
)

const (
	newVersion   = 20150203
	backupSuffix = ".kiai-backup"
)

var errUnreadable = errors.New("Could not read collection.db")

var mu sync.Mutex

// Add puts checksums into the named collection, creating the file or the
// collection when missing, and returns how many were new. It inserts the new
// entries into the original bytes, so every other collection stays as it was.
// When it returns an error, the file is unchanged.
func Add(path, name string, checksums []string) (added int, err error) {
	mu.Lock()
	defer mu.Unlock()

	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := fs.FileMode(0o644)
	data, err := os.ReadFile(path)
	exists := err == nil
	switch {
	case exists:
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
	case errors.Is(err, fs.ErrNotExist):
		data = binary.LittleEndian.AppendUint32(nil, newVersion)
		data = binary.LittleEndian.AppendUint32(data, 0)
	default:
		return 0, fmt.Errorf("%w: %w", errUnreadable, err)
	}

	loc, err := locate(data, name)
	if err != nil {
		return 0, err
	}

	var extra []byte
	for _, sum := range checksums {
		if sum == "" || loc.have[sum] {
			continue
		}
		loc.have[sum] = true
		extra = appendString(extra, sum)
		added++
	}
	if added == 0 {
		return 0, nil
	}

	if exists {
		if err := backup(path+backupSuffix, data, mode); err != nil {
			return 0, fmt.Errorf("Could not back up collection.db: %w", err)
		}
	}

	var parts [][]byte
	if loc.found {
		binary.LittleEndian.PutUint32(data[loc.countPos:], uint32(len(loc.have)+loc.repeats))
		parts = [][]byte{data[:loc.end], extra, data[loc.end:]}
	} else {
		binary.LittleEndian.PutUint32(data[4:], uint32(loc.collections+1))
		header := appendString(nil, name)
		header = binary.LittleEndian.AppendUint32(header, uint32(added))
		parts = [][]byte{data, header, extra}
	}
	if err := writeFile(path, mode, parts...); err != nil {
		return 0, fmt.Errorf("Could not save collection.db: %w", err)
	}
	return added, nil
}

type location struct {
	collections int
	found       bool
	countPos    int
	end         int
	have        map[string]bool
	repeats     int // entries already listed more than once, kept as they are
}

// locate checks the whole file and finds the first collection called name.
func locate(data []byte, name string) (location, error) {
	loc := location{have: map[string]bool{}}
	r := reader{data: data}
	r.int32()
	loc.collections = r.count()
	for i := 0; i < loc.collections && !r.bad; i++ {
		match := string(r.string()) == name && !loc.found
		countPos := r.pos
		n := r.count()
		for j := 0; j < n && !r.bad; j++ {
			sum := r.string()
			if !match {
				continue
			}
			if loc.have[string(sum)] {
				loc.repeats++
			}
			loc.have[string(sum)] = true
		}
		if match {
			loc.found, loc.countPos, loc.end = true, countPos, r.pos
		}
	}
	if r.bad || r.pos != len(data) {
		return location{}, errUnreadable
	}
	return loc, nil
}

type reader struct {
	data []byte
	pos  int
	bad  bool
}

func (r *reader) take(n int) []byte {
	if r.bad || n > len(r.data)-r.pos {
		r.bad = true
		return nil
	}
	b := r.data[r.pos : r.pos+n]
	r.pos += n
	return b
}

func (r *reader) int32() int32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return int32(binary.LittleEndian.Uint32(b))
}

func (r *reader) count() int {
	n := r.int32()
	if n < 0 {
		r.bad = true
		return 0
	}
	return int(n)
}

func (r *reader) string() []byte {
	tag := r.take(1)
	if tag == nil || tag[0] == 0 {
		return nil
	}
	if tag[0] != 0x0b {
		r.bad = true
		return nil
	}
	n, size := binary.Uvarint(r.data[r.pos:])
	if size <= 0 || n > math.MaxInt32 {
		r.bad = true
		return nil
	}
	r.pos += size
	return r.take(int(n))
}

func appendString(b []byte, s string) []byte {
	if s == "" {
		return append(b, 0)
	}
	b = append(b, 0x0b)
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func backup(path string, data []byte, mode fs.FileMode) error {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return writeFile(path, mode, data)
	}
	return err
}

func writeFile(path string, mode fs.FileMode, parts ...[]byte) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".kiai-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	for _, p := range parts {
		if _, err = f.Write(p); err != nil {
			return err
		}
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Chmod(f.Name(), mode); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
