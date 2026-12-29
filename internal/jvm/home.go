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

func Cache() string {
	if p := os.Getenv("P2A_RUNTIMES"); p != "" {
		return p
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
	if runtime.GOOS == "windows" {
		return fallback
	}
	if env := os.Getenv(fmt.Sprintf("P2A_JAVA%d", v)); env != "" {
		return env
	}
	user, _ := os.UserHomeDir()
	name := fmt.Sprintf("jdk%d", v)
	paths := []string{}
	if v == 17 {
		paths = append(paths, os.Getenv("P2A_JAVA"), fallback)
	}
	paths = append(paths, filepath.Join(Cache(), name), os.Getenv("JAVA_HOME"), filepath.Join(user, ".sdkman/candidates/java/current"))
	for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
		paths = append(paths, filepath.Join(prefix, "opt", fmt.Sprintf("openjdk@%d", v), "libexec/openjdk.jdk/Contents/Home"))
	}
	for _, dir := range []string{filepath.Join(user, "Library/Java/JavaVirtualMachines"), "/Library/Java/JavaVirtualMachines"} {
		dirs, _ := filepath.Glob(filepath.Join(dir, "*/Contents/Home"))
		paths = append(paths, dirs...)
	}
	for _, dir := range paths {
		if dir != "" && Matches(dir, v) {
			if st, e := os.Stat(filepath.Join(dir, "bin/java")); e == nil && st.Mode().IsRegular() {
				return dir
			}
		}
	}
	if v == 17 && fallback != "" {
		return fallback
	}
	return filepath.Join(Cache(), name)
}
func Matches(dir string, v int) bool {
	b, e := os.ReadFile(filepath.Join(dir, "release"))
	if e != nil {
		return false
	}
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
	path := filepath.Join(Portable(), name, "bin/gradle")
	if st, e := os.Stat(path); e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 {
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
