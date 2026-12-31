package jvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

func isRunnableTool(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	if runtime.GOOS == "windows" {
		// Reject Windows Store zero/stub app execution aliases under WindowsApps.
		if strings.Contains(strings.ToLower(filepath.Clean(p)), `\microsoft\windowsapps\`) {
			return false
		}
		return true
	}
	return st.Mode().Perm()&0111 != 0
}

// FindPython locates a usable Python 3 interpreter, checking bundled runtimes first,
// then explicit env overrides, PATH, and standard macOS/Windows install locations.
func FindPython(bundledBases ...string) string {
	for _, base := range bundledBases {
		if base == "" {
			continue
		}
		cands := []string{
			filepath.Join(base, "runtime", "python", "bin", "python3"),
			filepath.Join(base, "runtime", "python", "bin", "python"),
			filepath.Join(base, "runtime", "python", "python.exe"),
		}
		for _, c := range cands {
			if isRunnableTool(c) {
				return c
			}
		}
	}
	for _, env := range []string{"RUNCASK_PYTHON", "P2A_PYTHON"} {
		if v := strings.TrimSpace(os.Getenv(env)); isRunnableTool(v) {
			return v
		}
	}
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python.exe", "python3.exe"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil && isRunnableTool(p) {
			return p
		}
	}
	user, _ := os.UserHomeDir()
	var fallbacks []string
	if runtime.GOOS == "windows" {
		for _, root := range []string{
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Python"),
			filepath.Join(os.Getenv("ProgramFiles"), "Python"),
			`C:\`,
		} {
			matches, _ := filepath.Glob(filepath.Join(root, "Python3*", "python.exe"))
			sort.Sort(sort.Reverse(sort.StringSlice(matches)))
			fallbacks = append(fallbacks, matches...)
		}
		if user != "" {
			fallbacks = append(fallbacks, filepath.Join(user, "scoop", "shims", "python.exe"))
		}
	} else {
		fallbacks = []string{
			"/opt/homebrew/bin/python3",
			"/usr/local/bin/python3",
			"/usr/bin/python3",
		}
		if user != "" {
			fallbacks = append(fallbacks,
				filepath.Join(user, ".pyenv", "shims", "python3"),
				filepath.Join(user, ".local", "share", "mise", "shims", "python3"),
			)
		}
	}
	for _, c := range fallbacks {
		if isRunnableTool(c) {
			return c
		}
	}
	return ""
}

// FindNode locates a usable Node.js runtime, checking bundled runtimes first,
// then explicit env overrides, PATH, and standard macOS/Windows install locations.
func FindNode(bundledBases ...string) string {
	for _, base := range bundledBases {
		if base == "" {
			continue
		}
		cands := []string{
			filepath.Join(base, "runtime", "node", "bin", "node"),
			filepath.Join(base, "runtime", "node", "node.exe"),
		}
		for _, c := range cands {
			if isRunnableTool(c) {
				return c
			}
		}
	}
	for _, env := range []string{"RUNCASK_NODE", "P2A_NODE"} {
		if v := strings.TrimSpace(os.Getenv(env)); isRunnableTool(v) {
			return v
		}
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}
	if p, err := exec.LookPath(name); err == nil && isRunnableTool(p) {
		return p
	}
	user, _ := os.UserHomeDir()
	var fallbacks []string
	if runtime.GOOS == "windows" {
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			fallbacks = append(fallbacks, filepath.Join(pf, "nodejs", "node.exe"))
		}
		if user != "" {
			fallbacks = append(fallbacks,
				filepath.Join(user, "scoop", "shims", "node.exe"),
				filepath.Join(user, "AppData", "Roaming", "nvm", "current", "node.exe"),
			)
		}
	} else {
		fallbacks = []string{
			"/opt/homebrew/bin/node",
			"/usr/local/bin/node",
		}
		if user != "" {
			fallbacks = append(fallbacks,
				filepath.Join(user, ".volta", "bin", "node"),
				filepath.Join(user, ".local", "share", "mise", "shims", "node"),
			)
			dirs, _ := filepath.Glob(filepath.Join(user, ".nvm", "versions", "node", "v*", "bin", "node"))
			sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
			fallbacks = append(fallbacks, dirs...)
		}
	}
	for _, c := range fallbacks {
		if isRunnableTool(c) {
			return c
		}
	}
	return ""
}

// ResolveTool keeps Node and the package managers next to it together when
// a desktop launch has a different PATH from the user's terminal.
func ResolveTool(name string) string {
	switch name {
	case "node":
		return FindNode()
	case "npm", "pnpm", "yarn":
		if node := FindNode(); node != "" {
			if candidate, err := exec.LookPath(filepath.Join(filepath.Dir(node), name)); err == nil {
				return candidate
			}
		}
	}
	return name
}
