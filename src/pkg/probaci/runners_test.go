package probaci_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
	"github.com/simtabi/probaci/src/pkg/probaci"
)

func TestServeRunners(t *testing.T) {
	testutil.Isolate(t)
	if err := probaci.ServeRunners(t.Context(), probaci.RunnerOptions{}); probaci.ExitCode(err) != 2 {
		t.Errorf("without a pool: %v", err)
	}
	if runtime.GOOS == "windows" {
		return // the stand-in for vmpal is a Unix script
	}
	// Nothing listens at port 1, so no server is asked; the VM is one that is shut down.
	config := os.Getenv("PROBACI_CONFIG_DIR")
	testutil.Write(t, config, map[string]string{
		"runners.yml":     "connections:\n  - {name: widgets, platform: gitea, repo: acme/widgets, api: 'https://127.0.0.1:1/api/v1', token: 'env:PBC_TEST_TOKEN'}\npools:\n  - {name: lab, on: widgets, backend: vm, vm: lab, labels: [linux], min: 0, max: 1, cpus: 1, memory: 2g, timeout: 30m}\n",
		"images/lab.json": `{"name":"lab","vm":"ID-1","guest":"linux","processor":"arm64","parts":[{"kind":"runner","id":"gitea","version":"1"}]}`,
	})
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "vmpal"), []byte("#!/bin/sh\necho '{\"id\":\"ID-1\",\"name\":\"lab\",\"guest\":\"linux\",\"state\":\"stopped\"}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("PBC_TEST_TOKEN", testutil.Hex(t, 20))
	if pools, err := probaci.Pools(); err != nil || len(pools) != 1 || pools[0].Name != "lab" {
		t.Fatalf("%+v %v", pools, err)
	}

	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	var kinds []string
	err := probaci.ServeRunners(ctx, probaci.RunnerOptions{Pool: "lab", Wait: time.Millisecond, Events: func(e probaci.RunnerEvent) {
		if kinds = append(kinds, e.Kind); e.Kind == "problem" { // the server that is not there
			stop()
		}
	}})
	if err != nil || !slices.Contains(kinds, "up") || !slices.Contains(kinds, "problem") || kinds[len(kinds)-1] != "down" {
		t.Errorf("%v %v", kinds, err)
	}
	if err := probaci.ServeRunners(t.Context(), probaci.RunnerOptions{Pool: "never"}); probaci.ExitCode(err) != 2 {
		t.Errorf("a pool that is not there: %v", err)
	}
	// A paused pool can be served, but not once.
	file := filepath.Join(config, "runners.yml")
	setup, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Write(t, config, map[string]string{"runners.yml": strings.Replace(string(setup), "name: lab,", "name: lab, paused: true,", 1)})
	ctx, stop = context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	if err := probaci.ServeRunners(ctx, probaci.RunnerOptions{Pool: "lab", Once: true}); probaci.ExitCode(err) != 2 {
		t.Errorf("once, of a paused pool: %v", err)
	}
}
