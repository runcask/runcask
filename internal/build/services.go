package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"project2app/internal/detect"
)

func buildServices(ctx context.Context, root, tmp string, r *Report, o Options) error {
	if len(r.Project.Services) == 0 {
		return nil
	}
	out := filepath.Join(tmp, "bundle", "services")
	if err := os.Mkdir(out, 0700); err != nil {
		return err
	}
	trust := false
	if o.Previous != "" && VerifyContext(ctx, o.Previous) == nil {
		st, e := digest(ctx, filepath.Join(o.Previous, "manifest.json"), "manifest.json")
		trust = e == nil && (o.Expected == "" || o.Expected == st.SHA256)
	}
	for _, s := range r.Project.Services {
		if e := ctx.Err(); e != nil {
			return e
		}
		o.mark(5, "构建服务 "+s.Name)
		dir, e := detect.ServiceRoot(root, s.Dir)
		if e != nil {
			return e
		}
		p := detect.InspectService(dir, r.Project.JVM())
		if !p.Ready() || p.Adapt.Tool != s.Tool || p.Adapt.Wrapper != s.Wrapper {
			return fmt.Errorf("SERVICES %s 已变化，请重新扫描", s.Name)
		}
		stage, e := os.MkdirTemp(tmp, ".service-")
		if e != nil {
			return e
		}
		sub := o
		sub.Choices = detect.ServiceOptions(r.Project.JVM())
		sub.Expected = ""
		sub.Previous = ""
		if trust {
			sub.Previous = filepath.Join(o.Previous, "services", s.Name)
		}
		sub.Progress = func(_ int, label string) { o.mark(5, s.Name+" · "+label) }
		child, e := adaptBuild(ctx, dir, stage, p, sub)
		if e != nil {
			return fmt.Errorf("SERVICES %s · %w", s.Name, e)
		}
		if _, e = finish(ctx, child, filepath.Join(stage, "bundle"), filepath.Join(out, s.Name)); e != nil {
			return e
		}
		for _, step := range child.Steps {
			step.Command = s.Name + " · " + step.Command
			r.Steps = append(r.Steps, step)
		}
		if len(child.Reused) > 0 {
			r.Reused = append(r.Reused, "服务 "+s.Name)
		}
	}
	return nil
}
func ValidateServices(ctx context.Context, dir string, p detect.Project) error {
	if e := p.CheckOrder(); e != nil {
		return e
	}
	for _, s := range p.Services {
		child := filepath.Join(dir, "services", s.Name)
		if e := VerifyContext(ctx, child); e != nil {
			return e
		}
		plan, e := ProjectAt(child)
		if e != nil {
			return e
		}
		if plan.Adapt == nil || plan.Adapt.C2C || plan.Database != "" || plan.Redis || plan.Adapt.Frontend != "" || len(plan.Services) != 0 || plan.JVM() != p.JVM() {
			return fmt.Errorf("SERVICES %s 的运行配置不兼容", s.Name)
		}
		if e = CheckSettings(child); e != nil {
			return e
		}
	}
	return nil
}
