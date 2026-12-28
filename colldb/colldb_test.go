package colldb

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type coll struct {
	name string
	sums []string
}

func encode(colls ...coll) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 20240101)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(colls)))
	for _, c := range colls {
		b = appendString(b, c.name)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(c.sums)))
		for _, s := range c.sums {
			b = appendString(b, s)
		}
	}
	return b
}

func decode(t *testing.T, path string) []coll {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r := reader{data: data}
	r.int32()
	var out []coll
	for range r.count() {
		c := coll{name: string(r.string())}
		for range r.count() {
			c.sums = append(c.sums, string(r.string()))
		}
		out = append(out, c)
	}
	if r.bad || r.pos != len(data) {
		t.Fatalf("written file does not parse: % x", data)
	}
	return out
}

func add(t *testing.T, path, name string, want int, sums ...string) {
	t.Helper()
	got, err := Add(path, name, sums)
	if err != nil || got != want {
		t.Fatalf("Add(%q) = %d, %v, want %d", name, got, err, want)
	}
}

func check(t *testing.T, path string, want ...coll) {
	t.Helper()
	if got := decode(t, path); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNewFileExactBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collection.db")
	add(t, path, "é", 1, "ab")
	got, _ := os.ReadFile(path)
	want := []byte{0xbb, 0x77, 0x33, 0x01, 1, 0, 0, 0, 0x0b, 2, 0xc3, 0xa9, 1, 0, 0, 0, 0x0b, 2, 'a', 'b'}
	if !bytes.Equal(got, want) {
		t.Fatalf("got % x, want % x", got, want)
	}
}

func TestRoundTripUnicodeAndLongNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collection.db")
	long := strings.Repeat("音ゲー", 50)
	add(t, path, "東方 ♥", 2, "a", "", "b", "a")
	add(t, path, long, 1, "c")
	add(t, path, long, 1, "c", "d")
	check(t, path, coll{"東方 ♥", []string{"a", "b"}}, coll{long, []string{"c", "d"}})
}

func TestMergeKeepsOthersAndBacksUpOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collection.db")
	original := encode(coll{"one", []string{"x"}}, coll{"two", []string{"b", "a", "b"}}, coll{"three", []string{"y", "z"}})
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	add(t, path, "two", 0, "a")
	if _, err := os.Stat(path + backupSuffix); err == nil {
		t.Fatal("backup made although nothing changed")
	}
	add(t, path, "two", 1, "a", "c")
	add(t, path, "four", 1, "q")
	check(t, path, coll{"one", []string{"x"}}, coll{"two", []string{"b", "a", "b", "c"}},
		coll{"three", []string{"y", "z"}}, coll{"four", []string{"q"}})

	saved, err := os.ReadFile(path + backupSuffix)
	if err != nil || !bytes.Equal(saved, original) {
		t.Fatalf("backup is not the original file: %v", err)
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 2 {
		t.Fatalf("stray files left: %v", files)
	}
}

func TestCorruptFileIsUntouched(t *testing.T) {
	good := encode(coll{"one", []string{"x", "y"}})
	badTag := bytes.Clone(good)
	badTag[8] = 0x07
	cases := map[string][]byte{
		"empty":          {},
		"trailing":       append(bytes.Clone(good), 1),
		"bad tag":        badTag,
		"negative count": {1, 0, 0, 0, 0xff, 0xff, 0xff, 0xff},
		"huge string":    {1, 0, 0, 0, 1, 0, 0, 0, 0x0b, 0xff, 0xff, 0xff, 0xff, 0x7f},
	}
	for i := 1; i < len(good); i++ {
		cases["cut at "+string(rune('A'+i))] = good[:i]
	}
	for name, data := range cases {
		path := filepath.Join(t.TempDir(), "collection.db")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Add(path, "one", []string{"z"})
		if err == nil || err.Error() != "Could not read collection.db" {
			t.Errorf("%s: err = %v", name, err)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(after, data) {
			t.Errorf("%s: file changed", name)
		}
		if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
			t.Errorf("%s: extra files: %v", name, files)
		}
	}
}
