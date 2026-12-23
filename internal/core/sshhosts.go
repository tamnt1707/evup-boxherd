package core

import (
	"os"
	"path/filepath"
	"strings"
)

// maxIncludeDepth is how far SSHHosts follows Include lines.
const maxIncludeDepth = 4

// SSHHosts returns the host names an SSH configuration defines, following its
// Include lines except for skip. Patterns with wildcards name no single host.
func SSHHosts(path, skip string) map[string]bool {
	hosts := map[string]bool{}
	addSSHHosts(hosts, path, skip, 0)
	return hosts
}

func addSSHHosts(hosts map[string]bool, path, skip string, depth int) {
	data, err := os.ReadFile(path)
	if err != nil || depth > maxIncludeDepth {
		return
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(strings.Replace(line, "=", " ", 1))
		if len(fields) < 2 {
			continue
		}
		keyword := strings.ToLower(fields[0])
		for _, value := range fields[1:] {
			value = strings.Trim(value, `"`)
			if strings.HasPrefix(value, "#") {
				break
			}
			switch keyword {
			case "host":
				if !strings.ContainsAny(value, "*?!") {
					hosts[strings.ToLower(value)] = true
				}
			case "include":
				if rest, ok := strings.CutPrefix(value, "~/"); ok {
					value = filepath.Join(UserHome(), rest)
				} else if !filepath.IsAbs(value) {
					value = filepath.Join(UserHome(), ".ssh", value)
				}
				names, _ := filepath.Glob(value) // a bad pattern includes nothing
				for _, name := range names {
					if name != skip {
						addSSHHosts(hosts, name, skip, depth+1)
					}
				}
			}
		}
	}
}
