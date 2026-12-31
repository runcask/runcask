package build

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var settings = []string{"application.yml", "application-druid.yml"}
var invalidConfig = errors.New("CONFIG 检测到旧版配置或未识别的结构，请从 C2C 源码重新构建")

// Only the two known C2C YAML layouts are accepted. Preserve the user.password mapping.
func cleanConfig(name string, data []byte) ([]byte, error) {
	lines := strings.Split(string(data), "\n")
	counts := map[string]int{}
	expected := map[string]int{"secret": 1, "password": 1, "profile": 1, "host": 1}
	if name == settings[1] {
		expected = map[string]int{"username": 2, "password": 2, "url": 2, "login-username": 1, "login-password": 1}
	}
	for n, line := range lines {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || expected[key] == 0 {
			continue
		}
		if name == settings[0] && key == "password" && len(line)-len(strings.TrimLeft(line, " ")) == 2 && strings.TrimSpace(strings.SplitN(value, "#", 2)[0]) == "" {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(value), "|") || strings.HasPrefix(strings.TrimSpace(value), ">") {
			return nil, invalidConfig
		}
		counts[key]++
		v := "\"\""
		if key == "host" {
			v = "127.0.0.1"
		}
		if key == "profile" {
			v = "./uploads"
		}
		lines[n] = line[:strings.Index(line, ":")+1] + " " + v
	}
	for k, v := range expected {
		if counts[k] != v {
			return nil, invalidConfig
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}
func cleanResources(dir string) error {
	for _, name := range settings {
		p := filepath.Join(dir, name)
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		b, e = cleanConfig(name, b)
		if e != nil {
			return e
		}
		if e = os.WriteFile(p, b, 0600); e != nil {
			return e
		}
	}
	return nil
}
func CheckSettings(bundle string) error {
	p, err := ProjectAt(bundle)
	if err != nil {
		return err
	}
	if !p.IsJava() {
		return checkPolyglotBundle(bundle, p)
	}
	if p.Adapt != nil && !p.Adapt.C2C {
		file := filepath.Join(bundle, "app.jar")
		if _, err := entryClass(file, p.JVM()); err != nil {
			return err
		}
		return inspectJar(file)
	}
	z, e := zip.OpenReader(filepath.Join(bundle, "app.jar"))
	if e != nil {
		return e
	}
	defer z.Close()
	for _, name := range settings {
		p := "BOOT-INF/classes/" + name
		info, e := fs.Stat(&z.Reader, p)
		if e != nil || info.Size() > 1<<20 {
			return invalidConfig
		}
		data, e := fs.ReadFile(&z.Reader, p)
		if e != nil {
			return invalidConfig
		}
		clean, e := cleanConfig(name, data)
		if e != nil || !bytes.Equal(data, clean) {
			return invalidConfig
		}
	}
	return nil
}

var loginDefaults = regexp.MustCompile(`(?m)^(\s*(?:username|password)\s*:\s*)(?:"[^"\r\n]*"|'[^'\r\n]*')(\s*,)`)

func cleanLogin(front string) error {
	path := filepath.Join(front, "src/views/login.vue")
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	start := bytes.Index(b, []byte("const loginForm = ref({"))
	if start < 0 {
		return nil
	}
	end := bytes.Index(b[start:], []byte("})"))
	if end < 0 {
		return invalidConfig
	}
	cleaned := loginDefaults.ReplaceAll(b[start:start+end], []byte("${1}\"\"${2}"))
	data := bytes.Join([][]byte{b[:start], cleaned, b[start+end:]}, nil)
	return os.WriteFile(path, data, 0600)
}
