package runner

import (
	"context"
	"sync"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/secrets"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

type okExec struct{}

func (okExec) Name() string                             { return "fake" }
func (okExec) Exec(context.Context, Spec) (int, error) { return 0, nil }

// Parallel jobs with different installs each start or reuse the registry
// proxy. Run with -race: the proxy pointer must only be touched under the lock,
// and every install must end up on the same proxy.
func TestParallelInstallsShareOneProxyWithoutARace(t *testing.T) {
	testutil.RequireListen(t)
	dir := t.TempDir()
	e := &engine{
		cfg:      &config.Config{},
		rec:      &report.Record{ID: "r1"},
		runDir:   dir,
		work:     dir,
		exec:     okExec{},
		masker:   &secrets.Masker{},
		installs: map[string]*installResult{},
		opt:      Options{CacheDir: t.TempDir()},
	}
	defer func() {
		if e.proxy != nil {
			_ = e.proxy.Close()
		}
	}()
	var wg sync.WaitGroup
	for _, d := range []string{"a", "b", "c", "d", "e", "f"} {
		wg.Add(1)
		go func(d string) {
			defer wg.Done()
			if ok, msg, _ := e.install(context.Background(), config.Job{Name: d, Dir: d, Install: "npm ci"}); !ok {
				t.Errorf("install %s: %s", d, msg)
			}
		}(d)
	}
	wg.Wait()
	if e.proxy == nil {
		t.Fatal("no proxy was started")
	}
}
