package probe

import (
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"project2app/internal/build"
	"strings"
)

type serviceRoute struct {
	prefix string
	proxy  http.Handler
}

func (i *instance) startServices(assigned []int, progress func(string)) (func(), error) {
	var procs []*child
	var dirs []string
	stop := func() {
		for n := len(procs) - 1; n >= 0; n-- {
			procs[n].stop()
		}
		for _, dir := range dirs {
			os.RemoveAll(dir)
		}
	}
	if len(i.project.Services) == 0 {
		return stop, nil
	}
	if e := build.ValidateServices(i.ctx, i.cfg.Bundle, i.project); e != nil {
		return stop, e
	}
	i.serviceExit = make(chan error, len(i.project.Services))
	urls := map[string]string{}
	for n, s := range i.project.Services {
		if e := i.ctx.Err(); e != nil {
			return stop, e
		}
		progress("启动服务 " + s.Name + "  ·  " + s.Health)
		cfg := i.cfg
		cfg.Bundle = filepath.Join(cfg.Bundle, "services", s.Name)
		plan, e := build.ProjectAt(cfg.Bundle)
		if e != nil {
			return stop, e
		}
		dir, e := os.MkdirTemp(i.dir, ".service-"+s.Name+"-")
		if e != nil {
			return stop, e
		}
		dirs = append(dirs, dir)
		sub := instance{cfg: cfg, ctx: i.ctx, project: plan, web: assigned[n], dir: dir, report: i.report, health: s.Health, serviceExit: i.serviceExit}
		for _, dep := range s.DependsOn {
			sub.extraEnv = append(sub.extraEnv, urls[dep])
		}
		child, e := sub.startJava()
		if e != nil {
			return stop, fmt.Errorf("SERVICES %s 启动失败，%w", s.Name, e)
		}
		procs = append(procs, child)
		go func() {
			<-child.done
			i.serviceExit <- fmt.Errorf("SERVICES %s 意外退出，已停止服务组", s.Name)
		}()
		addr := "http://" + local(sub.web)
		urls[s.Name] = "P2A_" + strings.ToUpper(s.Name) + "_URL=" + addr
		i.extraEnv = append(i.extraEnv, urls[s.Name])
		if s.Route != "" {
			u, _ := url.Parse(addr)
			rp := httputil.NewSingleHostReverseProxy(u)
			i.routes = append(i.routes, serviceRoute{s.Route, http.StripPrefix(s.Route, rp)})
		}
	}
	return stop, nil
}
