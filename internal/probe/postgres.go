package probe

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/jvm"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func (i *instance) pgCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	home := filepath.Join(jvm.Portable(), "pg17")
	if runtime.GOOS == "windows" {
		candidates := []string{}
		if i.cfg.Bundle != "" {
			candidates = append(candidates, filepath.Join(filepath.Dir(i.cfg.Bundle), "runtime", "pg17"))
		}
		if i.cfg.JavaHome != "" {
			candidates = append(candidates, filepath.Join(filepath.Dir(i.cfg.JavaHome), "pg17"))
		}
		for _, bundled := range candidates {
			if st, err := os.Stat(binary(bundled, "postgres")); err == nil && st.Mode().IsRegular() {
				home = bundled
				break
			}
		}
	}
	cmd := i.command(ctx, binary(home, name), args...)
	cmd.Env = append(cmd.Env, "LC_ALL=C", "PATH="+filepath.Join(home, "bin")+string(os.PathListSeparator)+func() string {
		if runtime.GOOS == "windows" {
			return filepath.Join(os.Getenv("SYSTEMROOT"), "System32")
		}
		return "/usr/bin:/bin"
	}())
	return cmd
}
func (i *instance) initPG() error {
	if err := checkPGUser(); err != nil {
		return err
	}
	pwd, e := i.write(".pg-init", i.master+"\n")
	if e != nil {
		return e
	}
	defer os.Remove(pwd)
	cmd := i.pgCommand(i.ctx, "initdb", "-D", "data", "-U", "postgres", "--encoding=UTF8", "--locale=C", "--auth=scram-sha-256", "--pwfile="+pwd)
	if e = cmd.Run(); e != nil {
		if i.ctx.Err() != nil {
			return i.ctx.Err()
		}
		return errors.New("POSTGRES 初始化失败，请检查 PostgreSQL 17 组件和数据目录权限")
	}
	return nil
}
func (i *instance) startPG() (*child, error) {
	if err := checkPGUser(); err != nil {
		return nil, err
	}
	if _, e := os.Lstat(filepath.Join(i.dir, "data", "postmaster.pid")); !os.IsNotExist(e) {
		return nil, errors.New("POSTGRES 数据目录存在运行标记，请先核实数据库状态")
	}
	cmd := i.pgCommand(context.Background(), "postgres", "-D", "data", "-h", "127.0.0.1", "-p", strconv.Itoa(i.port), "-c", "unix_socket_directories=", "-c", "shared_buffers=32MB", "-c", "max_connections=40", "-c", "log_min_error_statement=panic")
	proc, e := start(cmd)
	if e != nil {
		return nil, e
	}
	e = i.ready(proc, "POSTGRES", 45*time.Second, func() bool {
		conn, e := net.DialTimeout("tcp4", local(i.port), time.Second)
		if e != nil {
			return false
		}
		conn.Close()
		b, e := os.ReadFile(filepath.Join(i.dir, "data", "postmaster.pid"))
		if e != nil {
			return false
		}
		lines := strings.Split(string(b), "\n")
		return len(lines) >= 8 && strings.TrimSpace(lines[0]) == strconv.Itoa(cmd.Process.Pid) && strings.TrimSpace(lines[7]) == "ready"
	})
	if e != nil {
		if proc.alive() {
			_ = i.stopPG(proc)
		}
		return nil, e
	}
	return proc, nil
}
func (i *instance) stopPG(proc *child) error {
	if !proc.alive() {
		return errors.New("POSTGRES 服务已异常退出")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	err := i.pgCommand(ctx, "pg_ctl", "-D", "data", "-m", "fast", "-w", "-t", "30", "stop").Run()
	if err != nil {
		select {
		case <-proc.done:
		case <-time.After(500 * time.Millisecond):
			proc.stop()
		}
		return errors.New("POSTGRES 未正常关闭")
	}
	select {
	case <-proc.done:
	case <-ctx.Done():
		proc.stop()
		return errors.New("POSTGRES 停止超时，请检查数据目录")
	}
	if !proc.cmd.ProcessState.Success() {
		return errors.New("POSTGRES 未正常关闭")
	}
	return nil
}
