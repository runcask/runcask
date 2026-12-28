package build

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed report.html
var layout string

func HTML(w io.Writer, dir string) error {
	return HTMLContext(context.Background(), w, dir)
}
func HTMLContext(ctx context.Context, w io.Writer, dir string) error {
	if e := VerifyContext(ctx, dir); e != nil {
		return e
	}
	b, e := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return e
	}
	var r Report
	if e = json.Unmarshal(b, &r); e != nil {
		return e
	}
	var size, ms int64
	var web int
	for _, f := range r.Files {
		size += f.Bytes
		if strings.HasPrefix(f.Path, "web/") {
			web++
		}
	}
	for _, s := range r.Steps {
		ms += s.Milliseconds
	}
	date, e := time.Parse(time.RFC3339, r.BuiltUTC)
	if e != nil {
		return e
	}
	funcs := template.FuncMap{"mib": func() string { return fmt.Sprintf("%.2f", float64(size)/(1<<20)) }, "secs": func(v int64) string { return fmt.Sprintf("%.2f", float64(v)/1000) }}
	t, e := template.New("report").Funcs(funcs).Parse(layout)
	if e != nil {
		return e
	}
	return t.Execute(w, struct {
		Report
		Time  string
		Total int64
		Web   int
	}{r, date.Local().Format("2006-01-02 15:04:05 -0700"), ms, web})
}
