package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPythonGoE2E(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "novocab")
	build := exec.Command("go", "build", "-o", binary, "./cmd/novocab")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Go CLI: %v\n%s", err, output)
	}

	compare := exec.Command(
		"python3",
		filepath.Join(root, "tests", "e2e_compare.py"),
		"--go-binary", binary,
		"--quiet",
	)
	compare.Dir = root
	compare.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
	output, err := compare.CombinedOutput()
	if err != nil {
		t.Fatalf("Python/Go E2E comparison: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
