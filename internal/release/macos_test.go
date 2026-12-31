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
	binary.LittleEndian.PutUint32(hdr[0:4], 0xfeedfacf)  // MH_MAGIC_64
	binary.LittleEndian.PutUint32(hdr[4:8], 0x0100000c)  // CPU_TYPE_ARM64
	binary.LittleEndian.PutUint32(hdr[8:12], 0)          // CPU_SUBTYPE_ARM64_ALL
	binary.LittleEndian.PutUint32(hdr[12:16], 2)         // MH_EXECUTE
	binary.LittleEndian.PutUint32(hdr[16:20], 0)         // ncmds
	binary.LittleEndian.PutUint32(hdr[20:24], 0)         // sizeofcmds
	binary.LittleEndian.PutUint32(hdr[24:28], 0)         // flags
	binary.LittleEndian.PutUint32(hdr[28:32], 0)         // reserved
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
			Adapt:   &detect.Plan{Tool: "jar", Framework: "http", Runtime: 17},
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
	if err := os.WriteFile(filepath.Join(jreDir, "Contents", "Home", "bin", "java"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jreDir, "Contents", "Home", "release"), []byte("JAVA_VERSION=\"17\"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	outDir := t.TempDir()
	dest := filepath.Join(outDir, "Demo-1.7.0-macOS.zip")
	prod := Product{
		ID:      "p-1700000000000001",
		Title:   "Demo App",
		Version: "1.7.0",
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
