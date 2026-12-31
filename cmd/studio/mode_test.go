package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveStudioModeDesktopVsBuilder(t *testing.T) {
	// 1. Installed receiver directory with app/manifest.json -> desktop mode.
	installedProg := filepath.Join(t.TempDir(), "program")
	if err := os.MkdirAll(filepath.Join(installedProg, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(installedProg, "app", "manifest.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	mode, base := resolveStudioMode(installedProg, nil)
	if mode != "desktop" || base != installedProg {
		t.Fatalf("expected desktop mode at %s, got mode=%q base=%q", installedProg, mode, base)
	}
	// --builder explicitly overrides to builder mode.
	modeOverride, _ := resolveStudioMode(installedProg, []string{"--builder"})
	if modeOverride != "builder" {
		t.Fatalf("expected --builder override, got %q", modeOverride)
	}

	// 2. Source checkout with exe in local/bin/studio.exe (the exact Windows checkout layout!) -> builder mode at repo root!
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module runcask\n"), 0600); err != nil {
		t.Fatal(err)
	}
	localBin := filepath.Join(repo, "local", "bin")
	if err := os.MkdirAll(localBin, 0700); err != nil {
		t.Fatal(err)
	}
	mode2, base2 := resolveStudioMode(localBin, nil)
	if mode2 != "builder" || base2 != repo {
		t.Fatalf("expected builder mode rooted at %s, got mode=%q base=%q", repo, mode2, base2)
	}

	// 3. Portable distribution layout with exe in bin/ -> builder mode at parent root!
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "distribution.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	distBin := filepath.Join(dist, "bin")
	if err := os.MkdirAll(distBin, 0700); err != nil {
		t.Fatal(err)
	}
	mode3, base3 := resolveStudioMode(distBin, nil)
	if mode3 != "builder" || base3 != dist {
		t.Fatalf("expected builder mode rooted at %s, got mode=%q base=%q", dist, mode3, base3)
	}

	// 4. Exported macOS standalone .app bundle layout: Contents/MacOS/Runcask + Contents/Resources/app/manifest.json -> desktop mode!
	macApp := filepath.Join(t.TempDir(), "Demo.app")
	macExecDir := filepath.Join(macApp, "Contents", "MacOS")
	macResDir := filepath.Join(macApp, "Contents", "Resources")
	if err := os.MkdirAll(macExecDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(macResDir, "app"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macResDir, "app", "manifest.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	mode4, base4 := resolveStudioMode(macExecDir, nil)
	if mode4 != "desktop" || base4 != macResDir {
		t.Fatalf("expected macOS .app desktop mode at %s, got mode=%q base=%q", macResDir, mode4, base4)
	}
}
