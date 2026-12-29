package plan_test

import (
	"fmt"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/plan"
	"github.com/simtabi/probaci/src/internal/report"
)

func failedRecord(job string, tests ...string) *report.Record {
	j := report.JobResult{Name: job, Status: report.StatusFail, Tests: []report.TestCase{{Name: "other", Status: "pass"}}}
	for _, t := range tests {
		j.Tests = append(j.Tests, report.TestCase{Name: t, Status: "fail"})
		j.Failures = append(j.Failures, report.Failure{Test: t})
	}
	return &report.Record{ID: "r1", Jobs: []report.JobResult{j}}
}

func again(t *testing.T, cfg *config.Config, last *report.Record) plan.Item {
	t.Helper()
	items, err := plan.Select(cfg, plan.Request{Tier: "pre-push", OnlyFailed: true, Last: last})
	if err != nil {
		t.Fatal(err)
	}
	return items[0]
}

func testJob(run string) *config.Config {
	return &config.Config{Jobs: []config.Job{{Name: "t", Kind: "test", Tiers: []string{"pre-push"}, Run: run}}}
}

func TestOnlyTheFailedTestsRunAgain(t *testing.T) {
	t.Parallel()
	const out = ` --junitxml="$PROBACI_OUT/junit.xml"`
	for _, c := range []struct {
		run, want string
		tests     []string
	}{
		{"go test -json -race ./...", `go test -run '^(TestA|TestB)$' -json -race x.io/p/a x.io/p/b`, []string{"x.io/p/a/TestA", "x.io/p/a/TestA/sub_case", "x.io/p/b/TestB"}},
		{"CGO_ENABLED=0 go test ./a ./b", `CGO_ENABLED=0 go test -run '^(TestA)$' ./a ./b`, []string{"x.io/p/a/TestA"}},
		{"uv run pytest" + out, "uv run pytest" + out + ` -k 'test_a or test_b'`, []string{"tests.test_x.TestC::test_a[1-2]", "tests.test_x.TestC::test_a[3]", "tests.test_x::test_b"}},
		{"npx --no-install vitest run --reporter=junit", `npx --no-install vitest run src/a.test.ts --reporter=junit -t 'a list.*isn'\''t empty\?'`, []string{"src/a.test.ts::a list > isn't empty?"}},
		{"npx jest --ci", `npx jest --ci -t 'sum adds 1 \+ 2'`, []string{"sum adds 1 + 2::sum adds 1 + 2"}},
		{"vendor/bin/pest", `vendor/bin/pest --filter '/(it.+adds|test.+x)/'`, []string{`Tests.Unit.ATest::it adds with (1, 2)`, `Tests.Unit.BTest::test_x with data set #0`}},
	} {
		it := again(t, testJob(c.run), failedRecord("t", c.tests...))
		if it.Job.Run != c.want || it.Whole != c.run || len(it.Only) != len(c.tests) {
			t.Errorf("%s:\n got %s\nwant %s", c.run, it.Job.Run, c.want)
		}
	}
}

func TestTheWholeJobRunsAgainWhenNamesDoNotSayEnough(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]string{
		"more than one command": "go vet ./... && go test ./...",
		"a pipe":                "go test ./... | tee log",
		"a script":              "./test.sh",
		"a choice of its own":   "go test -run TestX ./...",
		"arguments behind":      "npx jest -- x",
		"an unknown tool":       "npx mocha",
	} {
		if it := again(t, testJob(run), failedRecord("t", "x.io/p/TestA")); it.Skip || it.Job.Run != run || it.Only != nil {
			t.Errorf("%s: %+v", name, it)
		}
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf("x.io/p/Test%d", i)
	}
	built := failedRecord("t", "x.io/p/TestA")
	built.Jobs[0].Failures = append(built.Jobs[0].Failures, report.Failure{File: "a.go", Message: "undefined: x"})
	late := failedRecord("t", "x.io/p/TestA")
	late.Jobs[0].Status = report.StatusTimeout
	for name, last := range map[string]*report.Record{"too many": failedRecord("t", many...), "it did not build": built, "it ran out of time": late, "no name": failedRecord("t", "x.io/p/a\nb")} {
		if it := again(t, testJob("go test ./..."), last); it.Skip || it.Job.Run != "go test ./..." {
			t.Errorf("%s: %+v", name, it)
		}
	}
	cfg := testJob("go test ./...")
	cfg.Jobs = append(cfg.Jobs, config.Job{Name: "coverage", Kind: "coverage", Tiers: []string{"pre-push"}, Builtin: "coverage"})
	if it := again(t, cfg, failedRecord("t", "x.io/p/TestA")); it.Only != nil {
		t.Errorf("the coverage of one test is not that of all: %+v", it)
	}
}
