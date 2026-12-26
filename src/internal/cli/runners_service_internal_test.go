package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/service"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// computer stands for launchd: started says whether what it starts comes up.
type computer struct {
	m       service.Manager
	loaded  bool
	started bool
	ran     []string
}

func newComputer(t *testing.T, setup string) *computer {
	t.Helper()
	testutil.Isolate(t)
	for _, name := range []string{"HTTPS_PROXY", "HTTP_PROXY"} { // this computer may have one with a password
		t.Setenv(name, "")
	}
	testutil.Write(t, os.Getenv("PROBACI_CONFIG_DIR"), map[string]string{"runners.yml": setup})
	pc := &computer{started: true}
	pc.m = service.Manager{OS: "darwin", User: "501", File: filepath.Join(t.TempDir(), "agent.plist"), Run: func(_ context.Context, _ string, args ...string) error {
		pc.ran = append(pc.ran, args[0])
		switch args[0] {
		case "bootstrap":
			if pc.loaded = true; pc.started {
				state(t, fleet.Status{PID: os.Getpid(), Service: true})
			}
		case "bootout":
			pc.loaded = false
			state(t, fleet.Status{PID: os.Getpid(), Service: true, Ended: true})
		case "print":
			if !pc.loaded {
				return errors.New("not found")
			}
		}
		return nil
	}}
	here, wait := serviceHere, serviceStart
	serviceHere, serviceStart = func() (service.Manager, error) { return pc.m, nil }, 300*time.Millisecond
	t.Cleanup(func() { serviceHere, serviceStart = here, wait })
	return pc
}

func state(t *testing.T, st fleet.Status) {
	t.Helper()
	st.Time = time.Now().UTC().Format(time.RFC3339)
	st.Started = st.Time
	dir, err := fleet.Dir()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(st)
	testutil.Write(t, dir, map[string]string{"status.json": string(raw)})
}

func command(args ...string) (string, error) {
	var out bytes.Buffer
	c := newRoot(&globals{})
	c.SetArgs(args)
	c.SetOut(&out)
	c.SetErr(&out)
	err := c.Execute()
	return out.String(), err
}

const (
	kept  = "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: gh}\n"
	inEnv = "connections:\n  - {name: widgets, platform: github, repo: acme/widgets, token: 'env:PBC_TEST_RUNNERS'}\n"
	pool  = "pools:\n  - {name: fast, on: widgets, backend: container, labels: [self-hosted, linux], min: 0, max: 1, limit: 2, cpus: 1, memory: 2g, timeout: 30m}\n"
)

func TestTheServiceIsInstalledAndRemoved(t *testing.T) {
	unused := "  - {name: other, platform: github, repo: acme/other, token: 'env:PBC_TEST_OTHER'}\n"
	pc := newComputer(t, kept+unused+pool)
	t.Setenv("GH_TOKEN", testutil.Hex(t, 20))
	if _, err := command("runners", "service", "install", "--dry-run"); err != nil || pc.m.Installed() || len(pc.ran) != 0 {
		t.Fatalf("a dry run: %v, ran %v", err, pc.ran)
	}
	if out, err := command("runners", "service", "install"); err != nil || !pc.m.Installed() || !pc.loaded {
		t.Fatalf("install: %v %s", err, out)
	}
	raw, err := os.ReadFile(pc.m.File)
	if err != nil || strings.Contains(string(raw), os.Getenv("GH_TOKEN")) || !strings.Contains(string(raw), os.Getenv("PROBACI_CONFIG_DIR")) {
		t.Errorf("the description has a token, or lacks where the settings are: %v", err)
	}
	if c, err := serviceCheck(context.Background()); err != nil || c.Status != "ok" || !strings.Contains(c.Detail, "running since") {
		t.Errorf("%+v %v", c, err)
	}
	if _, err := command("uninstall", "--dir", filepath.Dir(pc.m.Program())); filepath.Base(pc.m.Program()) == programName() && err == nil {
		t.Error("the program that the service starts was removed")
	}
	state(t, fleet.Status{Service: true, Ended: true}) // it has ended; else uninstall waits for it
	if out, err := command("runners", "service", "uninstall"); err != nil || pc.m.Installed() || pc.loaded {
		t.Errorf("uninstall: %v %s", err, out)
	}
	if _, err := command("runners", "service", "uninstall"); err != nil {
		t.Errorf("twice: %v", err)
	}
}

