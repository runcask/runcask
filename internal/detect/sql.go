package detect

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
)

var (
	sourcePrefix = regexp.MustCompile(`(?i)^source(?:\s|$)`)
	source       = regexp.MustCompile(`(?i)^(?:source|\\\.)\s+([a-zA-Z0-9_./-]+\.sql)\s*;?\s*(?:--.*)?$`)
	useDB        = regexp.MustCompile("(?i)^use +[\x60]?([A-Za-z0-9_-]+)[\x60]? *;")
	drops        = regexp.MustCompile(`(?im)^\s*(?:drop\s+(?:(?:temporary|temp)\s+)?table|drop\s+(?:database|schema)|truncate\s+)\b`)
)

// MySQL resolves SOURCE paths relative to the client working directory.
// Analyze this restricted line-based subset only. Never run client commands.
func (p *Project) sql(r *os.Root) {
	dir, e := r.OpenRoot("backend/sql")
	if e != nil {
		p.fail("SQL_ROOT", "backend/sql", "无法读取初始化脚本目录")
		return
	}
	defer dir.Close()
	p.Evidence["sql"] = "backend/sql/init.sql"
	seen := map[string]bool{}
	var visit func(string)
	visit = func(file string) {
		if seen[file] || !fs.ValidPath(file) || len(seen) >= 256 {
			p.fail("SQL_PATH", file, "脚本路径越界、重复引用、成环或超过 256 个文件")
			return
		}
		seen[file] = true
		data := p.read(dir, file)
		if data == nil {
			return
		}
		p.Scripts = append(p.Scripts, file)
		for _, stmt := range sqlStatements(string(data), "mysql") {
			if isDestructiveSQL(stmt, "mysql") {
				p.Destructive = append(p.Destructive, file)
				break
			}
		}
		for _, l := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(strings.TrimPrefix(l, "\ufeff"))
			if m := useDB.FindStringSubmatch(line); m != nil {
				if p.Database != "" && p.Database != m[1] {
					p.fail("SQL_DB", file, "初始化脚本包含不同的数据库名")
					return
				}
				p.Database = m[1]
			}
			if m := source.FindStringSubmatch(line); m != nil {
				visit(m[1])
				continue
			}
			if sourcePrefix.MatchString(line) || strings.HasPrefix(line, "\\.") {
				p.fail("SQL_FORMAT", file, "仅支持单行相对路径 source xxx.sql")
			}
		}
	}
	visit("init.sql")
	if p.Database == "" {
		p.fail("DATABASE", "backend/sql/init.sql", "缺少 USE 数据库声明")
	}
	if len(p.Destructive) > 0 {
		p.warn("SQL_RESET", "backend/sql/init.sql", "含删除表或清空数据的语句。仅供空白实例首次初始化，构建不会执行 SQL")
	}
}
