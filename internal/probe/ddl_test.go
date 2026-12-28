package probe

import (
	"os"
	"path/filepath"
	"project2app/internal/detect"
	"strings"
	"testing"
)

func TestOwnedSchema(t *testing.T) {
	a := &detect.Plan{}
	i := instance{project: detect.Project{Database: "shop", Adapt: a}}
	for _, v := range []struct{ ddl, external, disabled bool }{{false, false, true}, {true, false, false}, {true, true, true}} {
		a.DDL = v.ddl
		if v.external {
			i.project.Scripts = []string{"schema.sql"}
		}
		cfg := i.javaConfig()
		for _, key := range []string{"spring.sql.init.mode", "spring.datasource.initialization-mode"} {
			if (cfg[key] == "never") != v.disabled {
				t.Fatal(v, key)
			}
		}
	}
	dir := t.TempDir()
	name := "V1__init.sql"
	if e := os.WriteFile(filepath.Join(dir, name), []byte("SELECT 1;\nSOURCE base.sql;\nSELECT 2;"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := detect.ReadSQL(dir, []string{name}); e == nil || !strings.Contains(e.Error(), "不支持 SOURCE") {
		t.Fatal(e)
	}
}
