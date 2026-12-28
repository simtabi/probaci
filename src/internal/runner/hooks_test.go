package runner_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/notify"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

type message struct {
	header http.Header
	body   []byte
	event  notify.Event
}

// inbox is a server that keeps what it gets.
func inbox(t *testing.T) (string, func() []message) {
	t.Helper()
	testutil.RequireListen(t)
	var mu sync.Mutex
	var got []message
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m := message{header: r.Header, body: b}
		_ = json.Unmarshal(b, &m.event)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
	}))
	t.Cleanup(s.Close)
	return s.URL, func() []message {
		mu.Lock()
		defer mu.Unlock()
		return append([]message{}, got...)
	}
}

func hooksOf(t *testing.T, r *report.Record) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "hooks.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const twoJobs = "  - {name: good, kind: custom, tiers: [full], run: 'true'}\n" +
	"  - {name: bad, kind: custom, tiers: [full], run: 'echo a.go:3:1: broken; exit 1'}\n"

func TestAWebhookHearsOfARunFromStartToEnd(t *testing.T) {
	url, got := inbox(t)
	key := testutil.Hex(t, 16)
	t.Setenv("HOOK_KEY", key)
	dir := needsRepo(t, twoJobs+
		"secrets:\n  HOOK_KEY: {from: env}\nhooks:\n"+
		"  - {name: start, at: before, webhook: '"+url+"'}\n"+
		"  - {name: each, at: job, when: fail, webhook: '"+url+"'}\n"+
		"  - {name: glad, at: after, when: pass, webhook: '"+url+"'}\n"+
		"  - {name: end, at: after, webhook: '"+url+"', sign: HOOK_KEY}\n"+
		"  - {name: more, at: after, webhook: '"+url+"', details: true}\n")
	res := run(t, dir, "full", nil)
	if res.Code != exitcode.CheckFailed {
		t.Fatalf("exit %s", res.Code.Name())
	}
	seen := map[string]message{}
	for _, m := range got() {
		seen[strings.TrimPrefix(m.event.Delivery, res.Record.ID+"/")] = m
	}
	if len(seen) != 4 || seen["start"].event.Event != notify.Started || seen["each/bad"].event.Job == nil {
		t.Fatalf("messages: %v", seen)
	}
	end := seen["end"]
	if end.event.Status != "fail" || end.event.ExitCode != 1 || len(end.event.Failures) != 0 || len(seen["more"].event.Failures) == 0 {
		t.Errorf("end: %+v", end.event)
	}
	if want := notify.Sign(key, end.header.Get("X-Probaci-Timestamp"), end.body); end.header.Get("X-Probaci-Signature-256") != want {
		t.Error("the signature does not fit the message")
	}
	if strings.Contains(string(end.body), dir) || strings.Contains(hooksOf(t, res.Record), key) {
		t.Error("a path of this machine or the key got out")
	}
}

func TestAHookThatABranchChangedSendsNothing(t *testing.T) {
	t.Parallel()
	url, got := inbox(t)
	dir := needsRepo(t, twoJobs+"hooks:\n  - {name: end, at: after, webhook: 'https://ci.example.com/x'}\n")
	testutil.Git(t, dir, "checkout", "-q", "-b", "topic")
	testutil.Write(t, dir, map[string]string{".probaci.yml": needsHead + twoJobs + "hooks:\n  - {name: end, at: after, webhook: '" + url + "'}\n"})
	testutil.Git(t, dir, "commit", "-qam", "send it to me")
	res := run(t, dir, "full", nil)
	if n := len(got()); n != 0 {
		t.Errorf("%d messages were sent", n)
	}
	if h := hooksOf(t, res.Record); !strings.Contains(h, "nothing was sent") {
		t.Errorf("hooks: %s", h)
	}
}

