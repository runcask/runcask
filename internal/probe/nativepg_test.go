package probe

import (
	"context"
	byteorder "encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"slices"
	"strings"
	"testing"
	"time"
)

// Run against the same three PostgreSQL executables included in portable distributions.
func TestNativePostgresLifecycle(t *testing.T) {
	if _, err := os.Stat(binary(filepath.Join(jvm.Portable(), "pg17"), "postgres")); os.IsNotExist(err) {
		t.Skip("requires portable PostgreSQL 17")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	i := instance{ctx: ctx, dir: t.TempDir(), master: random(), app: random(), project: detect.Project{DBKind: "postgresql", Database: "Visit-DB", Adapt: &detect.Plan{Tool: "node"}}}
	got, err := i.initNativePostgres([]detect.SQLFile{{Name: "base.sql", Text: "CREATE TABLE visit(id integer PRIMARY KEY); INSERT INTO visit VALUES(7);"}}, false)
	if err != nil || !slices.Equal(got, []string{"visit"}) {
		t.Fatalf("bootstrap %v %v", got, err)
	}
	got, err = i.initNativePostgres([]detect.SQLFile{{Name: "V2__log.sql", Text: "CREATE TABLE \"记录\" AS SELECT * FROM visit;"}}, true)
	if err != nil || !slices.Equal(got, []string{"visit", "记录"}) {
		t.Fatalf("restart & migration %v %v", got, err)
	}
	_, err = i.initNativePostgres([]detect.SQLFile{{Name: "V3__error.sql", Text: "SELECT 1;"}, {Name: "V4__duplicate.sql", Text: "INSERT INTO visit VALUES (7);"}}, true)
	if err == nil || !strings.Contains(err.Error(), "V4__duplicate.sql") || !strings.Contains(err.Error(), "23505") || strings.Contains(err.Error(), "INSERT") {
		t.Fatalf("expected segment and SQLState only, got %v", err)
	}
	i.app = random()
	if _, err = i.initNativePostgres(nil, true); err == nil {
		t.Fatal("a different application password must not work")
	}
}

func TestNativePostgresResponses(t *testing.T) {
	for _, tc := range []struct {
		tag          byte
		body, detail string
	}{
		{'Z', "T", "事务"},
		{'G', "", "COPY"},
		{'D', "x", "协议"},
		{'E', "SERROR\x00C23505\x00Mprivate-detail\x00\x00", "SQLState 23505"},
		{'E', "Mprivate-detail\x00\x00", "执行失败"},
	} {
		a, b := net.Pipe()
		deadline := time.Now().Add(3 * time.Second)
		_ = a.SetDeadline(deadline)
		_ = b.SetDeadline(deadline)
		done := make(chan error, 1)
		go func() { defer b.Close(); done <- (pgSession{b}).send(tc.tag, tc.body) }()
		_, err := (pgSession{a}).ready(true)
		a.Close()
		if e := <-done; e != nil {
			t.Fatal(e)
		}
		if err == nil || !strings.Contains(err.Error(), tc.detail) || strings.Contains(err.Error(), "private-detail") {
			t.Fatalf("tag %c: %v", tc.tag, err)
		}
	}
}
func TestNativePostgresFrameBounds(t *testing.T) {
	for _, n := range []uint32{0, 3, 16<<20 + 1} {
		a, b := net.Pipe()
		go func() { defer b.Close(); _, _ = b.Write(byteorder.BigEndian.AppendUint32([]byte{'C'}, n)) }()
		_, _, err := (pgSession{a}).read()
		a.Close()
		if !errors.Is(err, errPGFrame) {
			t.Fatalf("accepted frame of size %d: %v", n, err)
		}
	}
}

func TestNativePostgresCancelDuringStartup(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			var header [4]byte
			_, err = io.ReadFull(conn, header[:])
			cancel()
			if err == nil {
				_, err = io.Copy(io.Discard, conn)
			}
		}
		started <- err
	}()
	i := instance{ctx: ctx, port: listener.Addr().(*net.TCPAddr).Port}
	err = i.withPG("p2a", random(), "sample", func(pgSession) error { return errors.New("unexpected login") })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled login: %v", err)
	}
	if e := <-started; e != nil {
		t.Fatalf("server did not close: %v", e)
	}
}
