package probe

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"slices"
	"testing"
	"time"
)

func TestGatewayOptions(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, r.URL.Path)
	}))
	defer upstream.Close()
	dir := t.TempDir()
	web := filepath.Join(dir, "web")
	if e := os.Mkdir(web, 0700); e != nil {
		t.Fatal(e)
	}
	for n, s := range map[string]string{"index.html": "page", "read.me": "file"} {
		if e := os.WriteFile(filepath.Join(web, n), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := &detect.Plan{Frontend: "ui", Routes: []string{"/files", "/ws"}, HeapMB: 640, Health: "/fail", Strip: true}
	i := instance{ctx: ctx, dir: dir, cfg: Config{Bundle: dir}, project: detect.Project{Adapt: a, API: "/api"}, web: upstream.Listener.Addr().(*net.TCPAddr).Port}
	if i.httpReady() {
		t.Fatal("accepted 404 for explicit health check")
	}
	a.Health = "/ready"
	if !i.httpReady() {
		t.Fatal("readiness endpoint")
	}
	args, e := i.launchArgs()
	if e != nil || !slices.Contains(args, "-Xmx640m") {
		t.Fatal("missing heap", e)
	}
	i.onReady = func(origin string) {
		defer cancel()
		for path, want := range map[string]string{"/user/a.b": "page", "/read.me": "file", "/missing.js": "404", "/files/a.png": "/files/a.png", "/ws": "/ws", "/api/foo": "/foo", "/files2": "page"} {
			req, _ := http.NewRequestWithContext(ctx, "GET", origin+path, nil)
			req.Header.Set("Accept", "text/html")
			res, e := (&http.Client{Timeout: 3 * time.Second}).Do(req)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if want == "404" {
				if res.StatusCode != 404 {
					t.Fatal("lost 404")
				}
			} else if res.StatusCode != 200 || string(b) != want {
				t.Errorf("%s: %d %q", path, res.StatusCode, b)
			}
		}
	}
	if e = i.preview(5*time.Second, &child{done: make(chan struct{})}, nil, nil); e != nil {
		t.Fatal(e)
	}
}
