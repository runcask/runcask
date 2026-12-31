package jvm

import (
	"fmt"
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

func TestRuntimeHomeMatchingVersion(t *testing.T) {
	makeHome := func(ver string) string {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "bin"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(Bin(dir, "java"), []byte("fixture"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "release"), []byte("JAVA_VERSION=\""+ver+"\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	t.Setenv("P2A_RUNTIMES", t.TempDir())
	for _, v := range []int{8, 17, 21, 25} {
		ver := fmt.Sprint(v) + ".0.1"
		if v == 8 {
			ver = "1.8.0_402"
		}
		bundled, host := makeHome(ver), makeHome(ver)
		env := fmt.Sprintf("P2A_JAVA%d", v)
		t.Setenv(env, "")
		t.Setenv("JAVA_HOME", host)
		t.Setenv("P2A_JAVA", host)
		if got := Home(v, bundled); got != bundled {
			t.Errorf("Java %d ignored bundled runtime: %s", v, got)
		}
		if got := Home(v, makeHome("11.0.3")); got != host {
			t.Errorf("Java %d kept an incompatible runtime: %s", v, got)
		}
		t.Setenv(env, host)
		if got := Home(v, bundled); got != host {
			t.Errorf("Java %d ignored explicit override: %s", v, got)
		}
	}
}
