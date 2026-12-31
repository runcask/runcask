// Package probe runs a disposable C2C compatibility test using explicit runtime paths.
package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/detect"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const Version = "0.2.0"

type Config struct {
	Bundle, JavaHome, MySQLHome, Cache, Dotnet, LogFile string
	Garnet                                              bool
}
type Counts struct{ Tables, Items, Orders, Escrow, Messages int }
type Result struct {
	Version, Platform, Java, MySQL, Cache, CacheVersion string
	Before, After                                       Counts
	Passed                                              []string
	Failure                                             string
	DurationMS                                          int64
}
type instance struct {
	health                   string
	serviceExit              chan error
	routes                   []serviceRoute
	extraEnv                 []string
	project                  detect.Project
	onReady                  func(string)
	ctx                      context.Context
	cfg                      Config
	dir, master, app, secret string
	port, web, cachePort     int
	report                   *Result
}

func (i *instance) pass(check string) {
	i.report.Passed = append(i.report.Passed, check)
	fmt.Fprintln(os.Stderr, "✓", check)
}
func random() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func ports() ([]int, error) { return reservePorts(3) }
func reservePorts(count int) (ports []int, err error) {
	for range count {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			return nil, e
		}
		defer l.Close()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	return
}
func binary(home, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(home, "bin", name)
}
func local(p int) string         { return "127.0.0.1:" + strconv.Itoa(p) }
func (c *Config) resolve() error                 { return c.resolveForAll(true, true, true) }
func (c *Config) resolveFor(db, cache bool) error { return c.resolveForAll(true, db, cache) }
func (c *Config) resolveForAll(java, db, cache bool) error {
	for _, path := range []*string{&c.Bundle, &c.JavaHome, &c.MySQLHome, &c.Cache, &c.Dotnet} {
		if !java && path == &c.JavaHome || !db && path == &c.MySQLHome || !cache && (path == &c.Cache || path == &c.Dotnet) {
			continue
		}
		if path == &c.Dotnet && *path == "" {
			continue
		}
		if *path == "" {
			return errors.New("MISSING_PATH 请提供完整的产物目录以及运行库路径")
		}
		a, e := filepath.Abs(*path)
		if e != nil {
			return e
		}
		*path = a
	}
	var files []string
	if java {
		files = append(files, binary(c.JavaHome, "java"))
	}
	if db {
		files = append(files, binary(c.MySQLHome, "mysql"), binary(c.MySQLHome, "mysqld"))
	}
	if cache {
		files = append(files, c.Cache)
	}
	for _, f := range files {
		st, e := os.Stat(f)
		if e != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("RUNTIME_MISSING 找不到 %s", filepath.Base(f))
		}
	}
	return nil
}

// Do not inherit Java options, Spring overrides or ambient MySQL credentials.
func (i *instance) command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, exe, args...)
	prepareCommand(cmd)
	cmd.Dir = i.dir
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "COMSPEC", "TEMP", "TMP", "TMPDIR", "LANG", "LC_ALL", "USERPROFILE", "LOCALAPPDATA"} {
		if val := os.Getenv(key); val != "" {
			cmd.Env = append(cmd.Env, key+"="+val)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+i.dir, "MYSQL_HOME="+i.dir, "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	if runtime.GOOS == "windows" {
		// Use only the staged components for DLL lookup, never another database installation.
		winPath := filepath.Join(os.Getenv("SYSTEMROOT"), "System32")
		if i.cfg.JavaHome != "" {
			winPath = filepath.Join(i.cfg.JavaHome, "bin") + ";" + winPath
		}
		cmd.Env = append(cmd.Env, "PATH="+winPath)
	}
	if i.cfg.Dotnet != "" {
		cmd.Env = append(cmd.Env, "DOTNET_ROOT="+i.cfg.Dotnet)
	}
	return cmd
}

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func start(cmd *exec.Cmd) (*child, error) {
	prepareService(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("PROCESS_START %s 启动失败，请核对架构与运行库", filepath.Base(cmd.Path))
	}
	release, e := guardService(cmd)
	if e != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, fmt.Errorf("PROCESS_JOB 无法管理子进程 %s，已停止启动: %w", filepath.Base(cmd.Path), e)
	}
	p := &child{cmd, make(chan struct{})}
	go func() { cmd.Wait(); release(); close(p.done) }()
	return p, nil
}
func (p *child) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}
func (p *child) stop() {
	if !p.alive() {
		return
	}
	if interruptService(p.cmd) {
		select {
		case <-p.done:
			return
		case <-time.After(8 * time.Second):
		}
	}
	_ = p.cmd.Process.Kill()
	<-p.done
}
func (i *instance) ready(p *child, label string, timeout time.Duration, test func() bool) error {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if !p.alive() {
			return fmt.Errorf("%s_EXIT 进程提前退出，请核对运行库和组件配置", label)
		}
		if test() && p.alive() {
			return nil
		}
		select {
		case e := <-i.serviceExit:
			return e
		case <-i.ctx.Done():
			return i.ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("%s_TIMEOUT 本机探测超时", label)
}
func (i *instance) write(name, data string) (string, error) {
	file := filepath.Join(i.dir, name)
	return file, os.WriteFile(file, []byte(data), 0600)
}
func (i *instance) version(exe string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(i.ctx, 12*time.Second)
	defer cancel()
	b, e := i.command(c, exe, args...).CombinedOutput()
	if e != nil {
		return "", fmt.Errorf("VERSION %s 无法启动，请检查依赖", filepath.Base(exe))
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")[0], nil
}
