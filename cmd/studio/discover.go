package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/jvm"
	"runcask/internal/release"
	"runcask/internal/runtimefetch"
	"runtime"
	"strings"
)

func executable(file string) bool {
	if file == "" {
		return false
	}
	st, e := os.Stat(file)
	if e != nil || !st.Mode().IsRegular() {
		return false
	}
	if runtime.GOOS == "windows" {
		return st.Size() > 0
	}
	return st.Mode().Perm()&0111 != 0
}

func (s *studio) discover() {
	user, _ := os.UserHomeDir()
	paths := filepath.SplitList(os.Getenv("PATH"))
	add := func(dir string) {
		if !filepath.IsAbs(dir) {
			return
		}
		for _, p := range paths {
			if (runtime.GOOS == "windows" && strings.EqualFold(p, dir)) || p == dir {
				return
			}
		}
		paths = append(paths, dir)
	}
	add(filepath.Dir(jvm.Gradle(17)))
	add(filepath.Dir(jvm.Gradle(25)))

	if runtime.GOOS == "windows" {
		for _, env := range []string{"MAVEN_HOME", "M2_HOME", "GRADLE_HOME", "NODE_HOME"} {
			if base := os.Getenv(env); base != "" {
				add(filepath.Join(base, "bin"))
				add(base)
			}
		}
		for _, dir := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "nodejs"),
			filepath.Join(os.Getenv("APPDATA"), "npm"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "pnpm"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Yarn", "bin"),
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "cmd"),
			filepath.Join(user, "scoop", "shims"),
			filepath.Join(os.Getenv("ChocolateyInstall"), "bin"),
			`C:\ProgramData\chocolatey\bin`,
		} {
			add(dir)
		}
		os.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))
		s.v.CanSign = release.SigningReady()
		s.cfg.JavaHome = jvm.Home(17, s.cfg.JavaHome)
		if jvm.Matches(s.cfg.JavaHome, 17) {
			os.Setenv("JAVA_HOME", s.cfg.JavaHome)
		}
		// Discover portable Windows Garnet + .NET preview cache first, then fallback to local Redis.
		portableDir := jvm.Portable()
		portableGarnet := filepath.Join(portableDir, "garnet", "GarnetServer.exe")
		portableDotnet := filepath.Join(portableDir, "dotnet")
		cacheReady := runtimefetch.VerifyUnpacked(context.Background(), "win-cache-preview", portableDir) == nil
		if s.cfg.Cache != "" && (strings.EqualFold(filepath.Clean(s.cfg.Cache), filepath.Clean(portableGarnet)) && !cacheReady) {
			s.cfg.Cache = ""
			s.cfg.Dotnet = ""
			s.cfg.Garnet = false
		}
		if !executable(s.cfg.Cache) {
			if cacheReady && executable(portableGarnet) && executable(filepath.Join(portableDotnet, "dotnet.exe")) {
				s.cfg.Cache = portableGarnet
				s.cfg.Dotnet = portableDotnet
				s.cfg.Garnet = true
				s.v.CacheEngine = "Garnet 2.2"
			} else if path, e := exec.LookPath("redis-server.exe"); e == nil {
				s.cfg.Cache = path
				s.cfg.Garnet = false
				s.v.CacheEngine = "Redis"
			}
		}
		// Discover portable Windows MySQL 8.4 preview runtime or local MySQL installation.
		portableMySQL := filepath.Join(portableDir, "mysql84")
		mysqlReady := runtimefetch.VerifyUnpacked(context.Background(), "win-mysql-preview", portableDir) == nil
		if s.cfg.MySQLHome != "" && strings.EqualFold(filepath.Clean(s.cfg.MySQLHome), filepath.Clean(portableMySQL)) && !mysqlReady {
			s.cfg.MySQLHome = ""
		}
		if !executable(jvm.Bin(s.cfg.MySQLHome, "mysqld")) || !executable(jvm.Bin(s.cfg.MySQLHome, "mysql")) {
			if mysqlReady {
				s.cfg.MySQLHome = portableMySQL
			} else if pf := os.Getenv("ProgramFiles"); pf != "" {
				if matches, err := filepath.Glob(filepath.Join(pf, "MySQL", "MySQL Server *")); err == nil {
					for _, dir := range matches {
						if executable(jvm.Bin(dir, "mysql")) && executable(jvm.Bin(dir, "mysqld")) {
							s.cfg.MySQLHome = dir
							break
						}
					}
				}
			}
		}
		return
	}

	if runtime.GOOS != "darwin" {
		os.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))
		s.v.CanSign = release.SigningReady()
		s.cfg.JavaHome = jvm.Home(17, s.cfg.JavaHome)
		return
	}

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
