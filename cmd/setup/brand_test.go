package main

import "testing"

func TestNativeInstallerOptions(t *testing.T) {
	if welcomeButtons(confirm) != 6 || welcomeButtons(cancelable) != 14 {
		t.Fatal("unexpected button set")
	}
	if progressColor("#1278EF") != 0xef7812 || progressColor("bad") != progressColor("#10695c") {
		t.Fatal("invalid COLORREF")
	}
}
