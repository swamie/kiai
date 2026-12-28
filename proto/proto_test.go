package proto

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseLink(t *testing.T) {
	for arg, want := range map[string]int{
		"osucollector://collections/123":                      123,
		"osucollector://collections/123/":                     123,
		"osucollector://collections/123?a=b/c":                123,
		"osucollector://collections/123/?a=b":                 123,
		"osucollector://collections/123#top":                  123,
		"OsuCollector://Collections/123":                      123,
		"https://osucollector.com/collections/123/some-name":  123,
		"https://osucollector.com/collections/123/some-name/": 123,
		"HTTPS://OsuCollector.com/collections/123?tab=1":      123,
		"osucollector.com/collections/123":                    123,
		" 123\n":                                              123,
		"":                                                    0,
		"0":                                                   0,
		"-5":                                                  0,
		"+5":                                                  0,
		"12a":                                                 0,
		"123?x=1":                                             0,
		"99999999999999999999999":                             0,
		"osucollector://collections/":                         0,
		"osucollector://collections/12/34":                    0,
		"osucollector://users/123":                            0,
		"https://osucollector.com/users/123":                  0,
		"https://osucollector.com.evil.com/collections/123": 0,
		"https://evil.com/osucollector.com/collections/123": 0,
		"file:///osucollector.com/collections/123":          0,
	} {
		id, ok := ParseLink(arg)
		if id != want || ok != (want != 0) {
			t.Errorf("ParseLink(%q) = %d, %v, want %d", arg, id, ok, want)
		}
	}
}

func TestWindowsCommands(t *testing.T) {
	exe := `C:\Users\Zoë B\Kiai\kiai.exe`
	want := [][]string{
		{"add", `HKCU\Software\Classes\osucollector`, "/ve", "/t", "REG_SZ", "/d", "URL:osucollector", "/f"},
		{"add", `HKCU\Software\Classes\osucollector`, "/v", "URL Protocol", "/t", "REG_SZ", "/d", "", "/f"},
		{"add", `HKCU\Software\Classes\osucollector\shell\open\command`, "/ve", "/t", "REG_SZ", "/d", `"` + exe + `" "%1"`, "/f"},
	}
	if got := regAddArgs(exe); !reflect.DeepEqual(got, want) {
		t.Errorf("regAddArgs = %q", got)
	}
}

func TestDesktopEntry(t *testing.T) {
	want := "[Desktop Entry]\nType=Application\nName=Kiai\nExec=\"/home/a b/kiai\" %u\nMimeType=x-scheme-handler/osucollector;\nNoDisplay=true\nTerminal=false\n"
	if got := desktopEntry("/home/a b/kiai"); got != want {
		t.Errorf("desktopEntry = %q", got)
	}
	if got := desktopEntry(`/a$b%c`); !strings.Contains(got, `Exec="/a\\$b%%c" %u`) {
		t.Errorf("escaping = %q", got)
	}
}
