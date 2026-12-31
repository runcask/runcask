package detect

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGradleWrapperPlatformConsistency(t *testing.T) {
	if got := GradleWrapperFile("windows"); got != "gradlew.bat" {
		t.Fatalf("windows wrapper file = %q, want gradlew.bat", got)
	}
	if got := GradleWrapperFile("darwin"); got != "gradlew" {
		t.Fatalf("darwin wrapper file = %q, want gradlew", got)
	}

	makeProj := func(files ...string) (*os.Root, string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "build.gradle"), []byte("plugins { id 'application' }\n"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(dir, f), []byte("wrapper\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		r, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { r.Close() })
		return r, dir
	}

	unixOnly, unixDir := makeProj("gradlew")
	if !hasGradleWrapper(unixOnly, ".", "darwin") || hasGradleWrapper(unixOnly, ".", "windows") {
		t.Fatal("unix-only gradlew mismatch across platforms")
	}

	winOnly, winDir := makeProj("gradlew.bat")
	if hasGradleWrapper(winOnly, ".", "darwin") || !hasGradleWrapper(winOnly, ".", "windows") {
		t.Fatal("windows-only gradlew.bat mismatch across platforms")
	}

	both, bothDir := makeProj("gradlew", "gradlew.bat")
	if !hasGradleWrapper(both, ".", "darwin") || !hasGradleWrapper(both, ".", "windows") {
		t.Fatal("both wrappers should match on both platforms")
	}

	// Verify Inspect sets Adapt.Wrapper consistently for the current OS.
	pUnix := Inspect(unixDir, Choices{Framework: "http", DB: "none", Cache: "off"})
	pWin := Inspect(winDir, Choices{Framework: "http", DB: "none", Cache: "off"})
	pBoth := Inspect(bothDir, Choices{Framework: "http", DB: "none", Cache: "off"})
	if runtime.GOOS == "windows" {
		if pUnix.Adapt.Wrapper || !pWin.Adapt.Wrapper || !pBoth.Adapt.Wrapper {
			t.Fatalf("windows Inspect wrapper flags wrong: unix=%v win=%v both=%v", pUnix.Adapt.Wrapper, pWin.Adapt.Wrapper, pBoth.Adapt.Wrapper)
		}
	} else {
		if !pUnix.Adapt.Wrapper || pWin.Adapt.Wrapper || !pBoth.Adapt.Wrapper {
			t.Fatalf("unix Inspect wrapper flags wrong: unix=%v win=%v both=%v", pUnix.Adapt.Wrapper, pWin.Adapt.Wrapper, pBoth.Adapt.Wrapper)
		}
	}
}
