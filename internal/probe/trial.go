package probe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"project2app/internal/detect"
	"strings"
)

func TrialSQL(ctx context.Context, c Config, dbName string, files []detect.SQLFile) (tables []string, err error) {
	if !detect.ValidDatabase(dbName) || c.MySQLHome == "" {
		return nil, fmt.Errorf("请检查 MySQL 路径和库名")
	}
	dir, e := os.MkdirTemp("", "project2app-sql-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	ps, e := ports()
	if e != nil {
		return nil, e
	}
	i := instance{ctx: ctx, dir: dir, port: ps[0], cfg: c, master: random(), app: random(), secret: random(), project: detect.Project{Database: dbName, Adapt: &detect.Plan{}}}
	if e = i.initDB(); e != nil {
		return nil, e
	}
	db, e := i.startDB()
	if e != nil {
		return nil, e
	}
	defer func() { err = errors.Join(err, i.shutdownDB(db)) }()
	var script strings.Builder
	script.WriteString(schemaStart(dbName))
	ends := []int{}
	lines := 2
	for _, file := range files {
		script.WriteString(file.Text)
		script.WriteByte('\n')
		lines += strings.Count(file.Text, "\n") + 1
		ends = append(ends, lines)
	}
	if e = i.seed(script.String()); e != nil {
		if _, v, ok := strings.Cut(e.Error(), "at line "); ok {
			var line int
			fmt.Sscan(v, &line)
			for n, end := range ends {
				if line <= end {
					return nil, fmt.Errorf("第 %d 段 %s 导入失败，%w", n+1, files[n].Name, e)
				}
			}
		}
		return nil, e
	}
	rows, e := i.query(ctx, "p2a", i.app, "SHOW TABLES FROM `"+dbName+"`;")
	if e != nil {
		return nil, e
	}
	if rows == "" {
		return nil, nil
	}
	return strings.Split(rows, "\n"), nil
}