func TestWhatCannotBeKeptRunningIsRefused(t *testing.T) {
	for what, c := range map[string]struct {
		setup, proxy, want string
		terminal           bool
	}{
		"no pool":               {setup: kept, want: "no pool yet"},
		"a token in a variable": {setup: inEnv + pool, want: "PBC_TEST_RUNNERS"},
		"a password":            {setup: kept + pool, proxy: "http://me:" + testutil.Hex(t, 8) + "@proxy:8080", want: "HTTPS_PROXY"},
		"a password, no scheme": {setup: kept + pool, proxy: "me:" + testutil.Hex(t, 8) + "@proxy:8080", want: "HTTPS_PROXY"},
		"one in a terminal":     {setup: kept + pool, want: "running in a terminal", terminal: true},
	} {
		t.Run(what, func(t *testing.T) {
			pc := newComputer(t, c.setup)
			t.Setenv("HTTPS_PROXY", c.proxy)
			if c.terminal {
				state(t, fleet.Status{PID: os.Getpid()})
			}
			if _, err := command("runners", "service", "install"); err == nil || !strings.Contains(err.Error(), c.want) || pc.m.Installed() || len(pc.ran) != 0 {
				t.Errorf("%v, ran %v", err, pc.ran)
			}
		})
	}
}

func TestAServiceThatDoesNotComeUpSaysWhy(t *testing.T) {
	pc := newComputer(t, kept+pool)
	pc.started = false
	(&fleet.Supervisor{Now: time.Now}).Failed(errors.New("the runtime is off"))
	if _, err := command("runners", "service", "install"); err == nil || !strings.Contains(err.Error(), "the runtime is off") {
		t.Errorf("%v", err)
	}
	if c, _ := serviceCheck(context.Background()); c.Status != "fail" || !strings.Contains(c.Detail, "the runtime is off") {
		t.Errorf("%+v", c)
	}
	pc.loaded = false
	if c, _ := serviceCheck(context.Background()); c.Status != "fail" || !strings.Contains(c.Detail, "does not start it") {
		t.Errorf("%+v", c)
	}
}

func TestAFailedOneIsStartedAgainAndAnEndedOneIsNot(t *testing.T) {
	runs := 0
	if err := watch(context.Background(), time.Millisecond, func() error {
		if runs++; runs < 3 {
			return errors.New("crashed")
		}
		return nil
	}); err != nil || runs != 3 {
		t.Errorf("%d runs, %v", runs, err)
	}
	ctx, stop := context.WithCancel(context.Background())
	if err := watch(ctx, time.Hour, func() error { stop(); return errors.New("cut off") }); err != nil {
		t.Error(err)
	}
}

func TestTheServiceIsQuietWhileOneInATerminalWorks(t *testing.T) {
	newComputer(t, "connections: 3\n") // so that it fails
	t.Setenv(watched, "1")
	state(t, fleet.Status{PID: os.Getpid()})
	if _, err := command("runners", "up", "--service"); err == nil {
		t.Error("a failure is not reported to what started it")
	}
	if events, _ := fleet.Events(1); len(events) != 0 {
		t.Errorf("%+v", events)
	}
	state(t, fleet.Status{PID: os.Getpid(), Ended: true})
	_, _ = command("runners", "up", "--service")
	if events, _ := fleet.Events(1); len(events) != 1 || events[0].Kind != "problem" {
		t.Errorf("%+v", events)
	}
}

func TestHealthWithoutAskingUsesNoToken(t *testing.T) {
	newComputer(t, inEnv+pool)
	t.Setenv("PBC_TEST_RUNNERS", "") // asking would fail on this
	setup, err := fleet.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checkRunners(context.Background(), setup, false) {
		if strings.HasPrefix(c.Name, "connection") || strings.Contains(c.Detail, "PBC_TEST_RUNNERS") {
			t.Errorf("%+v", c)
		}
	}
}
