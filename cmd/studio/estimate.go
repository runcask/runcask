package main

import (
	"path/filepath"
	"project2app/internal/detect"
	"project2app/internal/release"
)

type packEstimate = release.Estimate

func (s *studio) estimate(project detect.Project, full bool) packEstimate {
	bundle := s.cfg.Bundle
	if s.v.NeedsBuild {
		bundle = ""
	}
	return release.Measure(filepath.Join(s.base, "bin"), filepath.Join(s.base, "Windows-C2C/deps"), bundle, s.output, project, full)
}
