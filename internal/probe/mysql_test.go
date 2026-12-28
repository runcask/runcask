package probe

import (
	"context"
	"os"
	"project2app/internal/build"
	"testing"
	"time"
)

func TestC2CMySQL(t *testing.T) {
	bundle := os.Getenv("P2A_FIXTURE")
	home := os.Getenv("P2A_MYSQL")
	if bundle == "" || home == "" {
		t.Skip("private runtime fixture not configured")
	}
	if e := build.Verify(bundle); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s, e := seedText(bundle)
	if e != nil {
		t.Fatal(e)
	}
	ports, e := ports()
	if e != nil {
		t.Fatal(e)
	}
	i := instance{ctx: ctx, dir: t.TempDir(), cfg: Config{MySQLHome: home}, port: ports[0], master: random(), secret: random(), app: random()}
	if e = i.initDB(); e != nil {
		t.Fatal(e)
	}
	for round := range 2 {
		p, e := i.startDB()
		if e != nil {
			t.Fatal(e)
		}
		defer p.stop()
		if round == 0 {
			if e = i.seed(s); e != nil {
				t.Fatal(e)
			}
		}
		c, e := i.counts()
		if e != nil {
			t.Fatal(e)
		}
		t.Log(round, c)
		if e = i.shutdownDB(p); e != nil {
			t.Fatal(e)
		}
	}
}
