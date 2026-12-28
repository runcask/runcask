package detect

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	javaComments  = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
	literalGet    = regexp.MustCompile(`@GetMapping\s*\(\s*(?:(?:value|path)\s*=\s*)?"([\w./-]+)"\s*\)\s*[^;{}]*?\(([^{};]*)\)\s*(?:throws [\w., ]+)?\s*\{`)
	classPath     = regexp.MustCompile(`@RequestMapping\s*\(\s*(?:(?:value|path)\s*=\s*)?"([\w./-]+)"\s*\)`)
	optionalParam = regexp.MustCompile(`@RequestParam\s*\([^)]*(?:defaultValue\s*=|required\s*=\s*false)[^)]*\)\s+[\w.<>]+\s+\w+`)
)

var classEndpoint = regexp.MustCompile(`@Path\s*\(\s*"([\w./-]+)"\s*\)\s*(?:public\s+)?class\s+`)
var directGet = regexp.MustCompile(`(?s)@GET\b(?:\s*@(Produces|Consumes)\s*\([^)]*\))*\s+public\s+[\w.<>]+\s+\w+\s*\(\s*\)`)

// Only offer literal, no-argument endpoints. Complex method paths still require user selection.
func quarkusEntries(r *os.Root, a *Plan) []string {
	root := path.Join(a.Backend, a.Module, "src/main")
	if has(r, path.Join(root, "resources/META-INF/resources/index.html")) {
		return nil
	}
	var choices []string
	bytes, left := int64(6<<20), 2000
	err := fs.WalkDir(r.FS(), path.Join(root, "java"), func(file string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if left--; left < 0 || len(choices) > 10 {
			return fs.SkipAll
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(file, ".java") {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		if bytes -= st.Size(); bytes < 0 {
			return fs.SkipAll
		}
		if st.Size() > 512<<10 {
			return nil
		}
		src := javaComments.ReplaceAllString(readSmall(r, file), "")
		m := classEndpoint.FindStringSubmatch(src)
		if len(m) != 2 || !directGet.MatchString(src) {
			return nil
		}
		route := "/" + strings.TrimPrefix(m[1], "/")
		if ValidRoute(route) && !slices.Contains(choices, route) {
			choices = append(choices, route)
		}
		return nil
	})
	if err != nil || bytes < 0 || left < 0 || len(choices) > 10 || slices.Contains(choices, "/") {
		return nil
	}
	slices.Sort(choices)
	return choices
}

// Stay conservative: no calls during scan, no guessing across controllers or path variables.
func springLanding(r *os.Root, a *Plan) string {
	root := path.Join(a.Backend, a.Module, "src/main")
	for _, dir := range []string{"static", "public", "resources", "META-INF/resources", "templates"} {
		if has(r, path.Join(root, "resources", dir, "index.html")) {
			return ""
		}
	}
	var file string
	budget := int64(6 << 20)
	n := 0
	stop := false
	err := fs.WalkDir(r.FS(), path.Join(root, "java"), func(f string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		n++
		if n > 2000 {
			stop = true
			return fs.SkipAll
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(f, ".java") {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		budget -= info.Size()
		if budget < 0 || info.Size() > 512<<10 {
			stop = true
			return fs.SkipAll
		}
		src := javaComments.ReplaceAllString(readSmall(r, f), "")
		if strings.Contains(src, "@Controller") || strings.Contains(src, "@RepositoryRestResource") {
			stop = true
			return fs.SkipAll
		}
		if strings.Contains(src, "@RestController") && !strings.Contains(src, "@RestControllerAdvice") {
			if file != "" {
				stop = true
				return fs.SkipAll
			}
			file = src
		}
		return nil
	})
	if err != nil || stop || file == "" || strings.Count(file, "@GetMapping") != 1 {
		return ""
	}
	m := literalGet.FindStringSubmatch(file)
	if len(m) != 3 {
		return ""
	}
	if v := strings.TrimSpace(m[2]); v != "" && optionalParam.ReplaceAllString(v, "") != "" {
		return ""
	}
	prefix := ""
	if strings.Contains(file, "@RequestMapping") {
		before, _, ok := strings.Cut(file, "class ")
		p := classPath.FindStringSubmatch(before)
		if !ok || len(p) != 2 || strings.Count(file, "@RequestMapping") != 1 {
			return ""
		}
		prefix = p[1]
	}
	if strings.Contains(prefix+m[1], "..") || strings.Contains(prefix+m[1], "//") {
		return ""
	}
	route := path.Join("/", prefix, m[1])
	if route != "/" && ValidRoute(route) {
		return route
	}
	return ""
}
