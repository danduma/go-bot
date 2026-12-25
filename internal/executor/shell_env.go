package executor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Executor struct {
	verified bool
	// home holds the variables from HomeEnvironment. Confined commands get them
	// too, so that no command falls back to another session's home.
	home        []string
	environment []string
	bounds      *Access
	private     *privateData
}

// shellEnvironment inherits the container's environment without the Host's secrets.
func shellEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(hostSecrets, name)
	})
}

// HomeEnvironment returns the variables that make shells and CLIs work in home
// and keep what they install there. The programs in first are found before those
// installed in home, and both before the image's. path and nodePath are the
// image's own values, not those of another home.
func HomeEnvironment(home string, first, after []string, path, nodePath string) []string {
	local := filepath.Join(home, ".local")
	return []string{
		"HOME=" + home,
		"PATH=" + joinPaths(first, []string{filepath.Join(local, "bin")}, after, []string{path}),
		"NPM_CONFIG_PREFIX=" + local,
		"NODE_PATH=" + joinPaths([]string{filepath.Join(local, "lib", "node_modules")}, []string{nodePath}),
	}
}

func joinPaths(groups ...[]string) string {
	var all []string
	for _, group := range groups {
		for _, path := range group {
			if path != "" {
				all = append(all, path)
			}
		}
	}
	return strings.Join(all, string(os.PathListSeparator))
}
