package src_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestThePythonModule(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Log("there is no python3 here, so the Python module was not tested")
		return
	}
	testutil.Isolate(t)
	bin := filepath.Join(t.TempDir(), "probaci")
	if out, err := exec.Command("go", "build", "-o", bin, "./cmd/probaci").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cmd := exec.Command(python, "-B", "-m", "unittest", "-v", "test_probaci")
	cmd.Dir = "python"
	cmd.Env = append(os.Environ(), "PROBACI_BIN="+bin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
