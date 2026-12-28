package main

import (
	"context"
	"testing"
)

func TestTrayShutdown(t *testing.T) {
	s := &studio{}
	s.ctx, s.shutdown = context.WithCancel(t.Context())
	defer s.shutdown()
	s.v.Busy = true
	s.v.Task = "restore"
	if s.quitFromTray() || s.ctx.Err() != nil {
		t.Fatal("interrupted a restore")
	}
	service, stop := context.WithCancel(t.Context())
	defer stop()
	s.stop = stop
	s.v.Task = "start"
	s.v.Updates.Source.Auto = true
	if !s.quitFromTray() || service.Err() == nil || s.ctx.Err() == nil || !s.updates.apply {
		t.Fatal("shutdown incomplete")
	}
}
