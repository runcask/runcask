package jvm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

func userDataRoot() string {
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
			return filepath.Join(local, "Runcask-Studio")
		}
		if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
			return filepath.Join(cfg, "Runcask-Studio")
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "AppData", "Local", "Runcask-Studio")
	}
	home, _ := os.UserHomeDir()
	primary := filepath.Join(home, "Library/Application Support/Runcask")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	legacy := filepath.Join(home, "Library/Application Support/Project2App")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return primary
}

// Bin returns the platform binary path inside a tool/JDK home (adding .exe on Windows).
func Bin(home, name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
}

func Cache() string {
	if p := os.Getenv("P2A_RUNTIMES"); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(userDataRoot(), "runtimes")
	}
	home, _ := os.UserHomeDir()
	primary := filepath.Join(home, "Library/Application Support/Runcask/runtimes")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	legacy := filepath.Join(home, "Library/Application Support/Project2App/runtimes")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return primary
}
func Windows(deps string, v int) string {
	n := "jre.zip"
	if v != 17 {
		n = fmt.Sprintf("jre%d.zip", v)
	}
	if _, err := os.Stat(filepath.Join(deps, n)); err == nil {
		return filepath.Join(deps, n)
	}
	if _, err := os.Stat(filepath.Join(Cache(), n)); err == nil {
		return filepath.Join(Cache(), n)
	}
	if v == 17 {
		return filepath.Join(deps, n)
	}
	return filepath.Join(Cache(), n)
}
func Home(v int, fallback string) string {
	if env := os.Getenv(fmt.Sprintf("P2A_JAVA%d", v)); env != "" {
		return env
	}
	user, _ := os.UserHomeDir()
	name := fmt.Sprintf("jdk%d", v)
	paths := []string{}
	if fallback != "" {
		// Preserve a matching installed runtime/java before searching the host.
		// The version-specific override above still takes precedence.
		if st, e := os.Stat(Bin(fallback, "java")); e == nil && st.Mode().IsRegular() && Matches(fallback, v) {
			return fallback
		}
	}
	if v == 17 {
		paths = append(paths, os.Getenv("P2A_JAVA"))
	}
	paths = append(paths, filepath.Join(Cache(), name), os.Getenv("JAVA_HOME"))
	if runtime.GOOS == "windows" {
		if javaExe, err := exec.LookPath("java.exe"); err == nil {
			paths = append(paths, filepath.Dir(filepath.Dir(javaExe)))
		}
		var roots []string
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if base := os.Getenv(env); base != "" {
				for _, vendor := range []string{"Eclipse Adoptium", "Java", "Microsoft", "Zulu", "Amazon Corretto", "BellSoft", "Semeru", "AdoptOpenJDK", "Programs"} {
					roots = append(roots, filepath.Join(base, vendor))
				}
			}
		}
		if user != "" {
			roots = append(roots, filepath.Join(user, ".jdks"), filepath.Join(user, "scoop", "apps"))
		}
		for _, r := range roots {
			dirs, _ := filepath.Glob(filepath.Join(r, "*"))
			paths = append(paths, dirs...)
			currentDirs, _ := filepath.Glob(filepath.Join(r, "*", "current"))
			paths = append(paths, currentDirs...)
		}
	} else {
		paths = append(paths, filepath.Join(user, ".sdkman/candidates/java/current"))
		for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
			paths = append(paths, filepath.Join(prefix, "opt", fmt.Sprintf("openjdk@%d", v), "libexec/openjdk.jdk/Contents/Home"))
		}
		for _, dir := range []string{filepath.Join(user, "Library/Java/JavaVirtualMachines"), "/Library/Java/JavaVirtualMachines"} {
			dirs, _ := filepath.Glob(filepath.Join(dir, "*/Contents/Home"))
			paths = append(paths, dirs...)
		}
	}
	for _, dir := range paths {
		if dir != "" && Matches(dir, v) {
			if st, e := os.Stat(Bin(dir, "java")); e == nil && st.Mode().IsRegular() {
				return dir
			}
		}
	}
	if fallback != "" && (v == 17 || runtime.GOOS == "windows") {
		if st, e := os.Stat(Bin(fallback, "java")); e == nil && st.Mode().IsRegular() {
			return fallback
		}
		if v == 17 {
			return fallback
		}
	}
	return filepath.Join(Cache(), name)
}
func Matches(dir string, v int) bool {
	b, e := os.ReadFile(filepath.Join(dir, "release"))
	if e != nil {
		return false
	}
	return ReleaseMatches(b, v)
}

// ReleaseMatches checks the Java version of an installed or archived runtime.
func ReleaseMatches(b []byte, v int) bool {
	for _, line := range strings.Split(string(b), "\n") {
		if s, ok := strings.CutPrefix(line, "JAVA_VERSION="); ok {
			s = strings.TrimPrefix(strings.Trim(strings.TrimSpace(s), "\""), "1.")
			return strings.Split(s, ".")[0] == strconv.Itoa(v)
		}
	}
	return false
}

func Portable() string {
	if p := os.Getenv("P2A_PORTABLE"); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(userDataRoot(), "portable")
	}
	home, _ := os.UserHomeDir()
	primary := filepath.Join(home, "Library/Application Support/Runcask/portable")
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	legacy := filepath.Join(home, "Library/Application Support/Project2App/portable")
	if _, err := os.Stat(legacy); err == nil {
		return legacy
	}
	return primary
}

var (
	gradleVerRe    = regexp.MustCompile(`(?m)^Gradle\s+([0-9]+)\b`)
	gradleVerMu    sync.Mutex
	gradleVerCache = map[string]gradleVerEntry{}
)

type gradleVerEntry struct {
	size  int64
	mtime int64
	major int
}

func gradleMajor(bin string) int {
	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		real = bin
	}
	st, err := os.Stat(real)
	if err != nil {
		return 0
	}
	gradleVerMu.Lock()
	if hit, ok := gradleVerCache[real]; ok && hit.size == st.Size() && hit.mtime == st.ModTime().UnixNano() {
		gradleVerMu.Unlock()
		return hit.major
	}
	gradleVerMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err != nil {
		return 0
	}
	major := 0
	if m := gradleVerRe.FindSubmatch(out); len(m) == 2 {
		major, _ = strconv.Atoi(string(m[1]))
	}
	if major > 0 {
		gradleVerMu.Lock()
		gradleVerCache[real] = gradleVerEntry{size: st.Size(), mtime: st.ModTime().UnixNano(), major: major}
		gradleVerMu.Unlock()
	}
	return major
}

func Gradle(version int) string {
	name := "gradle-8.14.3"
	if version >= 25 {
		name = "gradle-9.2.1"
	}
	binName := "gradle"
	if runtime.GOOS == "windows" {
		binName = "gradle.bat"
	}
	path := filepath.Join(Portable(), name, "bin", binName)
	if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0111 != 0) {
		return path
	}
	if version >= 25 {
		if p, e := exec.LookPath("gradle9"); e == nil {
			return p
		}
		if p, e := exec.LookPath("gradle"); e == nil && gradleMajor(p) >= 9 {
			return p
		}
		return "gradle9"
	}
	return "gradle"
}
