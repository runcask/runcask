package main

import (
	"context"
	"os"
	"path/filepath"
	"project2app/internal/probe"
	"testing"
	"time"
)

func TestStudioBackupActions(t *testing.T) {
	base := os.Getenv("P2A_SUITE")
	if base == "" {
		t.Skip("requires HTTP sample")
	}
	for _, mode := range []string{"builder", "desktop"} {
		t.Run(mode, func(t *testing.T) {
			s := library(t)
			s.ctx = t.Context()
			s.v.Mode = mode
			s.cfg.Bundle = filepath.Join(base, "http8")
			ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
			defer cancel()
			if err := probe.Persistent(ctx, s.cfg, s.root, func(string) {}, func(string) { cancel() }); err != nil {
				t.Fatal(err)
			}
			run := func(action, id string) {
				t.Helper()
				if err := s.do(action, id); err != nil {
					t.Fatal(err)
				}
				until := time.Now().Add(10 * time.Second)
				for {
					s.Lock()
					busy, phase, msg := s.v.Busy, s.v.Phase, s.v.Message
					s.Unlock()
					if !busy {
						if phase != "已停止" {
							t.Fatalf("%s %s %s", action, phase, msg)
						}
						return
					}
					if time.Now().After(until) {
						t.Fatal(action, "timeout")
					}
					time.Sleep(time.Millisecond * 10)
				}
			}
			run("backup", "")
			ids := probe.Backups(s.root)
			if len(ids) != 1 {
				t.Fatal(ids)
			}
			run("verifyBackup", ids[0])
			if c := s.v.BackupCheck; c == nil || c.ID != ids[0] || c.Engine != "无数据库" {
				t.Fatal(c)
			}
			if err := os.Rename(filepath.Join(s.root, "current"), filepath.Join(s.root, "previous-"+ids[0])); err != nil {
				t.Fatal(err)
			}
			if s.do("recoverData", "wrong") == nil {
				t.Fatal("wrong recovery accepted")
			}
			run("recoverData", ids[0])
			if s.v.BackupCheck != nil {
				t.Fatal("stale backup result")
			}
			run("restore", ids[0])
			if len(probe.Backups(s.root)) != 2 {
				t.Fatal("no automatic rollback backup")
			}
		})
	}
}
