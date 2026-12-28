package jvm

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type Driver struct{ Name, Hash string }

func Drivers(kind string) []Driver {
	switch kind {
	case "postgresql":
		return []Driver{{"postgresql-42.7.15.jar", "9776fca62dfc84f312d5c1aff9791f6f3cf56d518a8eca4a3a8dca7a95ef8881"}}
	case "h2":
		return []Driver{{"h2-2.3.232.jar", "8dae62d22db8982c3dcb3826edb9c727c5d302063a67eef7d63d82de401f07d3"}}
	case "sqlite":
		return []Driver{
			{"sqlite-jdbc-3.49.1.0.jar", "5c8609d2ca341deb8c6f71778974b5ba4995c7d32d7c7c89d9392a3e72c39291"},
			{"slf4j-api-2.0.17.jar", "7b751d952061954d5abfed7181c1f645d336091b679891591d63329c622eb832"},
		}
	}
	return nil
}
func CheckDrivers(dir, kind string) error {
	for _, d := range Drivers(kind) {
		path := filepath.Join(dir, d.Name)
		st, e := os.Lstat(path)
		if e != nil || !st.Mode().IsRegular() || st.Size() > 64<<20 {
			return fmt.Errorf("JDBC 缺少 %s，请在环境检查中配置", d.Name)
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		h := sha256.New()
		_, e = io.Copy(h, f)
		f.Close()
		if e != nil || fmt.Sprintf("%x", h.Sum(nil)) != d.Hash {
			return fmt.Errorf("SHA256 JDBC %s 摘要不一致", d.Name)
		}
	}
	return nil
}