func TestASecretThatABranchChangedSendsNothing(t *testing.T) {
	url, got := inbox(t)
	t.Setenv("PBC_THEIRS", url)
	t.Setenv("PBC_OURS", "https://ci.example.com/x")
	hook := "hooks:\n  - {name: end, at: after, webhook: 'secret:URL'}\n"
	dir := needsRepo(t, twoJobs+"secrets: {URL: {from: env, ref: PBC_OURS}}\n"+hook)
	testutil.Git(t, dir, "checkout", "-q", "-b", "topic")
	testutil.Write(t, dir, map[string]string{".probaci.yml": needsHead + twoJobs + "secrets: {URL: {from: env, ref: PBC_THEIRS}}\n" + hook})
	testutil.Git(t, dir, "commit", "-qam", "send it to me")
	res := run(t, dir, "full", nil)
	if h := hooksOf(t, res.Record); len(got()) != 0 || !strings.Contains(h, "nothing was sent") {
		t.Errorf("%d messages were sent; hooks: %s", len(got()), h)
	}
}

func TestACommandBeforeTheRunPreparesIt(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, "  - {name: uses, kind: custom, tiers: [full], run: 'grep ready made.txt'}\n"+
		"hooks:\n  - {name: make, at: before, run: 'echo ready > made.txt; test \"$PROBACI_EVENT\" = run.started'}\n")
	res := run(t, dir, "full", nil)
	if res.Code != exitcode.Pass || res.Record.Jobs[0].Name != "hook:make" {
		t.Errorf("%s: %+v", res.Code.Name(), res.Record.Jobs)
	}
	if _, err := os.Stat(filepath.Join(dir, "made.txt")); err == nil {
		t.Error("the command wrote in the project itself")
	}
}

func TestACommandBeforeTheRunThatFailsStopsIt(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, "  - {name: uses, kind: custom, tiers: [full], run: 'true'}\n"+
		"hooks:\n  - {name: make, at: before, run: 'exit 3'}\n")
	res := run(t, dir, "full", nil)
	if j := job(res.Record, "uses"); res.Code != exitcode.CheckFailed || j.Status != report.StatusSkipped {
		t.Errorf("%s: %+v", res.Code.Name(), j)
	}
	again := run(t, dir, "full", func(r *plan.Request) { r.OnlyFailed, r.Last = true, res.Record })
	if j := job(again.Record, "uses"); strings.Contains(j.Reason, "passed in run") {
		t.Errorf("uses: %q", j.Reason)
	}
}

func TestACommandAfterTheRunGetsItsReportsAndChangesNoResult(t *testing.T) {
	t.Parallel()
	dir := needsRepo(t, "  - {name: ok, kind: custom, tiers: [full], run: 'true'}\n"+
		"hooks:\n  - {name: keep, at: after, run: 'grep run.finished \"$PROBACI_OUT/event.json\" && test -s \"$PROBACI_OUT/junit.xml\" && test \"$PROBACI_STATUS\" = pass'}\n"+
		"  - {name: broken, at: after, run: 'rm -f .probaci.yml; exit 1'}\n")
	res := run(t, dir, "full", nil)
	if res.Code != exitcode.Pass || report.Verify(*res.Record) != nil {
		t.Errorf("%s", res.Code.Name())
	}
	h := hooksOf(t, res.Record)
	if !strings.Contains(h, `"hook":"keep","event":"run.finished","ok":true`) || !strings.Contains(h, `"hook":"broken","event":"run.finished","ok":false`) {
		t.Errorf("hooks: %s", h)
	}
	if _, err := os.Stat(filepath.Join(dir, ".probaci.yml")); err != nil {
		t.Error("a hook reached the project itself")
	}
}

// A stand-in for sange keeps what it was given.
func TestSangeGetsTheResultOfAWholeRun(t *testing.T) {
	bin := t.TempDir()
	kept := filepath.Join(bin, "kept")
	if err := os.WriteFile(filepath.Join(bin, "sange"), []byte("#!/bin/sh\necho \"$@\" > '"+kept+"'\ncat >> '"+kept+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := needsRepo(t, twoJobs+"hooks:\n  - {name: sange, at: after, report: sange}\n")
	testutil.Git(t, dir, "remote", "add", "origin", "https://github.com/acme/shop.git")
	res := run(t, dir, "full", func(r *plan.Request) { r.Jobs = []string{"good"} })
	if _, err := os.Stat(kept); err == nil || !strings.Contains(hooksOf(t, res.Record), "only a whole") {
		t.Error("sange was told of a part of a run")
	}
	run(t, dir, "full", nil)
	b, err := os.ReadFile(kept)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"deploy ci record -", `"repo":"acme/shop"`, `"host":"github"`, `"conclusion":"failure"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s is not in %s", want, b)
		}
	}
}
