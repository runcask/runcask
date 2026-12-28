package detect

import (
	"encoding/xml"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

type driverHints struct {
	kinds          []string
	jpa, migration bool
}

func (d *driverHints) add(artifact string) {
	name := strings.ToLower(artifact)
	d.jpa = d.jpa || strings.Contains(name, "data-jpa") || strings.Contains(name, "hibernate-core")
	d.migration = d.migration || strings.Contains(name, "flyway") || strings.Contains(name, "liquibase")
	for _, pair := range []struct{ coord, kind string }{
		{"com.h2database:h2", "h2"}, {"org.xerial:sqlite-jdbc", "sqlite"}, {"org.postgresql:postgresql", "postgresql"}, {"io.quarkus:quarkus-jdbc-postgresql", "postgresql"}, {"mysql:mysql-connector-java", "mysql"}, {"com.mysql:mysql-connector-j", "mysql"}, {"io.quarkus:quarkus-jdbc-mysql", "mysql"},
	} {
		if name == pair.coord && !slices.Contains(d.kinds, pair.kind) {
			d.kinds = append(d.kinds, pair.kind)
		}
	}
}

var gradleDep = regexp.MustCompile(`(?m)^\s*(?:implementation|runtimeOnly|api)\s*\(?\s*["']([\w.-]+:[\w.-]+)[:'"]`)

func (d *driverHints) source(r *os.Root, a *Plan) {
	roots := []string{a.Backend}
	if a.Module != "" {
		roots = append(roots, path.Join(a.Backend, a.Module))
	}
	for _, root := range roots {
		if a.Tool == "gradle" {
			for _, m := range gradleDep.FindAllStringSubmatch(gradleText(r, root), -1) {
				d.add(m[1])
			}
		} else if a.Tool == "maven" {
			var m struct {
				Deps []struct {
					Group string `xml:"groupId"`
					ID    string `xml:"artifactId"`
					Scope string `xml:"scope"`
				} `xml:"dependencies>dependency"`
			}
			if xml.Unmarshal([]byte(readSmall(r, path.Join(root, "pom.xml"))), &m) == nil {
				for _, dep := range m.Deps {
					if slices.Contains([]string{"", "runtime", "compile"}, dep.Scope) {
						d.add(dep.Group + ":" + dep.ID)
					}
				}
			}
		}
	}
}
func (d *driverHints) library(file string) {
	if path.Dir(file) != "BOOT-INF/lib" && path.Dir(file) != "WEB-INF/lib" {
		return
	}
	name := path.Base(file)
	d.add(name)
	for prefix, coord := range map[string]string{"h2-": "com.h2database:h2", "sqlite-jdbc-": "org.xerial:sqlite-jdbc", "postgresql-": "org.postgresql:postgresql", "mysql-connector-": "com.mysql:mysql-connector-j"} {
		if strings.HasPrefix(name, prefix) {
			d.add(coord)
		}
	}
}
func (d driverHints) resolve(p *Project, o *Choices, hints string) {
	if o.DB != "" || p.Adapt.C2C || strings.Contains(strings.ToLower(hints), "jdbc:") {
		return
	}
	if len(d.kinds) > 1 {
		p.fail("DATABASE", ".", "检测到多种运行时数据库驱动，请明确选择演示数据库")
		return
	}
	if len(d.kinds) == 1 {
		o.DB = d.kinds[0]
	}
}
