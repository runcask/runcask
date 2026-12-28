package probe

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
)

func TestRejectBadFrames(t *testing.T) {
	for _, raw := range []string{"$-2\r\n", "$1000000000\r\n", "$3\r\nxy\r\n", "*9000\r\n", "*1\r\n", "-ERR bad\r\n"} {
		if _, e := reply(bufio.NewReader(strings.NewReader(raw)), 0); e == nil {
			t.Fatal("accepted malformed frame")
		}
	}
}
func TestCache(t *testing.T) {
	for _, key := range []string{"P2A_REDIS", "P2A_GARNET"} {
		t.Run(key, func(t *testing.T) {
			path := os.Getenv(key)
			if path == "" {
				t.Skip("cache fixture not configured")
			}
			po, e := ports()
			if e != nil {
				t.Fatal(e)
			}
			i := instance{ctx: context.Background(), cfg: Config{Cache: path, Dotnet: os.Getenv("P2A_DOTNET"), Garnet: key == "P2A_GARNET"}, cachePort: po[0], dir: t.TempDir(), secret: random(), report: &Result{}}
			p, e := i.startCache()
			if e != nil {
				t.Fatal(e)
			}
			defer p.stop()
			if e = i.checkCache(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
