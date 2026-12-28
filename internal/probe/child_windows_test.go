package probe

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateService(t *testing.T) {
	if file := os.Getenv("P2A_TEST_SIGNAL_PATH"); file != "" {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt)
		if os.WriteFile(file, []byte("ready"), 0600) != nil {
			os.Exit(10)
		}
		select {
		case <-ch:
			if os.WriteFile(file, []byte("stopped"), 0600) != nil {
				os.Exit(11)
			}
			os.Exit(0)
		case <-time.After(20 * time.Second):
			os.Exit(12)
		}
	}
	file := filepath.Join(t.TempDir(), "state")
	cmd := exec.Command(os.Args[0], "-test.run=^TestPrivateService$")
	cmd.Env = append(os.Environ(), "P2A_TEST_SIGNAL_PATH="+file)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	defer signal.Stop(ch)
	p, e := start(cmd)
	if e != nil {
		t.Fatal(e)
	}
	defer p.stop()
	deadline := time.Now().Add(10 * time.Second)
	for {
		b, _ := os.ReadFile(file)
		if string(b) == "ready" {
			break
		}
		if !p.alive() || time.Now().After(deadline) {
			t.Fatal("startup")
		}
		time.Sleep(30 * time.Millisecond)
	}
	p.stop()
	b, _ := os.ReadFile(file)
	if string(b) != "stopped" {
		t.Fatal("no graceful exit")
	}
	select {
	case <-ch:
		t.Fatal("parent interrupted")
	case <-time.After(300 * time.Millisecond):
	}
}
func TestServiceExitsAtStart(t *testing.T) {
	if os.Getenv("P2A_TEST_IMMEDIATE_EXIT") == "1" {
		os.Exit(19)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestServiceExitsAtStart$")
	cmd.Env = append(os.Environ(), "P2A_TEST_IMMEDIATE_EXIT=1")
	p, e := start(cmd)
	if e != nil {
		t.Fatal(e)
	}
	defer p.stop()
	select {
	case <-p.done:
		if cmd.ProcessState.ExitCode() != 19 {
			t.Fatal(cmd.ProcessState)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("process never resumed")
	}
}
