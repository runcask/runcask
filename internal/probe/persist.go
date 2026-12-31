package probe

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/build"
	"runcask/internal/disk"
	"runcask/internal/jvm"
	"strings"
)

func Persistent(ctx context.Context, c Config, root string, progress, ready func(string)) error {
	return persist(ctx, c, root, progress, ready, nil)
}
func persist(ctx context.Context, c Config, root string, progress, ready func(string), test func(*instance) error) (err error) {
	p, err := build.ProjectAt(c.Bundle)
	if err != nil {
		return err
	}
	if p.IsJava() {
		c.JavaHome = jvm.Home(p.JVM(), c.JavaHome)
		if p.Adapt != nil && !jvm.Matches(c.JavaHome, p.JVM()) {
			return fmt.Errorf("JDK 请检查本机 Java %d 的 release 文件和运行库目录", p.JVM())
		}
	}
	withDB, withCache := p.MySQL(), p.Adapt == nil || p.Redis
	if err = c.resolveForAll(p.IsJava(), withDB, withCache); err != nil {
		return
	}
	unlock, err := locked(root)
	if err != nil {
		return err
	}
	defer unlock()
	progress("校验应用文件")
	if err = build.VerifyContext(ctx, c.Bundle); err != nil {
		return
	}
	sql, err := seedText(c.Bundle)
	if err != nil {
		return
	}
	schema := schemaHash(sql)
	path := filepath.Join(root, "current")
	i := instance{project: p, ctx: ctx, dir: path, cfg: c, secret: random(), report: &Result{}, onReady: ready}
	if err = p.CheckOrder(); err != nil {
		return err
	}
	ps, err := reservePorts(3 + len(p.Services))
	if err != nil {
		return
	}
	i.port, i.web, i.cachePort = ps[0], ps[1], ps[2]
	if _, e := os.Lstat(path); os.IsNotExist(e) {
		if _, blocked := Interrupted(root); blocked {
			return interruptedError
		}
		progress("首次准备独立数据目录")
		if err = ctx.Err(); err != nil {
			return err
		}
		tmp, e := os.MkdirTemp(root, ".init-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		i.dir = tmp
		i.master = random()
		i.app = random()
		if p.UsesJDBC() {
			if e = i.initBundleDB(); e != nil {
				return e
			}
		} else if p.UsesManagedSQL() {
			if e = i.initNativeBundleDB(); e != nil {
				return e
			}
		} else if withDB {
			if e = i.initDB(); e != nil {
				return e
			}
			db, e := i.startDB()
			if e != nil {
				return e
			}
			if e = i.seed(sql); e == nil {
				if p.Adapt == nil {
					_, e = i.counts()
				} else {
					_, e = i.query(ctx, "p2a", i.app, "USE `"+p.Database+"`; SELECT 1;")
				}
			}
			if e = errors.Join(e, i.shutdownDB(db)); e != nil {
				return e
			}
		} else if e = os.Mkdir(filepath.Join(tmp, "data"), 0700); e != nil {
			return e
		}
		if e = saveState(tmp, state{i.master, i.app, schema}); e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = disk.Rename(tmp, path); e != nil {
			return e
		}
		i.dir = path
	} else if e != nil {
		return e
	}
	st, e := readState(path)
	if e != nil {
		return e
	}

	i.master, i.app = st.Master, st.App
	// Do not start over a live or possibly orphaned data directory.
	if _, e = os.Lstat(filepath.Join(path, "db.pid")); !os.IsNotExist(e) {
		return errors.New("检测到未关闭的数据库标记，已阻止重复启动")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	if !sameSchema(st.Schema, schema) {
		progress("校验增量脚本，在备份副本中迁移")
		if e = i.migrate(root, st, schema); e != nil {
			return e
		}
	}
	var cache, db *child
	if withCache {
		progress("启动缓存")
		cache, e = i.startCache()
		if e != nil {
			return e
		}
		defer cache.stop()
		defer os.Remove(filepath.Join(path, "garnet.conf"))
	}
	if withDB {
		progress("启动 MySQL")
		db, e = i.startDB()
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, i.shutdownDB(db)) }()
		if p.Adapt != nil {
			if e = i.permissions(); e != nil {
				return e
			}
		}
	}
	if p.PostgreSQL() {
		progress("启动 PostgreSQL")
		db, e = i.startPG()
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, i.stopPG(db)) }()
	}
	if test != nil {
		return test(&i)
	}
	stopServices, e := i.startServices(ps[3:], progress)
	defer stopServices()
	if e != nil {
		return e
	}
	var appProc *child
	switch {
	case p.IsPython():
		progress("等待 Python 服务响应")
		if e = ctx.Err(); e != nil {
			return e
		}
		appProc, e = i.startPython()
	case p.IsNode():
		progress("等待 Node.js 服务响应")
		if e = ctx.Err(); e != nil {
			return e
		}
		appProc, e = i.startNode()
	default:
		progress("等待 Java 服务响应")
		if e = ctx.Err(); e != nil {
			return e
		}
		appProc, e = i.startJava()
	}
	if e != nil {
		return e
	}
	defer appProc.stop()
	if p.Adapt == nil {
		if e = i.checkAPI(); e != nil {
			return e
		}
	}
	return i.preview(-1, appProc, db, cache)
}
func schemaHash(sql string) string {
	prefix := ""
	for _, kind := range []string{"sqlite", "h2", "postgresql"} {
		if strings.HasPrefix(sql, "p2a-"+kind+"\n") {
			prefix = kind + "-"
		}
	}
	if sql == noDB || sql == legacyNoDBP2A || sql == legacyNoDBRC {
		prefix = "nodb-"
	}
	return prefix + fmt.Sprintf("%x", sha256.Sum256([]byte(sql)))
}
func isNoDBSchema(schema string) bool {
	switch schema {
	case schemaHash(noDB),
		schemaHash(legacyNoDBP2A),
		schemaHash(legacyNoDBRC),
		fmt.Sprintf("%x", sha256.Sum256([]byte(legacyNoDBP2A))):
		return true
	}
	return false
}
func sameSchema(a, b string) bool {
	return a == b || (isNoDBSchema(a) && isNoDBSchema(b))
}
