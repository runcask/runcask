package build

import (
	"bytes"
	"testing"
)

func TestCleanSettings(t *testing.T) {
	for i, body := range []string{"  profile: example\n  password:\n    maxRetryCount: 3\n      host: example\n      password: example\n  secret: example", "  url: example\n  username: example\n  password: example\n  url:\n  username:\n  password:\n  login-username: example\n  login-password: example"} {
		b, e := cleanConfig(settings[i], []byte(body))
		if e != nil || bytes.Contains(b, []byte("example")) {
			t.Fatal(i, e)
		}
		c, e := cleanConfig(settings[i], b)
		if e != nil || !bytes.Equal(b, c) {
			t.Fatal(i, e)
		}
		if _, e = cleanConfig(settings[i], []byte(body+"\n  password: extra")); e == nil {
			t.Fatal("unexpected key")
		}
	}
}
