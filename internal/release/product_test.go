package release

import (
	"strings"
	"testing"
)

func TestProductMetadata(t *testing.T) {
	for _, p := range []Product{{ID: "../xxx", Title: "a", Version: "1.0"}, {ID: "C2C", Title: "a/dir", Version: "1.0"}, {ID: "C2C", Title: "ok", Version: "abc"}, {ID: "p-123456789abcdef0", Title: "abc.", Version: "1.0"}} {
		if p.Validate() == nil {
			t.Fatal("invalid product", p)
		}
	}
	p := Product{ID: "p-123456789abcdef0", Title: "演示项目 A", Version: "1.0.0-beta1"}
	if p.Validate() != nil {
		t.Fatal("valid metadata rejected")
	}
	if _, e := readProduct(strings.NewReader(strings.Repeat(" ", 2049))); e == nil {
		t.Fatal("oversized")
	}
}

func TestBrandValidation(t *testing.T) {
	for _, b := range []Branding{{Accent: "red"}, {Publisher: "bad\x00"}, {Splash: strings.Repeat("字", 51)}, {Welcome: "line\nline"}} {
		if b.Validate() == nil {
			t.Fatal("invalid branding")
		}
	}
	if (Branding{Accent: "#153b6f", Welcome: "校园集市"}).Validate() != nil {
		t.Fatal("valid brand")
	}
	p, e := readProduct(strings.NewReader(`{"ID":"C2C","Version":"1.0","Title":"Old"}`))
	if e != nil || p.Brand != (Branding{}) {
		t.Fatal("legacy package incompatible")
	}
}
