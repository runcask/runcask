package detect

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWebManagers(t *testing.T) {
	for _, v := range [][2]string{{"yarn.lock", "yarn"}, {"pnpm-lock.yaml", "pnpm"}, {"package-lock.json", "npm"}} {
		d := t.TempDir()
		for k, b := range map[string]string{v[0]: "", "package.json": `{"scripts":{"build":"vite build"}}`, "vite.config.ts": "export default {build:{outDir:'custom/dist'}}"} {
			if e := os.WriteFile(filepath.Join(d, k), []byte(b), 0600); e != nil {
				t.Fatal(e)
			}
		}
		r, e := os.OpenRoot(d)
		if e != nil {
			t.Fatal(e)
		}
		p := Project{Adapt: &Plan{}}
		p.findWeb(r, Choices{Frontend: "."})
		r.Close()
		if p.Adapt.Manager() != v[1] || p.Adapt.WebOutput != "custom/dist" {
			t.Fatal(p)
		}
	}
	for _, v := range []Choices{{WebDir: "../secret"}, {WebDir: "node_modules"}, {Heap: "1"}, {Routes: "/"}, {Health: "//host"}} {
		if v.ValidateOptions() == nil {
			t.Fatal(v)
		}
	}
}
