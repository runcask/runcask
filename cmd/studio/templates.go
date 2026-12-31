package main

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"runcask/internal/detect"
	"runcask/internal/release"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type projectTemplate struct {
	Name          string
	Brand         release.Branding
	Choices       detect.Choices
	Full, Central bool
}

// Keep build history, machine paths, project identifiers, online permission and update keys out of templates.
func portableChoices(source string, o detect.Choices) (detect.Choices, error) {
	o.UILabels = "" // Approval belongs only to the current project.
	paths := []*string{&o.Backend, &o.Module, &o.Frontend, &o.Jar}
	sql := strings.Split(o.SQL, "\n")
	for j := range sql {
		paths = append(paths, &sql[j])
	}
	for _, ptr := range paths {
		v := strings.TrimSpace(*ptr)
		if v == "" {
			*ptr = ""
			continue
		}
		if filepath.IsAbs(v) && filepath.IsAbs(source) {
			rel, err := filepath.Rel(source, v)
			if err != nil || !filepath.IsLocal(rel) {
				return o, errors.New("模板只能包含项目内部的相对路径，请检查 SQL 和模块目录")
			}
			v = filepath.ToSlash(rel)
		}
		if !filepath.IsLocal(v) || strings.ContainsAny(v, "\\:\x00") || strings.HasPrefix(v, "~") {
			return o, errors.New("模板只能包含项目内部的相对路径，请检查 SQL 和模块目录")
		}
		*ptr = filepath.ToSlash(filepath.Clean(v))
	}
	o.SQL = strings.Join(sql, "\n")
	if v := strings.TrimSpace(o.WebDir); v != "" {
		if !filepath.IsLocal(v) || strings.ContainsAny(v, "\\:\x00") || strings.HasPrefix(v, "~") {
			return o, errors.New("模板的前端产物目录必须是前端目录内的相对路径")
		}
		o.WebDir = filepath.ToSlash(filepath.Clean(v))
	} else {
		o.WebDir = ""
	}
	return o, nil
}
func validateTemplateChoices(c detect.Choices) error {
	if c.ValidateOptions() != nil || !slices.Contains([]string{"", "mysql", "postgresql", "h2", "sqlite", "none"}, c.DB) ||
		!slices.Contains([]string{"", "on", "off"}, c.Cache) ||
		!slices.Contains([]string{"", "keep", "strip"}, c.Prefix) ||
		!slices.Contains([]string{"", "spring", "http", "quarkus", "micronaut", "fastapi", "flask", "django", "python", "express", "nestjs", "nextjs", "fastify", "node"}, c.Framework) ||
		!slices.Contains([]string{"", "8", "17", "21", "25"}, c.JVM) ||
		c.API != "" && !detect.ValidRoute(c.API) || c.Entry != "" && !detect.ValidRoute(c.Entry) ||
		c.Database != "" && !detect.ValidDatabase(c.Database) {
		return errors.New("模板的 Java、框架、数据库或路由配置无效")
	}
	return nil
}
func importTemplate(raw string) (request, error) {
	var v struct {
		Format   string
		Template *projectTemplate
	}
	bad := errors.New("无法导入，请粘贴完整的 Runcask 模板 JSON，不含项目或更新设置")
	if len(raw) > 32<<10 {
		return request{}, errors.New("模板超过 32 KiB")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF || (v.Format != "Runcask/template/1" && v.Format != "Project2App/template/1") || v.Template == nil {
		return request{}, bad
	}
	item := v.Template
	c := item.Choices
	if e := validateTemplateChoices(c); e != nil {
		return request{}, e
	}
	return request{Action: "addTemplate", ID: item.Name, Choices: c, Brand: item.Brand, Full: item.Full, Central: item.Central}, nil
}
func (s *studio) changeTemplate(in request) error {
	if in.Action == "importTemplate" {
		parsed, err := importTemplate(in.TemplateJSON)
		if err != nil {
			return err
		}
		in = parsed
	}
	name := strings.TrimSpace(in.ID)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errors.New("模板名需要 1 到 40 个可见字符")
	}
	c := s.v.Book.copy()
	idx := slices.IndexFunc(c.Templates, func(v projectTemplate) bool { return strings.EqualFold(v.Name, name) })
	msg := "模板已保存"
	if in.Action == "deleteTemplate" {
		if idx < 0 {
			return errors.New("模板不存在")
		}
		c.Templates = slices.Delete(c.Templates, idx, idx+1)
		msg = "模板已移除，已创建的项目不受影响"
	} else {
		o, e := portableChoices(in.Source, in.Choices)
		if e != nil {
			return e
		}
		if e = validateTemplateChoices(o); e != nil {
			return e
		}
		if e = in.Brand.Validate(); e != nil {
			return e
		}
		v := projectTemplate{name, in.Brand, o, in.Full, in.Central}
		if in.Action == "replaceTemplate" {
			if idx < 0 {
				return errors.New("模板已变化")
			}
			c.Templates[idx] = v
		} else {
			if idx >= 0 {
				return errors.New("模板名重复，请换名或选择更新已有模板")
			}
			c.Templates = append(c.Templates, v)
		}
	}
	if e := s.save(c); e != nil {
		return e
	}
	s.v.Book = c
	s.noteLocked(msg)
	return nil
}
