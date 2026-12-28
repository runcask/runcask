package detect

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

func JarEntry(z *zip.Reader) (string, int, error) {
	required := 0
	mf, e := z.Open("META-INF/MANIFEST.MF")
	if e != nil {
		return "", 0, e
	}
	defer mf.Close()
	raw, e := io.ReadAll(io.LimitReader(mf, 1<<20))
	if e != nil {
		return "", 0, e
	}
	body := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r", ""), "\n ", "")
	main, start := "", ""
	for _, line := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(line, "Main-Class: "); ok {
			main = strings.TrimSpace(v)
		}
		if v, ok := strings.CutPrefix(line, "Start-Class: "); ok {
			start = strings.TrimSpace(v)
		}
	}
	if main == "" {
		return "", 0, errors.New("JAR_ENTRY 缺少 Main-Class")
	}
	for _, n := range []string{main, start} {
		if n == "" {
			continue
		}
		path := strings.ReplaceAll(n, ".", "/") + ".class"
		f, e := z.Open(path)
		if e != nil {
			f, e = z.Open("BOOT-INF/classes/" + path)
			if e != nil {
				f, e = z.Open("WEB-INF/classes/" + path)
			}
		}
		if e != nil {
			return "", 0, errors.New("JAR_ENTRY 缺少启动类")
		}
		var b [8]byte
		_, e = io.ReadFull(f, b[:])
		f.Close()
		if e != nil || binary.BigEndian.Uint32(b[:]) != 0xcafebabe {
			return "", 0, errors.New("JAR_ENTRY 启动类无效")
		}
		required = max(required, int(binary.BigEndian.Uint16(b[6:]))-44)
	}
	// Launchers can be compiled with an older JDK than the application they load.
	// Optional versioned classes and module descriptors do not set the base runtime floor.
	for _, entry := range z.File {
		name := entry.Name
		if !strings.HasSuffix(name, ".class") || strings.HasPrefix(name, "META-INF/versions/") || strings.HasSuffix(name, "/module-info.class") || name == "module-info.class" {
			continue
		}
		if start != "" && !strings.HasPrefix(name, "BOOT-INF/classes/") && !strings.HasPrefix(name, "WEB-INF/classes/") {
			continue
		}
		f, e := entry.Open()
		if e != nil {
			return "", 0, e
		}
		var header [8]byte
		_, e = io.ReadFull(f, header[:])
		f.Close()
		if e != nil || binary.BigEndian.Uint32(header[:]) != 0xcafebabe {
			return "", 0, errors.New("JAR_ENTRY 存在无效的 class 文件")
		}
		if binary.BigEndian.Uint16(header[4:6]) == 65535 {
			return "", 0, errors.New("JDK 请关闭 Java 预览特性再编译")
		}
		required = max(required, int(binary.BigEndian.Uint16(header[6:]))-44)
	}
	if start != "" {
		return start, required, nil
	}
	return main, required, nil
}

func (p Project) JVM() int {
	if p.Adapt == nil || p.Adapt.Runtime == 0 {
		return 17
	}
	return p.Adapt.Runtime
}
func (p Project) Engine() string {
	if p.Adapt != nil && p.Adapt.Framework != "" {
		return p.Adapt.Framework
	}
	if p.Adapt == nil || p.SpringBoot != "" {
		return "spring"
	}
	return "http"
}
var xmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

func (p *Project) selectJava(o Choices, hints, pomHints string) {
	a := p.Adapt
	a.Framework = o.Framework
	if a.Framework == "" {
		switch {
		case strings.Contains(hints, "io.quarkus") || strings.Contains(hints, "quarkus-core"):
			a.Framework = "quarkus"
		case strings.Contains(hints, "io.micronaut") || strings.Contains(hints, "micronaut-runtime"):
			a.Framework = "micronaut"
		case p.SpringBoot != "" || a.C2C:
			a.Framework = "spring"
		default:
			a.Framework = "http"
		}
	}
	switch a.Framework {
	case "spring", "http", "quarkus", "micronaut":
	default:
		p.fail("FRAMEWORK", ".", "框架选择无效")
	}
	if a.C2C && a.Framework != "spring" {
		p.fail("FRAMEWORK", ".", "C2C 需要 Spring Boot")
	}
	if a.Tool == "maven" {
		cleanPOM := xmlComment.ReplaceAllString(pomHints, "")
		for _, key := range []string{"maven.compiler.release", "java.version", "maven.compiler.target", "maven.compiler.source", "jdk.version", "release", "target"} {
			matches := regexp.MustCompile("<"+regexp.QuoteMeta(key)+">\\s*((?:1\\.)?[0-9]+)\\s*</"+regexp.QuoteMeta(key)+">").FindAllStringSubmatch(cleanPOM, -1)
			if len(matches) > 0 {
				p.Java = matches[len(matches)-1][1]
				break
			}
		}
	}
	required, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(p.Java), "1."))
	if a.C2C || a.Framework == "spring" && (strings.HasPrefix(p.SpringBoot, "3.") || strings.HasPrefix(p.SpringBoot, "4.")) {
		required = max(required, 17)
	}
	if required > 25 {
		p.fail("JDK", ".", fmt.Sprintf("需要 Java %d，最高支持 Java 25", required))
	}
	a.Runtime = 17
	if required > 21 {
		a.Runtime = 25
	} else if required > 17 {
		a.Runtime = 21
	} else if required > 0 && required <= 8 {
		a.Runtime = 8
	}
	if o.JVM != "" {
		switch o.JVM {
		case "8", "17", "21", "25":
			a.Runtime, _ = strconv.Atoi(o.JVM)
		default:
			p.fail("JDK", ".", "请选择 Java 8、17、21 或 25")
		}
		if required > a.Runtime {
			p.fail("JDK", ".", fmt.Sprintf("项目至少需要 Java %d，所选为 Java %d", required, a.Runtime))
		}
	}
	if p.Java == "" {
		p.Java = strconv.Itoa(a.Runtime)
	}
}
