// Package detect understands a bounded RuoYi layout. Scans never execute project code.
package detect

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

// Version is the compatible bundle schema, independent of the tool release.
const Version = "0.1.0"
const ToolVersion = "2.0.0"

type Finding struct{ Level, Code, File, Message string }
type Project struct {
	Services                                  []Service `json:",omitempty"`
	DBKind                                    string    `json:",omitempty"`
	Adapt                                     *Plan     `json:",omitempty"`
	Version, Name, Vue, Vite, API, Router     string
	Java, SpringBoot, RuoYi, Module, Artifact string
	Modules                                   []string
	Database                                  string
	Redis, Upload                             bool
	Scripts, Destructive                      []string
	Evidence                                  map[string]string
	Findings                                  []Finding
}

func (p Project) IsJava() bool {
	return p.Adapt == nil || p.Adapt.Tool == "" || p.Adapt.Tool == "maven" || p.Adapt.Tool == "gradle" || p.Adapt.Tool == "jar"
}
func (p Project) IsPython() bool       { return p.Adapt != nil && p.Adapt.Tool == "python" }
func (p Project) IsNode() bool         { return p.Adapt != nil && p.Adapt.Tool == "node" }
func (p Project) Embedded() bool       { return p.DBKind == "sqlite" || p.DBKind == "h2" }
func (p Project) PostgreSQL() bool     { return p.DBKind == "postgresql" }
func (p Project) UsesManagedSQL() bool { return p.Embedded() || p.PostgreSQL() }
func (p Project) UsesJDBC() bool       { return p.IsJava() && p.UsesManagedSQL() }
func (p Project) MySQL() bool          { return !p.UsesManagedSQL() && (p.Adapt == nil || p.Database != "") }
func (p Project) Ready() bool {
	for _, f := range p.Findings {
		if f.Level == "error" {
			return false
		}
	}
	return true
}
func (p *Project) fail(c, f, s string) { p.Findings = append(p.Findings, Finding{"error", c, f, s}) }
func (p *Project) warn(c, f, s string) { p.Findings = append(p.Findings, Finding{"warning", c, f, s}) }
func (p *Project) read(r *os.Root, f string) []byte {
	st, e := r.Stat(f)
	if e == nil && st.Mode().IsRegular() && st.Size() <= 32<<20 {
		if data, err := r.ReadFile(f); err == nil {
			return data
		}
	}
	p.fail("INPUT_MISSING", f, "缺少可读文件或文件超过 32 MiB")
	return nil
}
func (p *Project) frontend(r *os.Root) {
	var pkg struct {
		Name                                   string
		Scripts, Dependencies, DevDependencies map[string]string
	}
	const file = "frontend/package.json"
	if json.Unmarshal(p.read(r, file), &pkg) != nil {
		p.fail("PACKAGE", file, "无法读取前端 package.json")
		return
	}
	p.Name, p.Vue, p.Vite = pkg.Name, pkg.Dependencies["vue"], pkg.DevDependencies["vite"]
	p.Evidence["vue/vite"] = file
	if p.Vue == "" || p.Vite == "" || pkg.Scripts["build:prod"] == "" {
		p.fail("VITE", file, "要求 Vue、Vite 和 build:prod 命令")
	}
	var lock struct{ LockfileVersion int }
	if json.Unmarshal(p.read(r, "frontend/package-lock.json"), &lock) != nil || lock.LockfileVersion < 1 {
		p.fail("LOCK", "frontend/package-lock.json", "缺少有效的 npm 锁文件")
	}
	p.read(r, "frontend/index.html")
	p.read(r, "frontend/vite.config.js")
	p.Evidence["api"] = "frontend/.env.production"
	api := regexp.MustCompile("(?m)^[ \t]*VITE_APP_BASE_API[ \t]*=[ \t]*['\"]?(/[A-Za-z0-9_/-]+)['\"]?[ \t]*\r?$").FindSubmatch(p.read(r, p.Evidence["api"]))
	if api == nil {
		p.fail("API_PREFIX", p.Evidence["api"], "无法确认生产 API 前缀")
	} else {
		p.API = string(api[1])
	}
	p.Evidence["router"] = "frontend/src/router/index.js"
	router := string(p.read(r, p.Evidence["router"]))
	if strings.Contains(router, "createWebHistory(") {
		p.Router = "history"
	} else if strings.Contains(router, "createWebHashHistory(") {
		p.Router = "hash"
	} else {
		p.warn("ROUTER", p.Evidence["router"], "请核对路由模式")
	}
	if st, e := r.Stat("frontend/dist/index.html"); e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		p.warn("STALE_DIST", "frontend/dist/index.html", "旧前端产物缺少有效入口，将从源码重新构建")
	}
}
func scanC2C(dir string) Project {
	p := Project{Version: Version, Evidence: map[string]string{}}
	r, e := os.OpenRoot(dir)
	if e != nil {
		p.fail("ROOT", ".", "无法打开项目根目录")
		return p
	}
	defer r.Close()
	p.frontend(r)
	p.backend(r)
	p.sql(r)
	return p
}
