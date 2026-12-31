package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type SQLSummary struct {
	Name                    string
	Bytes, Creates, Inserts int
	Reset                   bool
}
type SQLPreview struct {
	Tool     string `json:",omitempty"`
	DBKind   string
	JVM      int
	Database string
	Inputs   []string
	Steps    []SQLSummary
	Tables   []string
	Trial    bool
}

func PreviewSQL(root string, o Choices) (SQLPreview, []SQLFile, error) {
	var result SQLPreview
	if strings.HasPrefix(root, "~/") {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, root[2:])
	}
	if !filepath.IsAbs(root) {
		return result, nil, fmt.Errorf("请先选择项目目录")
	}
	// A nonempty option also routes the legacy demo through the bounded import parser.
	if o.Prefix == "" {
		o.Prefix = "keep"
	}
	p := Inspect(root, o)
	for _, f := range p.Findings {
		if f.Level == "error" {
			return result, nil, fmt.Errorf("%s · %s", f.Code, f.Message)
		}
	}
	if p.Adapt == nil {
		return result, nil, fmt.Errorf("请选择通用导入设置后重试")
	}
	if p.Database == "" {
		return result, nil, fmt.Errorf("没有检测到数据库，请先选择数据库类型 或添加 SQL 文件")
	}
	result.Tool = p.Adapt.Tool
	result.Database = p.Database
	result.DBKind = p.DBKind
	result.JVM = p.JVM()
	r, e := os.OpenRoot(root)
	if e != nil {
		return result, nil, e
	}
	defer r.Close()
	result.Inputs = SQLInputs(r, *p.Adapt, o)
	files, e := ReadSQLKind(root, p.DBKind, result.Inputs)
	if e != nil {
		return result, nil, e
	}
	if len(files) != len(p.Scripts) {
		return result, nil, fmt.Errorf("脚本已变化，请刷新")
	}
	for n, f := range files {
		if p.Scripts[n] != f.Name {
			return result, nil, fmt.Errorf("脚本顺序变化，请刷新")
		}
		createCount, insertCount, reset := 0, 0, false
		for _, stmt := range sqlStatements(f.Text, p.DBKind) {
			if stmtCreate.MatchString(stmt) {
				createCount++
			}
			if stmtInsert.MatchString(stmt) {
				insertCount++
			}
			if isDestructiveSQL(stmt, p.DBKind) {
				reset = true
			}
		}
		result.Steps = append(result.Steps, SQLSummary{f.Name, len(f.Text), createCount, insertCount, reset})
	}
	return result, files, nil
}
