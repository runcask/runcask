package probe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type response struct {
	Code           int
	CaptchaEnabled bool
	Img, UUID      string
}

func (i *instance) get(path string) (result response, err error) {
	req, e := http.NewRequestWithContext(i.ctx, "GET", "http://"+local(i.web)+path, nil)
	if e != nil {
		return result, e
	}
	cli := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := cli.Do(req)
	if e != nil {
		return result, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 && res.StatusCode != 401 {
		return result, errors.New("HTTP")
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result)
	return
}
func (i *instance) captcha() bool {
	j, e := i.get("/captchaImage")
	if e != nil || j.Code != 200 || !j.CaptchaEnabled || len(j.UUID) != 32 {
		return false
	}
	b, e := base64.StdEncoding.DecodeString(j.Img)
	return e == nil && len(b) > 128 && b[0] == 255 && b[1] == 216 && i.expect("1", "EXISTS", "captcha_codes:"+j.UUID)
}
func (i *instance) checkAPI() error {
	keys, e := i.cache(true, "KEYS", "sys_dict:*")
	if e != nil || len(keys) == 0 {
		return errors.New("DICT 字典缓存为空")
	}
	i.pass(fmt.Sprintf("Spring 加载 %d 个字典缓存键", len(keys)))
	j, e := i.get("/getInfo")
	if e != nil || j.Code != 401 {
		return errors.New("AUTH 未登录请求未按预期被拒绝")
	}
	i.pass("未登录访问用户资料返回 401")
	return nil
}

func doneOf(c *child) <-chan struct{} {
	if c == nil {
		return nil
	}
	return c.done
}

// Optional, loopback-only manual preview; closing this process discards the demo.
func (i *instance) preview(duration time.Duration, jar, db, cache *child) error {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	addr := l.Addr().String()
	origin := "http://" + addr
	to, _ := url.Parse("http://" + local(i.web))
	proxy := httputil.NewSingleHostReverseProxy(to)
	a := i.project.Adapt
	prefix, strip := "/prod-api", true
	if a != nil {
		prefix, strip = i.project.API, a.Strip
	}
	var webRoot *os.Root
	var files http.Handler
	if a == nil || a.Frontend != "" {
		dir, e := os.OpenRoot(filepath.Join(i.cfg.Bundle, "web"))
		if e != nil {
			l.Close()
			return e
		}
		defer dir.Close()
		webRoot = dir
		files = http.FileServerFS(dir.FS())
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != addr || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "Forbidden", 403)
			return
		}
		p := r.URL.Path
		for _, route := range i.routes {
			if p == route.prefix || strings.HasPrefix(p, route.prefix+"/") {
				route.proxy.ServeHTTP(w, r)
				return
			}
		}
		if files == nil {
			proxy.ServeHTTP(w, r)
			return
		}
		if a != nil {
			for _, extra := range a.Routes {
				if p == extra || strings.HasPrefix(p, extra+"/") {
					proxy.ServeHTTP(w, r)
					return
				}
			}
		}
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			if strip {
				http.StripPrefix(prefix, proxy).ServeHTTP(w, r)
			} else {
				proxy.ServeHTTP(w, r)
			}
			return
		}
		if (a == nil || a.C2C) && strings.HasPrefix(p, "/profile/") {
			proxy.ServeHTTP(w, r)
			return
		}
		if p != "/" && (r.Method == "GET" || r.Method == "HEAD") && strings.Contains(r.Header.Get("Accept"), "text/html") && spaFallback(webRoot, p) {
			r.URL.Path = "/"
			r.URL.RawPath = ""
		}
		files.ServeHTTP(w, r)
	})
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	defer srv.Close()
	if a == nil {
		if er := gatewayCheck(origin); er != nil {
			return er
		}
		i.pass("本机入口、Vue 深链接、静态图片、404 和 /prod-api 代理")
	}
	if duration == 0 {
		return nil
	}
	if i.onReady != nil {
		i.onReady(origin)
	} else {
		fmt.Fprintf(os.Stderr, "临时 C2C 预览 %s  ·  最多 %s。退出即清空本次数据。\n", origin, duration)
	}
	if i.onReady == nil && os.Getenv("P2A_OPEN_BROWSER") != "0" {
		var browser *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			browser = exec.Command("/usr/bin/open", origin+"/login")
		case "windows":
			browser = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "rundll32.exe"), "url.dll,FileProtocolHandler", origin+"/login")
		}
		if browser != nil && browser.Start() == nil {
			go browser.Wait()
		}
	}
	var timer <-chan time.Time
	if duration > 0 {
		timer = time.After(duration)
	}
	select {
	case e := <-i.serviceExit:
		return e
	case <-jar.done:
		if i.project.IsPython() {
			return errors.New("PYTHON_EXIT")
		}
		if i.project.IsNode() {
			return errors.New("NODE_EXIT")
		}
		return errors.New("JAVA_EXIT")
	case <-doneOf(db):
		if i.project.PostgreSQL() {
			return errors.New("POSTGRES_EXIT")
		}
		return errors.New("MYSQL_EXIT")
	case <-doneOf(cache):
		return errors.New("CACHE_EXIT")
	case <-i.ctx.Done():
	case <-timer:
	case e := <-done:
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if e := srv.Shutdown(ctx); e != nil {
		srv.Close()
		return e
	}
	return nil
}

func gatewayCheck(origin string) error {
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, p := range []struct {
		path, mime string
		code       int
	}{
		{"/", "text/html", 200}, {"/login", "text/html", 200}, {"/favicon.svg", "image/svg", 200}, {"/missing-p2a.js", "", 404}, {"/prod-api/captchaImage", "application/json", 200},
	} {
		req, e := http.NewRequest("GET", origin+p.path, nil)
		if e != nil {
			return e
		}
		req.Header.Set("Accept", "text/html, */*")
		res, e := client.Do(req)
		if e != nil {
			return errors.New("WEB 请求失败")
		}
		b, e := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if e != nil || len(b) == 0 || res.StatusCode != p.code || !strings.HasPrefix(res.Header.Get("Content-Type"), p.mime) {
			return fmt.Errorf("WEB %s 资源或状态不符", p.path)
		}
		if p.mime == "application/json" {
			var j response
			if json.Unmarshal(b, &j) != nil || j.Code != 200 || !j.CaptchaEnabled || j.Img == "" {
				return errors.New("WEB_CAPTCHA 验证码代理失败")
			}
		}
	}
	return nil
}
