package core

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func readIfExists(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// backup keeps a copy of a user's file as it was before boxherd first edited
// it. Later edits must not replace that copy with one boxherd already changed.
func backup(path string, data []byte) error {
	if data == nil {
		return nil
	}
	copyPath := path + ".boxherd-bak"
	if _, err := os.Lstat(copyPath); err == nil {
		return nil
	}
	return WriteFile(copyPath, data, 0o600)
}

// modeOf keeps the permissions of a file the user already has.
func modeOf(path string) fs.FileMode {
	if st, err := os.Stat(path); err == nil {
		return st.Mode().Perm()
	}
	return 0o600
}

// AuthorizedKeysPath is the current user's authorized_keys file.
func AuthorizedKeysPath() string { return filepath.Join(UserHome(), ".ssh", "authorized_keys") }

// AuthorizedKeyLines returns the lines tagged with marker, without line ends.
func AuthorizedKeyLines(path, marker string) ([]string, error) {
	b, err := readIfExists(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[len(f)-1] == marker {
			out = append(out, l)
		}
	}
	return out, nil
}

// SetAuthorizedKey removes every line tagged with marker and, when line is not
// empty, appends it. All other lines are kept byte for byte.
func SetAuthorizedKey(path, marker, line string) error {
	old, err := readIfExists(path)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	for _, l := range bytes.SplitAfter(old, []byte("\n")) {
		if f := strings.Fields(string(l)); len(f) > 0 && f[len(f)-1] == marker {
			continue
		}
		out.Write(l)
	}
	if line != "" {
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteByte('\n')
		}
		out.WriteString(line + "\n")
	}
	if bytes.Equal(old, out.Bytes()) {
		return nil
	}
	if err := backup(path, old); err != nil {
		return err
	}
	return WriteFile(path, out.Bytes(), modeOf(path))
}

// EnsureInclude adds "Include <included>" at the top of an ssh config, where it
// applies to every host.
func EnsureInclude(configPath, included string) error {
	old, err := readIfExists(configPath)
	if err != nil {
		return err
	}
	line := `Include "` + included + `"`
	for _, l := range strings.Split(string(old), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if err := backup(configPath, old); err != nil {
		return err
	}
	return WriteFile(configPath, append([]byte(line+"\n\n"), old...), modeOf(configPath))
}
