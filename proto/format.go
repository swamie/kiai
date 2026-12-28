package proto

import (
	"strings"

	"kiai/core"
)

const (
	classKey   = `Software\Classes\` + core.Scheme
	commandKey = classKey + `\shell\open\command`
	regKey     = `HKCU\` + classKey
	regCommand = `HKCU\` + commandKey

	desktopFile = "kiai-osucollector.desktop"
	mimeType    = "x-scheme-handler/" + core.Scheme
)

func openCommand(exe string) string {
	return `"` + exe + `" "%1"`
}

func regAddArgs(exe string) [][]string {
	return [][]string{
		{"add", regKey, "/ve", "/t", "REG_SZ", "/d", "URL:" + core.Scheme, "/f"},
		{"add", regKey, "/v", "URL Protocol", "/t", "REG_SZ", "/d", "", "/f"},
		{"add", regCommand, "/ve", "/t", "REG_SZ", "/d", openCommand(exe), "/f"},
	}
}

func regDeleteArgs() []string { return []string{"delete", regKey, "/f"} }

// desktopExec escapes twice, as the desktop entry format asks: once for the
// quoted argument and once for the string value.
func desktopExec(exe string) string {
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(exe)
	return `Exec="` + strings.ReplaceAll(quoted, `\`, `\\`) + `" %u`
}

func desktopEntry(exe string) string {
	return "[Desktop Entry]\nType=Application\nName=" + core.Name + "\n" +
		desktopExec(exe) + "\nMimeType=" + mimeType + ";\nNoDisplay=true\nTerminal=false\n"
}
