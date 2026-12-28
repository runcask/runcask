package jvm

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGradle25Resolution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script fixture")
	}
	portable := t.TempDir()
	binDir := t.TempDir()
	t.Setenv("P2A_PORTABLE", portable)
	t.Setenv("PATH", binDir)

	writeScript := func(path, version string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		body := "#!/bin/sh\necho '------------------------------------------------------------'\necho 'Gradle " + version + "'\n"
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}

	sysGradle := filepath.Join(binDir, "gradle")
	writeScript(sysGradle, "9.2.1")
	if got := Gradle(25); got != sysGradle {
		t.Fatalf("expected system gradle 9 path %q, got %q", sysGradle, got)
	}

	writeScript(sysGradle, "8.14.3")
	if got := Gradle(25); got != "gradle9" {
		t.Fatalf("expected gradle9 fallback for system gradle 8, got %q", got)
	}

	portableGradle9 := filepath.Join(portable, "gradle-9.2.1", "bin", "gradle")
	writeScript(portableGradle9, "9.2.1")
	if got := Gradle(25); got != portableGradle9 {
		t.Fatalf("expected portable gradle 9 %q, got %q", portableGradle9, got)
	}
}
