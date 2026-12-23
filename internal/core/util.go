package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Version is the app version, set at build time.
var Version = "0.1.0"

// Home returns the state directory, ~/.boxherd unless BOXHERD_HOME is set.
func Home() string {
	if v := os.Getenv("BOXHERD_HOME"); v != "" {
		return v
	}
	return filepath.Join(UserHome(), ".boxherd")
}

// UserHome returns the home directory of the current user.
func UserHome() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

// Path joins elements under the state directory.
func Path(elem ...string) string {
	return filepath.Join(append([]string{Home()}, elem...)...)
}

// followLinks returns the file a chain of symlinks points at, which need not exist.
func followLinks(path string) string {
	for range 32 {
		target, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return path
}

// WriteFile replaces a file atomically, creating private parent directories.
// A symlink is followed, so that the link itself is kept.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	path = followLinks(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// WriteJSON writes v as indented JSON with mode 0600.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(path, append(b, '\n'), 0o600)
}

// ReadJSON reads a JSON file into v.
func ReadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// RandomHex returns n random bytes in hex.
func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidName reports whether s may be used as an alias, project, tag or job name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// Slug turns any string into a valid name.
func Slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	if out == "" {
		out = "box"
	}
	return out
}

var secretRE = regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]+`)

var authFailRE = regexp.MustCompile(`(?i)(\b401\b|authentication_error|invalid bearer|oauth token|please run /login|not logged in|invalid api key)`)

// IsAuthFailure reports whether an error message from Claude means that the
// login was rejected.
func IsAuthFailure(s string) bool { return authFailRE.MatchString(s) }

// Redact removes Claude credentials from text bound for logs or screens.
func Redact(s string) string { return secretRE.ReplaceAllString(s, "[redacted]") }

// Config is the per-machine settings file.
type Config struct {
	Role   string `json:"role"` // "", "host" or "client"
	Lang   string `json:"lang,omitempty"`
	Theme  string `json:"theme,omitempty"`
	HostID string `json:"host_id,omitempty"` // client: the paired host. host: itself.
	Host   string `json:"host_addr,omitempty"`
	Alias  string `json:"alias,omitempty"`
	Awake  string `json:"awake,omitempty"`
}

// LoadConfig reads config.json; a missing file gives the zero config.
func LoadConfig() Config {
	var c Config
	_ = ReadJSON(Path("config.json"), &c)
	if c.Awake == "" {
		c.Awake = "jobs"
	}
	return c
}

// Save writes config.json.
func (c Config) Save() error { return WriteJSON(Path("config.json"), c) }
