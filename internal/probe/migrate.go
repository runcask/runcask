package probe

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/disk"
	"regexp"
	"strconv"
	"strings"
)

var migrationName = regexp.MustCompile(`^V([1-9][0-9]{0,8})__[^/\\]+\.sql$`)
var incompatible = errors.New("初始化脚本或数据库已改变。请保留原脚本，只在末尾追加 V2__说明.sql 等编号递增的脚本，或另建实例")

// A previous receipt is the hash of the exact bytes of the old prefix, including
// the database identity. Never infer an upgrade from names or version alone.
func increments(bundle, old string) ([]detect.SQLFile, error) {
	p, e := build.ProjectAt(bundle)
	if e != nil {
		return nil, e
	}
	if p.Adapt == nil || p.Database == "" || !detect.ValidDatabase(p.Database) {
		return nil, incompatible
	}
	h := sha256.New()
	prefix := ""
	if p.UsesManagedSQL() {
		prefix = p.DBKind + "-"
		fmt.Fprintf(h, "p2a-%s\n%s\n", p.DBKind, p.Database)
	} else {
		fmt.Fprint(h, schemaStart(p.Database))
	}
	last := 0
	var files []detect.SQLFile
	for n, name := range p.Scripts {
		pending := len(files) > 0 || prefix+fmt.Sprintf("%x", h.Sum(nil)) == old
		if m := migrationName.FindStringSubmatch(name); m != nil {
			version, _ := strconv.Atoi(m[1])
			if version <= last {
				return nil, incompatible
			}
			last = version
		} else if pending {
			return nil, incompatible
		}
		b, e := os.ReadFile(filepath.Join(bundle, "sql", fmt.Sprintf("%04d.sql", n+1)))
		if e != nil {
			return nil, e
		}
		if pending {
			files = append(files, detect.SQLFile{Name: name, Text: string(b)})
		}
		if p.UsesManagedSQL() {
			fmt.Fprintf(h, "%d:", len(b))
		}
		h.Write(b)
		h.Write([]byte{'\n'})
	}
	if len(files) == 0 {
		return nil, incompatible
	}
	return files, nil
}
func (i *instance) migrate(root string, st state, schema string) error {
	files, e := increments(i.cfg.Bundle, st.Schema)
	if e != nil {
		return e
	}
	if e = checkColdSpace(i.ctx, root, i.dir, true); e != nil {
		return e
	}
	id, e := backup(i.ctx, root)
	if e != nil {
		return e
	}
	tmp, e := os.MkdirTemp(root, ".switch-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	entries, e := os.ReadDir(i.dir)
	if e != nil {
		return e
	}
	var names []string
	for _, v := range entries {
		names = append(names, v.Name())
	}
	if e = copyItems(i.ctx, i.dir, tmp, names, false); e != nil {
		return e
	}
	before, e := fingerprintContext(i.ctx, i.dir, nil)
	if e != nil {
		return e
	}
	copied, e := fingerprintContext(i.ctx, tmp, nil)
	if e != nil || copied != before {
		return errors.New("迁移副本不完整，已保留原数据")
	}
	clone := *i
	clone.dir = tmp
	if i.project.UsesJDBC() {
		_, e = clone.initEmbedded(filepath.Join(i.cfg.Bundle, "jdbc"), files, true)
	} else if i.project.UsesManagedSQL() {
		_, e = clone.initNativeDB(files, true)
	} else {
		db, err := clone.startDB()
		if err != nil {
			return err
		}
		var sql strings.Builder
		sql.WriteString(schemaStart(i.project.Database))
		for _, f := range files {
			sql.WriteString(f.Text)
			sql.WriteByte('\n')
		}
		e = errors.Join(clone.runSeed(sql.String(), true), clone.shutdownDB(db))
	}
	if e != nil {
		return fmt.Errorf("增量迁移失败，原数据未切换，备份 %s：%w", id, e)
	}
	st.Schema = schema
	if e = saveState(tmp, st); e != nil {
		return e
	}
	if _, e = readState(tmp); e != nil {
		return e
	}
	current, e := fingerprintContext(i.ctx, i.dir, nil)
	if e != nil || current != before {
		return errors.New("迁移期间原数据发生变动，已取消切换")
	}
	if e = i.ctx.Err(); e != nil {
		return e
	}
	previous := filepath.Join(root, "previous-"+id)
	if e = disk.Rename(i.dir, previous); e != nil {
		return e
	}
	if e = disk.Rename(tmp, i.dir); e != nil {
		return errors.Join(e, disk.Rename(previous, i.dir))
	}
	return os.RemoveAll(previous)
}
