package build

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestRuntimeLaunchDiagnostics(t *testing.T) {
	for _, tc := range []struct{ stage, output, code string }{
		{"NODE", "listen EADDRINUSE", "PORT"},
		{"PYTHON", "ImportError: DLL load failed", "NATIVE"},
		{"NODE", "Error: ERR_DLOPEN_FAILED", "NATIVE"},
		{"PYTHON", "sqlite3.OperationalError: no such table: fixture", "SCHEMA"},
		{"NODE", "SyntaxError: unexpected character", "SYNTAX"},
		{"NODE", "", "TIMEOUT"},
		{"PYTHON", "", "TIMEOUT"},
	} {
		cmd := exec.Command("unused")
		finish := WatchRuntimeStartupLog(cmd, "", tc.stage)
		_, _ = cmd.Stderr.Write([]byte("private-fixture " + tc.output))
		err := finish(errors.New(tc.stage + "_TIMEOUT"))
		var d *Diagnosis
		if !errors.As(err, &d) || d.Stage != tc.stage || d.Code != tc.code || d.Fix == "" || strings.Contains(err.Error(), "private-fixture") {
			t.Fatal(tc, err)
		}
	}
	cmd := exec.Command("unused")
	finish := WatchRuntimeStartupLog(cmd, "", "PYTHON")
	_, _ = cmd.Stderr.Write([]byte("ModuleNotFoundError"))
	if err := finish(context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRuntimeBuildDiagnostics(t *testing.T) {
	for _, tc := range []struct{ stage, output, code string }{
		{"PYTHON", "ERROR: No matching distribution found for fixture", "PYTHON_DEP"},
		{"PYTHON", "No module named pip", "PIP"},
		{"NODE", "ERR_PNPM_OUTDATED_LOCKFILE", "LOCK"},
		{"NODE", "unexpected error", "BUILD"},
		{"PYTHON", "unknown error", "BUILD"},
	} {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", `echo "$1"; exit 1`, "fixture", tc.output)
		err := runCommand(t.Context(), cmd, tc.stage)
		var d *Diagnosis
		if !errors.As(err, &d) || d.Stage != tc.stage || d.Code != tc.code || d.Fix == "" {
			t.Fatal(tc, err)
		}
	}
}
