package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPanelGate(t *testing.T) {
	const origin = "http://127.0.0.1:12778"
	file := filepath.Join(t.TempDir(), "url")
	g, err := newPanelGate(origin, file)
	if err != nil {
		t.Fatal(err)
	}
	call := func(path string, c *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", origin+path, nil)
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		if g.allow(w, r, "test") {
			w.WriteHeader(204)
		}
		return w
	}
	launch := g.ticket
	for _, p := range []string{"/", "/api", g.scope + "/", g.scope + "/api"} {
		if res := call(p, nil); res.Code != 403 || strings.Contains(res.Header().Get("Content-Security-Policy"), "test") {
			t.Fatal("missing auth")
		}
	}
	w := call(launch, nil)
	if w.Code != 303 || call(launch, nil).Code != 403 {
		t.Fatal("ticket replay")
	}
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || call(g.scope+"/api", c).Code != 204 || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("session")
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != origin+g.ticket || g.ticket == launch {
		t.Fatal("rotation")
	}
	c.Value = "wrong"
	if call(g.scope+"/", c).Code != 403 {
		t.Fatal("bad cookie")
	}
}
