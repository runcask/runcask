package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"project2app/internal/jvm"
	"project2app/internal/release"
	"runtime"
	"strings"
)

func executable(file string) bool {
	st, e := os.Stat(file)
	return e == nil && st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0
}
func (s *studio) discover() {
	if runtime.GOOS != "darwin" {
		return
	}
	user, _ := os.UserHomeDir()
	paths := filepath.SplitList(os.Getenv("PATH"))
	add := func(dir string) {
		if !filepath.IsAbs(dir) {
			return
		}
		for _, p := range paths {
			if p == dir {
				return
			}
		}
		paths = append(paths, dir)
	}
	add(filepath.Dir(jvm.Gradle(17)))
	add(filepath.Dir(jvm.Gradle(25)))
	for _, p := range []string{
		"/opt/homebrew/bin",
		"/usr/local/bin",
		filepath.Join(user, ".sdkman/candidates/maven/current/bin"),
		filepath.Join(user, ".sdkman/candidates/gradle/current/bin"),
		filepath.Join(user, ".volta/bin"),
		filepath.Join(user, "Library/pnpm"),
		filepath.Join(user, ".local/share/pnpm"),
		filepath.Join(user, ".local/share/mise/shims"),
		filepath.Join(user, ".mise/shims"),
		filepath.Join(user, ".asdf/shims"),
		filepath.Join(user, ".local/share/fnm/aliases/default/bin"),
		filepath.Join(user, "Library/Application Support/fnm/aliases/default/bin"),
	} {
		add(p)
	}
	nvm := []string{".nvm"}
	for _, base := range nvm {
		dirs, _ := filepath.Glob(filepath.Join(user, base, "versions/node/v*/bin"))
		for i := len(dirs) - 1; i >= 0; i-- {
			if executable(filepath.Join(dirs[i], "node")) {
				add(dirs[i])
			}
		}
	}
	for _, prefix := range []string{"/opt/homebrew", "/usr/local"} {
		for _, formula := range []string{"node", "maven", "gradle", "redis", "mysql@8.4"} {
			add(filepath.Join(prefix, "opt", formula, "bin"))
		}
	}
	os.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))
	s.v.CanSign = release.SigningReady()
	s.cfg.JavaHome = jvm.Home(17, s.cfg.JavaHome)
	if jvm.Matches(s.cfg.JavaHome, 17) {
		os.Setenv("JAVA_HOME", s.cfg.JavaHome)
	}
	if !executable(s.cfg.Cache) {
		if path, e := exec.LookPath("redis-server"); e == nil {
			s.cfg.Cache = path
		}
	}
	if !executable(filepath.Join(s.cfg.MySQLHome, "bin/mysqld")) || !executable(filepath.Join(s.cfg.MySQLHome, "bin/mysql")) {
		for _, dir := range []string{"/opt/homebrew/opt/mysql@8.4", "/usr/local/opt/mysql@8.4", "/usr/local/mysql"} {
			if executable(filepath.Join(dir, "bin/mysql")) && executable(filepath.Join(dir, "bin/mysqld")) {
				s.cfg.MySQLHome = dir
				break
			}
		}
	}
}
