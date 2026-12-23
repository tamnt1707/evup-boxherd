package i18n

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var placeholderRE = regexp.MustCompile(`\{[a-zA-Z_]+\}`)

func placeholders(s string) []string {
	p := placeholderRE.FindAllString(s, -1)
	slices.Sort(p)
	return slices.Compact(p)
}

func TestLanguagesMatch(t *testing.T) {
	en := Catalog("en")
	if len(en) == 0 {
		t.Fatal("empty catalog")
	}
	for _, lang := range Languages {
		other := Catalog(lang)
		for _, key := range slices.Sorted(maps.Keys(en)) {
			switch {
			case other[key] == "":
				t.Errorf("%s: %q is missing or empty", lang, key)
			case !slices.Equal(placeholders(en[key]), placeholders(other[key])):
				t.Errorf("%s: %q has placeholders %v, en has %v", lang, key, placeholders(other[key]), placeholders(en[key]))
			}
		}
		for key := range other {
			if _, ok := en[key]; !ok {
				t.Errorf("%s: %q is not in en", lang, key)
			}
		}
	}
}

// Each file has a matching one in every language, and no key is defined twice.
func TestFiles(t *testing.T) {
	var reference []string
	for _, lang := range Languages {
		names, err := fs.Glob(files, "locales/"+lang+"/*.json")
		if err != nil {
			t.Fatal(err)
		}
		var bases []string
		seen := map[string]string{}
		for _, name := range names {
			bases = append(bases, filepath.Base(name))
			b, err := files.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range regexp.MustCompile(`(?m)^\s*"([^"]+)"\s*:`).FindAllStringSubmatch(string(b), -1) {
				if before, ok := seen[m[1]]; ok {
					t.Errorf("%q is in both %s and %s", m[1], before, name)
				}
				seen[m[1]] = name
			}
		}
		if reference == nil {
			reference = bases
		} else if !slices.Equal(reference, bases) {
			t.Errorf("%s has files %v, want %v", lang, bases, reference)
		}
	}
}

// Every error code used anywhere in the program must have a message.
func TestEveryErrorCodeHasAMessage(t *testing.T) {
	callRE := regexp.MustCompile(`\b(?:core\.)?E\("([a-z_]+)"`)
	codes := map[string]string{}
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, err := os.ReadFile(path)
			for _, m := range callRE.FindAllStringSubmatch(string(b), -1) {
				codes[m[1]] = path
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(codes) < 40 {
		t.Fatalf("found only %d codes; is the search broken?", len(codes))
	}
	en := Catalog("en")
	for code, path := range codes {
		if en["err."+code] == "" {
			t.Errorf("err.%s (used in %s) has no message", code, path)
		}
	}
}

func TestPrinter(t *testing.T) {
	tests := []struct{ lang, key, want string }{
		{"en", "cli.rename.done", "Renamed a to b."},
		{"vi_VN.UTF-8", "cli.rename.done", "Đã đổi tên a thành b."},
		{"fr", "cli.rename.done", "Renamed a to b."},
		{"en", "no.such.key", "no.such.key"},
	}
	for _, tt := range tests {
		if got := New(tt.lang).T(tt.key, "from", "a", "to", "b"); got != tt.want {
			t.Errorf("New(%q).T(%q) = %q, want %q", tt.lang, tt.key, got, tt.want)
		}
	}
}

func TestDetect(t *testing.T) {
	tests := []struct{ all, lang, want string }{
		{"", "vi_VN.UTF-8", "vi"},
		{"en_US.UTF-8", "vi_VN.UTF-8", "en"},
		{"C", "vi_VN", "vi"},
	}
	for _, tt := range tests {
		t.Setenv("LC_ALL", tt.all)
		t.Setenv("LC_MESSAGES", "")
		t.Setenv("LANG", tt.lang)
		if got := Detect(); got != tt.want {
			t.Errorf("Detect with LC_ALL=%q LANG=%q = %q, want %q", tt.all, tt.lang, got, tt.want)
		}
	}
}
