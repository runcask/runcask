package detect

import (
	"encoding/xml"
	"os"
	"regexp"
	"slices"
	"strings"
)

type pom struct {
	ID      string   `xml:"artifactId"`
	Java    string   `xml:"properties>java.version"`
	Spring  string   `xml:"properties>spring-boot.version"`
	RuoYi   string   `xml:"properties>ruoyi.version"`
	Modules []string `xml:"modules>module"`
	Plugins []struct {
		ID    string   `xml:"artifactId"`
		Goals []string `xml:"executions>execution>goals>goal"`
	} `xml:"build>plugins>plugin"`
}

var safeID = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$")

func (p *Project) backend(r *os.Root) {
	const file = "backend/pom.xml"
	var parent pom
	if xml.Unmarshal(p.read(r, file), &parent) != nil {
		p.fail("POM", file, "无法读取 Maven 聚合工程")
		return
	}
	p.Java, p.SpringBoot, p.RuoYi, p.Modules = parent.Java, parent.Spring, parent.RuoYi, parent.Modules
	p.Evidence["versions"] = file
	if p.Java != "17" || !strings.HasPrefix(p.SpringBoot, "3.") {
		p.fail("STACK", file, "当前适配器要求 Java 17 和 Spring Boot 3")
	}
	for _, m := range parent.Modules {
		if !safeID.MatchString(m) {
			p.fail("MODULE_PATH", file, "仅支持一级 Maven 子模块")
			continue
		}
		f := "backend/" + m + "/pom.xml"
		var child pom
		if xml.Unmarshal(p.read(r, f), &child) != nil || !safeID.MatchString(child.ID) {
			p.fail("POM", f, "子模块 POM 无效")
			continue
		}
		for _, plugin := range child.Plugins {
			if plugin.ID != "spring-boot-maven-plugin" || !slices.Contains(plugin.Goals, "repackage") {
				continue
			}
			if p.Module != "" {
				p.fail("MULTIPLE_ENTRY", f, "有多个 Spring Boot 重打包入口，请明确唯一模块")
				return
			}
			p.Module, p.Artifact = m, child.ID
			p.Evidence["entry"] = f
		}
	}
	if p.Module == "" {
		p.fail("NO_ENTRY", file, "找不到 repackage 启动模块")
		return
	}
	res := "backend/" + p.Module + "/src/main/resources/"
	p.Evidence["redis/upload"] = res + "application.yml"
	p.Evidence["mysql"] = res + "application-druid.yml"
	cfg := p.read(r, p.Evidence["redis/upload"])
	p.Redis = regexp.MustCompile("(?m)^ +redis:[ \t]*($|#)").Match(cfg)
	p.Upload = regexp.MustCompile("(?m)^ +profile:.*upload").Match(cfg)
	if !strings.Contains(string(p.read(r, p.Evidence["mysql"])), "jdbc:mysql:") {
		p.fail("MYSQL", p.Evidence["mysql"], "未识别 MySQL 数据源")
	}
	if !p.Redis {
		p.warn("CACHE", p.Evidence["redis/upload"], "未识别缓存配置，请人工复核")
	}
}
