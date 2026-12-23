// Package i18n holds the only copy of every visible string, shared by the CLI and the web UI.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

//go:embed locales/*/*.json
var files embed.FS

// Languages lists the supported language codes.
var Languages = []string{"en", "vi"}

// Catalog returns the flat key/value table of one language, merged from every
// embedded file in locales/<lang>/.
func Catalog(lang string) map[string]string {
	// The pattern is fixed, so Glob cannot fail.
	names, _ := fs.Glob(files, "locales/"+Normalize(lang)+"/*.json")
	m := map[string]string{}
	for _, name := range names {
		b, err := files.ReadFile(name)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil { // the files are built in, so this is a programming error
			panic(fmt.Sprintf("locale %s: %v", name, err))
		}
	}
	return m
}

// Normalize maps any locale name to a supported language, falling back to English.
func Normalize(s string) string {
	if strings.HasPrefix(strings.ToLower(s), "vi") {
		return "vi"
	}
	return "en"
}

// Detect returns the system language.
func Detect() string {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := os.Getenv(k)
		if v != "" && v != "C" && v != "POSIX" && !strings.HasPrefix(v, "C.") {
			return Normalize(v)
		}
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("defaults", "read", "-g", "AppleLocale").Output(); err == nil {
			return Normalize(string(out))
		}
	}
	return "en"
}

// Printer translates keys into one language.
type Printer struct {
	Lang string
	m    map[string]string
}

// New returns a printer for lang.
func New(lang string) *Printer {
	lang = Normalize(lang)
	return &Printer{Lang: lang, m: Catalog(lang)}
}

// T translates key. args are name/value pairs that replace {name} placeholders.
func (p *Printer) T(key string, args ...any) string {
	s, ok := p.m[key]
	if !ok {
		return key
	}
	for i := 0; i+1 < len(args); i += 2 {
		s = strings.ReplaceAll(s, fmt.Sprintf("{%v}", args[i]), fmt.Sprint(args[i+1]))
	}
	return s
}
