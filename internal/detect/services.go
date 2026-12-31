package detect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Service struct {
	Name, Dir, Route, Health string
	DependsOn                []string
	Tool                     string
	Wrapper                  bool
}
type group struct {
	Main     string
	Services []Service
}

var serviceID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func ResolveServices(input []Service, reserved ...string) ([]Service, error) {
	if len(input) > 8 {
		return nil, errors.New("一个工程最多配置 8 个辅助服务")
	}
	byName := map[string]Service{}
	dirs := map[string]bool{}
	routes := slices.Clone(reserved)
	for _, s := range input {
		if !serviceID.MatchString(s.Name) || !local(s.Dir) || s.Dir == "." || s.Name == "main" || !filepath.IsLocal(s.Name) {
			return nil, errors.New("服务名称或相对目录无效")
		}
		if _, exists := byName[s.Name]; exists {
			return nil, fmt.Errorf("服务名重复 %s", s.Name)
		}
		if s.Health == "" {
			s.Health = "/"
		}
		if !ValidRoute(s.Health) {
			return nil, fmt.Errorf("服务 %s 的健康检查路径无效", s.Name)
		}
		if s.Route != "" {
			if !ValidRoute(s.Route) || strings.HasSuffix(s.Route, "/") {
				return nil, fmt.Errorf("服务 %s 的路由无效", s.Name)
			}
			for _, r := range routes {
				if r != "" && (strings.HasPrefix(s.Route+"/", r+"/") || strings.HasPrefix(r+"/", s.Route+"/")) {
					return nil, fmt.Errorf("服务路由重叠 %s", s.Route)
				}
			}
			routes = append(routes, s.Route)
		}
		dir := strings.ToLower(s.Dir)
		if dirs[dir] {
			return nil, fmt.Errorf("多个服务使用同一目录 %s", s.Dir)
		}
		dirs[dir] = true
		seen := map[string]bool{}
		for _, dep := range s.DependsOn {
			if seen[dep] {
				return nil, fmt.Errorf("服务 %s 重复声明依赖 %s", s.Name, dep)
			}
			seen[dep] = true
		}
		byName[s.Name] = s
	}
	var ordered []Service
	state := map[string]int{}
	var visit func(string) error
	visit = func(name string) error {
		if state[name] == 1 {
			return fmt.Errorf("存在循环依赖 %s", name)
		}
		if state[name] == 2 {
			return nil
		}
		s, ok := byName[name]
		if !ok {
			return errors.New("引用了未定义的服务")
		}
		state[name] = 1
		for _, id := range s.DependsOn {
			if e := visit(id); e != nil {
				return e
			}
		}
		ordered = append(ordered, s)
		state[name] = 2
		return nil
	}
	for _, s := range input {
		if err := visit(s.Name); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}
func ServiceRoot(root, dir string) (string, error) {
	if !local(dir) || dir == "." {
		return "", errors.New("服务目录需在项目内")
	}
	base, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", e
	}
	want := filepath.Join(base, dir)
	real, e := filepath.EvalSymlinks(want)
	if e != nil || want != real {
		return "", errors.New("服务目录不存在或经过符号链接")
	}
	return real, nil
}
func ServiceOptions(java int) Choices {
	return Choices{JVM: strconv.Itoa(java), DB: "none", Frontend: "none", Entry: "/"}
}
func InspectService(root string, java int) Project {
	p := inspectSingle(root, ServiceOptions(java))
	if p.Adapt == nil || !p.IsJava() || p.Adapt.C2C || p.Database != "" || p.Redis || len(p.Services) != 0 {
		p.fail("SERVICES", ".", "辅助服务仅支持独立、无状态 Java HTTP 后端")
	}
	return p
}
func Inspect(root string, o Choices) Project {
	name := "runcask.json"
	file := filepath.Join(root, name)
	st, e := os.Lstat(file)
	if os.IsNotExist(e) {
		name = "project2app.json"
		file = filepath.Join(root, name)
		st, e = os.Lstat(file)
		if os.IsNotExist(e) {
			return inspectSingle(root, o)
		}
	}
	bad := func(msg string) Project {
		p := Project{Version: Version, Adapt: &Plan{}}
		p.fail("SERVICES", name, msg)
		return p
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return bad("服务配置无法读取或超过 64 KiB")
	}
	data, e := os.ReadFile(file)
	if e != nil {
		return bad("无法读取服务配置")
	}
	var g group
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&g) != nil || d.Decode(new(any)) != io.EOF || len(g.Services) == 0 {
		return bad("请检查 main、services 字段和 JSON 格式")
	}
	if g.Main != "" && o.Backend == "" && o.Jar == "" {
		if g.Main != "." {
			if _, err := ServiceRoot(root, g.Main); err != nil {
				return bad(err.Error())
			}
		}
		o.Backend = g.Main
	}
	p := inspectSingle(root, o)
	if !p.Ready() {
		return p
	}
	if p.Adapt == nil || p.Adapt.C2C {
		return bad("请使用独立的通用主工程")
	}
	if !p.IsJava() {
		return bad("多服务编排主工程目前仅支持 Java 项目")
	}
	order, err := ResolveServices(g.Services, append([]string{p.API}, p.Adapt.Routes...)...)
	if err != nil {
		return bad(err.Error())
	}
	if err := uniqueMain(p.Adapt, order); err != nil {
		return bad(err.Error())
	}
	for idx, s := range order {
		dir, err := ServiceRoot(root, s.Dir)
		if err != nil {
			return bad(s.Name + " · " + err.Error())
		}
		child := InspectService(dir, p.JVM())
		if !child.Ready() {
			for _, f := range child.Findings {
				if f.Level == "error" {
					return bad(s.Name + " · " + f.Message)
				}
			}
		}
		order[idx].Tool = child.Adapt.Tool
		order[idx].Wrapper = child.Adapt.Wrapper
	}
	p.Services = order
	return p
}
func uniqueMain(a *Plan, order []Service) error {
	main := filepath.Join(a.Backend, a.Module)
	if a.Jar != "" {
		main = filepath.Dir(a.Jar)
	}
	for _, s := range order {
		if strings.EqualFold(filepath.FromSlash(s.Dir), main) {
			return fmt.Errorf("主服务与 %s 使用相同目录", s.Name)
		}
	}
	return nil
}
func (p Project) CheckOrder() error {
	if len(p.Services) == 0 {
		return nil
	}
	if p.Adapt == nil {
		return errors.New("SERVICES 无效的服务清单或依赖顺序")
	}
	order, e := ResolveServices(p.Services, append([]string{p.API}, p.Adapt.Routes...)...)
	if e != nil || !slices.EqualFunc(order, p.Services, func(a, b Service) bool { return a.Name == b.Name && a.Health == b.Health }) {
		return errors.New("SERVICES 无效的服务清单或依赖顺序")
	}
	return uniqueMain(p.Adapt, order)
}
