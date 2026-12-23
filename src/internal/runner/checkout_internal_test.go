package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/simtabi/local-ci/src/internal/config"
)

func TestACheckoutKeepsTheTimesOfItsReports(t *testing.T) {
	e := &engine{cfg: &config.Config{}, opt: Options{Root: t.TempDir()}, oldTimes: map[string]time.Time{}}
	e.cfg.Runner.Workspace = "checkout"
	job := config.Job{Name: "a", JUnit: "*.xml"}
	kept, rewritten := filepath.Join(e.opt.Root, "kept.xml"), filepath.Join(e.opt.Root, "rewritten.xml")
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, p := range []string{kept, rewritten} {
		if err := errors.Join(os.WriteFile(p, []byte("x"), 0o600), os.Chtimes(p, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.markOldReports([]config.Job{job}); err != nil || written(kept) {
		t.Fatal("not marked", err)
	}
	if err := os.WriteFile(rewritten, []byte("y"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.restoreTimes()
	if fi, _ := os.Stat(kept); !fi.ModTime().Equal(at) {
		t.Errorf("kept.xml is from %s", fi.ModTime())
	}
	if fi, _ := os.Stat(rewritten); !fi.ModTime().After(at) {
		t.Errorf("rewritten.xml is from %s", fi.ModTime())
	}
}
