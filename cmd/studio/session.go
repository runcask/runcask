package main

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
)

func secretID() string { var b [32]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

// The launch file is private to the desktop user. Each redemption publishes a
// replacement before redirecting, so a second launch never needs the old URL.
type panelGate struct {
	sync.Mutex
	origin, link, ticket, scope, session string
}

func newPanelGate(origin, link string) (*panelGate, error) {
	g := &panelGate{origin: origin, link: link, scope: "/s/" + secretID(), session: secretID()}
	return g, g.rotate()
}
func (g *panelGate) rotate() error {
	next := "/launch/" + secretID()
	if err := writeMetadata(g.link, []byte(g.origin+next)); err != nil {
		return err
	}
	g.ticket = next
	return nil
}
func (g *panelGate) allow(w http.ResponseWriter, r *http.Request, nonce string) bool {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	g.Lock()
	defer g.Unlock()
	cookieName := "studio_" + g.scope[3:15]
	if r.Method == http.MethodGet && r.URL.Path == g.ticket {
		if err := g.rotate(); err != nil {
			http.Error(w, "Unable to start session", 503)
			return false
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Path: g.scope + "/", Value: g.session, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, g.scope+"/", http.StatusSeeOther)
		return false
	}
	c, e := r.Cookie(cookieName)
	if e != nil || c.Value != g.session || !strings.HasPrefix(r.URL.Path, g.scope+"/") {
		http.Error(w, "请从工作台重新打开。", http.StatusForbidden)
		return false
	}
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	r.URL.Path = strings.TrimPrefix(r.URL.Path, g.scope)
	return true
}
