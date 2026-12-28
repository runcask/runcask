//go:build !windows

package probe

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestStateEnvelope(t *testing.T) {
	t.Setenv("P2A_STATE_KEY_DIR", filepath.Join(t.TempDir(), "keys"))
	raw := []byte(`{"App":"example"}`)
	enc, e := protect(raw, true)
	if e != nil || bytes.Contains(enc, raw) {
		t.Fatal(e)
	}
	for _, v := range [][]byte{raw, enc} {
		got, e := protect(v, false)
		if e != nil || !bytes.Equal(got, raw) {
			t.Fatal(e)
		}
	}
	enc[len(enc)-1] ^= 1
	if _, e := protect(enc, false); e == nil {
		t.Fatal("accepted corrupt data")
	}
}
