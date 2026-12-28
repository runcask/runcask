package detect

import (
	"archive/zip"
	"bytes"
	"testing"
)

func TestMixedVersionJar(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	m, _ := z.Create("META-INF/MANIFEST.MF")
	m.Write([]byte("Main-Class: demo.Main\r\n"))
	for name, v := range map[string]byte{"demo/Main.class": 52, "demo/Service.class": 65, "META-INF/versions/23/demo/Service.class": 67, "module-info.class": 67} {
		w, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		w.Write([]byte{202, 254, 186, 190, 0, 0, 0, v})
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	r, e := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if e != nil {
		t.Fatal(e)
	}
	_, required, e := JarEntry(r)
	if required != 21 || e != nil {
		t.Fatal(required, e)
	}
}
