package build

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/jvm"
	"strings"
)

type reusePlan struct{ Web, Java bool }

func (o Options) plan(ctx context.Context, r *Report) reusePlan {
	p := r.Project
	web, back, tool := "frontend/", "backend/", "mvn"
	if a := p.Adapt; a != nil {
		web, back = "ui/", "server/"
		if a.Tool == "gradle" {
			if a.Wrapper && !o.Offline {
				tool = ""
			} else {
				tool = jvm.Gradle(p.JVM())
			}
		} else if a.Tool == "jar" {
			back = "app.jar"
			tool = ""
		}
	}
	key := func(prefix string, tools ...string) string {
		h := sha256.New()
		enc := json.NewEncoder(h)
		// Only the digest is recorded. Never store local tool paths or environment values.
		enc.Encode([]any{"reuse-1", prefix, o.Choices, o.Offline, o.Official, o.Central, p.JVM(), p.Engine(), p.Module, p.Adapt})
		if prefix == back {
			if p.Adapt != nil && p.Adapt.Tool == "gradle" && p.Engine() == "http" {
				enc.Encode(sha256.Sum256(gradleInit))
			}
			home := jvm.Home(p.JVM(), "")
			if raw, err := os.ReadFile(filepath.Join(home, "release")); err == nil {
				enc.Encode(raw)
			} else if p.Adapt == nil || p.Adapt.Tool != "jar" {
				return ""
			}
		}
		for _, name := range tools {
			if name == "" {
				continue
			}
			path, e := exec.LookPath(jvm.ResolveTool(name))
			if e != nil {
				return ""
			}
			real, e := filepath.EvalSymlinks(path)
			if e != nil {
				return ""
			}
			st, e := os.Stat(real)
			if e != nil {
				return ""
			}
			enc.Encode([]any{name, real, st.Size(), st.ModTime().UnixNano()})
		}
		count := 0
		for _, v := range r.Inputs {
			if strings.HasPrefix(v.Path, prefix) {
				enc.Encode(v)
				count++
			}
		}
		if count == 0 {
			return ""
		}
		return fmt.Sprintf("%x", h.Sum(nil))
	}
	if p.Adapt == nil || p.Adapt.WebScript != "" && p.Adapt.WebScript != "static" {
		r.WebKey = key(web, "node", p.Adapt.Manager())
	} else {
		r.WebKey = key(web)
	}
	if p.IsJava() {
		r.JavaKey = key(back, tool)
	}
	if o.Previous == "" || ctx.Err() != nil {
		return reusePlan{}
	}
	if err := VerifyContext(ctx, o.Previous); err != nil {
		return reusePlan{}
	}
	data, err := os.ReadFile(filepath.Join(o.Previous, "manifest.json"))
	if err != nil {
		return reusePlan{}
	}
	var old Report
	if json.Unmarshal(data, &old) != nil {
		return reusePlan{}
	}
	if o.Expected != "" && fmt.Sprintf("%x", sha256.Sum256(data)) != o.Expected {
		return reusePlan{}
	}
	hit := reusePlan{r.WebKey != "" && r.WebKey == old.WebKey, r.JavaKey != "" && r.JavaKey == old.JavaKey}
	if hit.Web {
		r.Node, r.NPM = old.Node, old.NPM
	}
	if hit.Java {
		r.Maven = old.Maven
	}
	return hit
}
func (o Options) reuse(ctx context.Context, rep *Report, web bool, dst string) error {
	name, label, step := "app.jar", "后端 JAR", 4
	if web {
		name, label, step = "web", "前端页面", 3
	}
	o.mark(step, "增量构建 · 复用"+label)
	src := filepath.Join(o.Previous, name)
	var err error
	if web {
		err = copyTree(ctx, src, dst, false)
	} else {
		err = copyOne(ctx, src, dst)
	}
	if err != nil {
		return err
	}
	rep.Reused = append(rep.Reused, label)
	rep.Steps = append(rep.Steps, Step{Command: "已校验并复用" + label})
	return nil
}
