//go:build !windows

package probe

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const envelope = "P2A-state-1\x00"

func stateKey(create bool) ([]byte, error) {
	dir := os.Getenv("P2A_STATE_KEY_DIR")
	if dir == "" {
		base, e := os.UserConfigDir()
		if e != nil {
			return nil, e
		}
		dir = filepath.Join(base, "Runcask", "keys")
		if _, err := os.Lstat(filepath.Join(dir, "state-v1.key")); os.IsNotExist(err) {
			legacy := filepath.Join(base, "Project2App", "keys")
			if _, err := os.Lstat(filepath.Join(legacy, "state-v1.key")); err == nil {
				dir = legacy
			}
		}
	}
	if create {
		if e := os.MkdirAll(dir, 0700); e != nil {
			return nil, e
		}
	}
	if s, e := os.Lstat(dir); e != nil || !s.IsDir() || s.Mode().Perm()&0077 != 0 {
		return nil, errors.New("用户密钥目录缺失或权限不安全")
	}
	path := filepath.Join(dir, "state-v1.key")
	if _, e := os.Lstat(path); os.IsNotExist(e) && create {
		f, e := os.CreateTemp(dir, ".key-")
		if e != nil {
			return nil, e
		}
		defer os.Remove(f.Name())
		_, e = io.CopyN(f, rand.Reader, 32)
		if e == nil {
			e = f.Sync()
		}
		err := f.Close()
		if e != nil {
			return nil, e
		}
		if err != nil {
			return nil, err
		}
		if e = os.Link(f.Name(), path); e != nil && !os.IsExist(e) {
			return nil, e
		}
	}
	s, e := os.Lstat(path)
	if e != nil || !s.Mode().IsRegular() || s.Size() != 32 || s.Mode().Perm()&0077 != 0 {
		return nil, errors.New("用户密钥缺失或权限不安全")
	}
	return os.ReadFile(path)
}
func protect(b []byte, seal bool) ([]byte, error) {
	if !seal && bytes.HasPrefix(b, []byte("{")) {
		return b, nil
	} // v1.4 legacy JSON
	if !seal && !bytes.HasPrefix(b, []byte(envelope)) {
		return nil, errors.New("未知状态格式")
	}
	key, e := stateKey(seal)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	a, e := cipher.NewGCMWithRandomNonce(block)
	if e != nil {
		return nil, e
	}
	if seal {
		return a.Seal([]byte(envelope), nil, b, []byte(envelope)), nil
	}
	return a.Open(nil, nil, b[len(envelope):], []byte(envelope))
}
