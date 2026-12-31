package release

import (
	"archive/zip"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"strings"
	"testing"
)

// minimalMachO64 builds a valid 64-bit arm64 Mach-O header accepted by debug/macho on every OS.
func minimalMachO64() []byte {
	var hdr [32]byte
	binary.LittleEndian.PutUint32(hdr[0:4], 0xfeedfacf) // MH_MAGIC_64
	binary.LittleEndian.PutUint32(hdr[4:8], 0x0100000c) // CPU_TYPE_ARM64
	binary.LittleEndian.PutUint32(hdr[8:12], 0)         // CPU_SUBTYPE_ARM64_ALL
	binary.LittleEndian.PutUint32(hdr[12:16], 2)        // MH_EXECUTE
	binary.LittleEndian.PutUint32(hdr[16:20], 0)        // ncmds
	binary.LittleEndian.PutUint32(hdr[20:24], 0)        // sizeofcmds
	binary.LittleEndian.PutUint32(hdr[24:28], 0)        // flags
	binary.LittleEndian.PutUint32(hdr[28:32], 0)        // reserved
	return hdr[:]
}

func writeTestMacBundle(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	jarPath := filepath.Join(dir, "app.jar")
	jf, err := os.Create(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(jf)
	mf, err := zw.Create("META-INF/MANIFEST.MF")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mf.Write([]byte("Manifest-Version: 1.0\nMain-Class: demo.App\n")); err != nil {
		t.Fatal(err)
	}
	cls, err := zw.Create("demo/App.class")
	if err != nil {
		t.Fatal(err)
	}
	// Minimal Java 17 class header: CAFEBABE, minor=0, major=61 (Java 17).
	if _, err := cls.Write([]byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 61}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := jf.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(jarPath)
	if err != nil {
		t.Fatal(err)
	}
	jarSum, err := HashContext(t.Context(), jarPath)
	if err != nil {
		t.Fatal(err)
	}
	rep := build.Report{
		Project: detect.Project{
			Version: detect.Version,
			Adapt:   &detect.Plan{Tool: "jar", Framework: "http", Runtime: 17, Entry: "/"},
		},
		Files: []build.Entry{{Path: "app.jar", Bytes: st.Size(), SHA256: jarSum}},
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPublishMacOSBundleAndVerify(t *testing.T) {
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "studio-darwin-arm64"), minimalMachO64(), 0700); err != nil {
		t.Fatal(err)
	}
	if !HasMacLauncher(binDir) {
		t.Fatal("HasMacLauncher returned false for valid Mach-O arm64 binary")
	}

	bundleDir := filepath.Join(t.TempDir(), "bundle")
	writeTestMacBundle(t, bundleDir)

	// Fake macOS JRE directory to verify runtime embedding & exec bits.
	jreDir := filepath.Join(t.TempDir(), "jre")
	if err := os.MkdirAll(filepath.Join(jreDir, "Contents", "Home", "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jreDir, "Contents", "Home", "bin", "java"), minimalMachO64(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jreDir, "Contents", "Home", "release"), []byte("JAVA_VERSION=\"17\"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"lib/server/libjvm.dylib", "lib/modules"} {
		file := filepath.Join(jreDir, "Contents", "Home", filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outDir := t.TempDir()
	dest := filepath.Join(outDir, "Demo-1.7.0-macOS.zip")
	prod := Product{
		ID:      "p-1700000000000001",
		Title:   "Demo App",
		Version: "1.7.0",
	}

	for _, root := range []string{bundleDir, jreDir} {
		nested := filepath.Join(root, "out", "nested.zip")
		if err := PublishMacOS(t.Context(), binDir, bundleDir, nested, prod, "", jreDir, nil); err == nil {
			t.Fatal("accepted export inside its input")
		}
		if _, err := os.Lstat(filepath.Dir(nested)); !os.IsNotExist(err) {
			t.Fatal("created output inside input", err)
		}
	}
	if err := PublishMacOS(t.Context(), binDir, bundleDir, dest, prod, "", jreDir, nil); err != nil {
		t.Fatalf("PublishMacOS failed: %v", err)
	}
	if err := VerifyMacOSPackage(t.Context(), dest); err != nil {
		t.Fatalf("VerifyMacOSPackage failed: %v", err)
	}

	// Verify .sha256 sidecar matches actual archive digest.
	sum, err := HashContext(t.Context(), dest)
	if err != nil {
		t.Fatal(err)
	}
	side, err := os.ReadFile(dest + ".sha256")
	if err != nil || strings.TrimSpace(string(side)) != sum+"  Demo-1.7.0-macOS.zip" {
		t.Fatalf("unexpected macOS sidecar: %q err=%v", string(side), err)
	}

	// Verify embedded JRE java binary has Unix exec bit inside the ZIP.
	zr, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	foundJava := false
	for _, f := range zr.File {
		if f.Name == "Demo App.app/Contents/Resources/runtime/java/bin/java" {
			foundJava = true
			if f.Mode()&0111 == 0 {
				t.Fatalf("embedded java missing exec mode: %v", f.Mode())
			}
		}
	}
	if !foundJava {
		t.Fatal("embedded macOS JRE bin/java missing from archive")
	}

	// Refuses to overwrite existing archive.
	if err := PublishMacOS(t.Context(), binDir, bundleDir, dest, prod, "", "", nil); err == nil {
		t.Fatal("PublishMacOS overwrote existing archive")
	}
}

func TestMacRejectsStaleOrIncompletePayload(t *testing.T) {
	dir := t.TempDir()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "studio"), minimalMachO64(), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestMacBundle(t, dir)
	product := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "2.0.1"}
	dest := filepath.Join(t.TempDir(), "Demo-macOS.zip")
	if err := PublishMacOS(t.Context(), bin, dir, dest, product, "", "", nil); err != nil {
		t.Fatal(err)
	}
	src, err := zip.OpenReader(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	for _, mode := range []string{"missing", "changed", "same-size", "duplicate", "extra", "malformed-manifest", "nested-root"} {
		t.Run(mode, func(t *testing.T) {
			bad := filepath.Join(t.TempDir(), "invalid.zip")
			f, err := os.Create(bad)
			if err != nil {
				t.Fatal(err)
			}
			zw := zip.NewWriter(f)
			for _, item := range src.File {
				if mode == "nested-root" {
					itemCopy := *item
					itemCopy.Name = "nested/" + item.Name
					item = &itemCopy
				}
				jar := strings.HasSuffix(item.Name, "/app/app.jar")
				if jar && mode == "missing" {
					continue
				}
				if jar && mode == "same-size" {
					w, err := zw.Create(item.Name)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = w.Write(make([]byte, int(item.UncompressedSize64))); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if (jar && mode == "changed") || (mode == "malformed-manifest" && strings.HasSuffix(item.Name, "/app/manifest.json")) {
					w, err := zw.Create(item.Name)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = w.Write([]byte("{\"Project\":")); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err := zw.Copy(item); err != nil {
					t.Fatal(err)
				}
				if jar && mode == "duplicate" {
					if err := zw.Copy(item); err != nil {
						t.Fatal(err)
					}
				}
			}
			if mode == "extra" {
				if _, err := zw.Create("Demo.app/Contents/Resources/app/extra.txt"); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if err := VerifyMacOSPackage(t.Context(), bad); err == nil {
				t.Fatal("accepted incomplete or inconsistent application")
			}
		})
	}
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "stale.zip")
	if err := PublishMacOS(t.Context(), bin, dir, out, product, "", "", nil); err == nil {
		t.Fatal("exported an untracked payload")
	}
	for _, name := range []string{out, out + ".sha256"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("published failed export", name)
		}
	}
}

func TestMacFullJavaRequiresRuntime(t *testing.T) {
	bundle := t.TempDir()
	writeTestMacBundle(t, bundle)
	t.Setenv("P2A_JAVA17", t.TempDir())
	if _, err := MacJavaHome(bundle, ""); err == nil {
		t.Fatal("a full export silently dropped Java")
	}
}

func TestMacInvalidJRE(t *testing.T) {
	bundle := t.TempDir()
	writeTestMacBundle(t, bundle)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "studio"), minimalMachO64(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"wrong-java", "wrong-platform", "library", "wrong-cpu", "missing-libs"} {
		t.Run(mode, func(t *testing.T) {
			home := t.TempDir()
			if err := os.Mkdir(filepath.Join(home, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			java, version := minimalMachO64(), "17"
			switch mode {
			case "wrong-java":
				version = "21"
			case "library":
				binary.LittleEndian.PutUint32(java[12:16], 6)
			case "wrong-platform":
				java = []byte("invalid")
			case "wrong-cpu":
				binary.LittleEndian.PutUint32(java[4:8], 0x01000007)
			}
			if err := os.WriteFile(filepath.Join(home, "bin", "java"), java, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, "release"), []byte("JAVA_VERSION="+version), 0600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(t.TempDir(), "out.zip")
			product := Product{ID: "p-0123456789abcdef", Title: "Demo", Version: "2.0.1"}
			err := PublishMacOS(t.Context(), bin, bundle, dest, product, "", home, nil)
			if err == nil || mode == "wrong-cpu" && !strings.Contains(err.Error(), "架构") {
				t.Fatal("accepted or misclassified invalid JRE", err)
			}
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatal("invalid JRE published")
			}
		})
	}
}
