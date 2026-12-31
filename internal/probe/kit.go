package probe

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"debug/pe"
	"fmt"
	"os"
	"path/filepath"
	"runcask/internal/disk"
	"runcask/internal/stream"
	"strings"
)

type component struct{ name, prefix, dest, sha string }

var win64 = []component{
	{"jre.zip", "jdk-17.0.21.1+2-jre/", "java", "739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795"},
	{"mysql.zip", "mysql-8.4.10-winx64/", "mysql", "3b950db31c33fb59252568c012bd9ee5fac50811e778ca7c8f1a0dc91686cd6f"},
	{"dotnet.zip", "", "dotnet", "d1259eddbd6dcbceee3ec848373bbd22dffc49961807fea1912e2da29ce61e74"},
	{"win-x64-based-readytorun.zip", "net10.0/", "garnet", "4edb21afc42d036b2e7feca27e982377988097428e32d0cdf300c07ca822d42a"},
}

// VerifyRuntimeArchive verifies that path is a regular, readable ZIP archive
// whose SHA-256 and archive prefix match the pinned runtime manifest for name.
func VerifyRuntimeArchive(path, name string) error {
	var want component
	found := false
	for _, c := range win64 {
		if c.name == name {
			want, found = c, true
			break
		}
	}
	if !found {
		for _, v := range []int{8, 21, 25} {
			if c, ok := javaComponent(v); ok && c.name == name {
				want, found = c, true
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("未知运行库组件 %s", name)
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return fmt.Errorf("%s 不是有效的普通文件", name)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	size, err := stream.Copy(context.Background(), h, f)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != want.sha {
		return fmt.Errorf("SHA256 %s 校验不匹配（文件可能损坏或版本不符）", name)
	}
	z, err := zip.NewReader(f, size)
	if err != nil || len(z.File) == 0 {
		return fmt.Errorf("ZIP %s 无法读取或为空", name)
	}
	for _, entry := range z.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if !strings.HasPrefix(entry.Name, want.prefix) {
			return fmt.Errorf("ZIP_INVALID %s 目录前缀不符", name)
		}
		break
	}
	return nil
}

func extract(ctx context.Context, root, out string, c component) error {
	f, e := os.Open(filepath.Join(root, c.name))
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	size, e := stream.Copy(ctx, h, f)
	if e != nil {
		return e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != c.sha {
		return fmt.Errorf("SHA256 %s 文件不匹配", c.name)
	}
	z, e := zip.NewReader(f, size)
	if e != nil {
		return e
	}
	if e = disk.CheckArchive(out, "解开运行库 "+c.name, z.File, func(name string) bool { return strings.HasSuffix(name, ".pdb") || strings.HasSuffix(name, ".lib") }); e != nil {
		return e
	}
	for _, file := range z.File {
		if e := ctx.Err(); e != nil {
			return e
		}
		if file.FileInfo().IsDir() {
			continue
		}
		name, ok := strings.CutPrefix(file.Name, c.prefix)
		rel, e := filepath.Localize(name)
		if !ok || e != nil || !filepath.IsLocal(rel) || !file.Mode().IsRegular() {
			return fmt.Errorf("ZIP_INVALID %s", file.Name)
		}
		// Debug symbols and import libraries are not required by the runtime.
		if strings.HasSuffix(name, ".pdb") || strings.HasSuffix(name, ".lib") {
			continue
		}
		target := filepath.Join(out, c.dest, rel)
		if e := os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return e
		}
		reader, e := file.Open()
		if e != nil {
			return e
		}
		dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			reader.Close()
			return e
		}
		_, e = stream.Copy(ctx, dst, reader)
		reader.Close()
		ce := dst.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}

// Unpack expects an empty private destination. No downloaded code is run here.
func Unpack(root, out string, cfg *Config) error { return UnpackFor(root, out, cfg, true, true) }

const mysqlLiteSHA = "ffe7913e3094746876248a2d5e1967f25a6e36f01f58dc46a7e97550c5d847f7"

func javaComponent(version int) (component, bool) {
	switch version {
	case 8:
		return component{"jre8.zip", "zulu8.98.0.201-ca-jre8.0.514-win_x64/", "java", "680069ab8e2f2a69f505314942d4e018f5a32161b96ba0281f473248512cf32d"}, true
	case 21:
		return component{"jre21.zip", "zulu21.54.201-ca-jre21.0.13.1-win_x64/", "java", "888995f738298e22c34c3e4bf72230573360e4b63a19455ec76c0bf59235a972"}, true
	case 25:
		return component{"jre25.zip", "zulu25.38.201-ca-jre25.0.5.1-win_x64/", "java", "6c2c84c1541ea2db58bf15387454b21911505ede8d02cfcb7afba2de680ae379"}, true
	case 17:
		return win64[0], true
	default:
		return component{}, false
	}
}

func UnpackFor(root, out string, cfg *Config, db, cache bool) error {
	return UnpackJava(root, out, cfg, db, cache, 17)
}
func UnpackJava(root, out string, cfg *Config, db, cache bool, version int) error {
	return UnpackContext(context.Background(), root, out, cfg, db, cache, version)
}
func UnpackContext(ctx context.Context, root, out string, cfg *Config, db, cache bool, version int) error {
	return UnpackOptionalJavaContext(ctx, root, out, cfg, true, db, cache, version)
}
func UnpackOptionalJavaContext(ctx context.Context, root, out string, cfg *Config, needJava, db, cache bool, version int) error {
	entries, e := os.ReadDir(out)
	if e != nil || len(entries) != 0 {
		return fmt.Errorf("KIT_DEST 必须使用新的空目录")
	}
	exists := func(n string) bool { _, err := os.Stat(filepath.Join(root, n)); return err == nil }
	db = db || exists("mysql.zip") || exists("mysql-lite.zip")
	cache = cache || exists("dotnet.zip") || exists("win-x64-based-readytorun.zip")
	for _, c := range win64 {
		if c.dest == "java" {
			if !needJava {
				continue
			}
			jc, ok := javaComponent(version)
			if !ok {
				return fmt.Errorf("JDK 不支持 Java %d", version)
			}
			c = jc
		}
		if !db && c.dest == "mysql" || !cache && (c.dest == "dotnet" || c.dest == "garnet") {
			continue
		}
		if c.dest == "mysql" && exists("mysql-lite.zip") {
			if exists("mysql.zip") {
				return fmt.Errorf("ZIP_INVALID 重复的 MySQL 组件")
			}
			c.name = "mysql-lite.zip"
			c.sha = mysqlLiteSHA
		}
		if e := extract(ctx, root, out, c); e != nil {
			return e
		}
	}
	for _, file := range []string{"java/bin/java.exe", "java/bin/server/jvm.dll", "mysql/bin/mysql.exe", "mysql/bin/mysqld.exe", "garnet/GarnetServer.exe", "garnet/lua54.dll", "dotnet/dotnet.exe", "dotnet/shared/Microsoft.NETCore.App/10.0.16/coreclr.dll"} {
		if !needJava && strings.HasPrefix(file, "java/") || !db && strings.HasPrefix(file, "mysql/") || !cache && (strings.HasPrefix(file, "dotnet/") || strings.HasPrefix(file, "garnet/")) {
			continue
		}
		bin, e := pe.Open(filepath.Join(out, file))
		if e != nil {
			return fmt.Errorf("PE %s %w", file, e)
		}
		machine := bin.Machine
		bin.Close()
		if machine != pe.IMAGE_FILE_MACHINE_AMD64 {
			return fmt.Errorf("ARCH %s 非 AMD64", file)
		}
	}
	cfg.Garnet = cache
	if cache {
		cfg.Cache = filepath.Join(out, "garnet", "GarnetServer.exe")

		cfg.Dotnet = filepath.Join(out, "dotnet")
	}
	if needJava {
		cfg.JavaHome = filepath.Join(out, "java")
	}
	if db {
		cfg.MySQLHome = filepath.Join(out, "mysql")
	}
	return nil
}
