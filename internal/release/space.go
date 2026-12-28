package release

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"project2app/internal/detect"
	"project2app/internal/disk"
	"project2app/internal/jvm"
	"project2app/internal/probe"
)

func FreeBytes(dir string) (int64, bool) { return disk.FreeBytes(dir) }

type Estimate struct {
	Bytes, Saved, Peak, Free int64
	Known, HasBundle         bool
	Missing                  []string
}

func (s Estimate) Check() error {
	if len(s.Missing) != 0 {
		return fmt.Errorf("RUNTIME 缺失或无法读取 %s", s.Missing[0])
	}
	if s.Known && s.Free < s.Peak {
		return fmt.Errorf("DISK 输出磁盘可用 %.1f MB，生成及试解压预计需 %.1f MB", float64(s.Free)/1e6, float64(s.Peak)/1e6)
	}
	return nil
}
func Measure(bin, deps, bundle, out string, p detect.Project, full bool) Estimate {
	var s Estimate
	s.Free, s.Known = FreeBytes(out)
	var expanded, stub int64
	files := []string{filepath.Join(bin, "setup-stub.exe"), filepath.Join(bin, "studio.exe"), jvm.Windows(deps, p.JVM())}
	for _, n := range []string{"mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip"} {
		path := filepath.Join(deps, n)
		if full || p.Adapt == nil || n == "mysql.zip" && p.MySQL() || n != "mysql.zip" && p.Redis {
			files = append(files, path)
		} else if st, e := os.Stat(path); e == nil {
			s.Saved += st.Size()
		}
	}
	if p.PostgreSQL() {
		files = append(files, pgSource())
		s.Bytes += 40 << 20 // ZIP instead of source TXZ, including headers
		expanded += 110 << 20
	}
	for _, path := range files {
		name := filepath.Base(path)
		st, e := os.Stat(path)
		if e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			s.Missing = append(s.Missing, name)
			continue
		}
		if name == "setup-stub.exe" {
			stub = st.Size()
		}
		slim := name == "mysql.zip" && !full
		if filepath.Ext(path) == ".zip" {
			n, e := probe.ExpandedBytes(path, slim)
			if e != nil {
				s.Missing = append(s.Missing, name)
				continue
			}
			expanded += n
		}
		if slim {
			s.Bytes += probe.SlimMySQLBytes
			s.Saved += st.Size() - probe.SlimMySQLBytes
		} else {
			s.Bytes += st.Size()
		}
	}
	if bundle != "" {
		var report build.Report
		raw, e := os.ReadFile(filepath.Join(bundle, "manifest.json"))
		if e == nil && json.Unmarshal(raw, &report) == nil && len(report.Files) > 0 {
			s.HasBundle = true
			s.Bytes += int64(len(raw))
			for _, f := range report.Files {
				s.Bytes += f.Bytes + int64(100+2*len(f.Path))
			}
		}
	}
	// The trial tree includes a copy of the embedded files, but not the setup stub.
	s.Peak = 2*s.Bytes - stub + expanded
	return s
}
