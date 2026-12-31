package main

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveStudioMode determines whether Studio runs as an installed app runner ("desktop")
// or as a project packaging workbench ("builder") based on its directory identity rather
// than hardcoding OS == windows.
func resolveStudioMode(exeDir string, args []string) (mode, base string) {
	forceBuilder := false
	for _, a := range args {
		if a == "--builder" || a == "-builder" {
			forceBuilder = true
			break
		}
	}
	if !forceBuilder && regular(filepath.Join(exeDir, "app", "manifest.json")) {
		return "desktop", exeDir
	}
	macResources := filepath.Join(filepath.Dir(exeDir), "Resources")
	if !forceBuilder && regular(filepath.Join(macResources, "app", "manifest.json")) {
		return "desktop", macResources
	}
	return "builder", resolveBuilderBase(exeDir)
}

func resolveBuilderBase(exeDir string) string {
	dir := filepath.Clean(exeDir)
	cur := dir
	for depth := 0; depth < 4; depth++ {
		if looksLikeBuilderRoot(cur) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	if strings.EqualFold(filepath.Base(dir), "bin") {
		return filepath.Dir(dir)
	}
	return dir
}

func looksLikeBuilderRoot(dir string) bool {
	for _, marker := range []string{
		"distribution.json",
		"go.mod",
		filepath.Join("tools", "runtimes.json"),
		filepath.Join("Windows-C2C", "deps"),
		filepath.Join("examples", "gradle-shop", "build.gradle"),
	} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}
