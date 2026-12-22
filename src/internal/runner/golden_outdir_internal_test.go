package runner

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/report"
)

// The golden check used to resolve its outputs directory by name alone, through
// findOutDir("out"). Every job is given a jobs/<slug>/out directory whether it
// writes anything or not, so that search matched whichever one the directory
// walk reached first -- in the llm-app fixture, the empty jobs/egress/out, since
// "egress" sorts before "summarise" -- and reported a perfectly good output as
// "output not produced". Which job won that race depended on scheduling, so the
// failure appeared and disappeared between runs of the same commit.
//
// These tests run the resolution directly. They need no listener and no model
// replay server, unlike TestLLMAppRunsOfflineFromRecordings, which is the only
// other coverage of this path and skips wherever local port binding is refused.

// goldenFixture builds a run directory shaped like a real one: a work tree
// holding the goldens and the job's real output, plus one empty out directory
// per job, named so that the decoy sorts first.
func goldenFixture(t *testing.T, writeRealOutput bool) *engine {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	runDir := filepath.Join(root, "runs", "20261117T000000Z-aaaaaa")

	for _, d := range []string{
		filepath.Join(work, "goldens"),
		filepath.Join(work, "out"),
		filepath.Join(runDir, "jobs", "egress", "out"),
		filepath.Join(runDir, "jobs", "golden", "out"),
		filepath.Join(runDir, "jobs", "summarise", "out"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "goldens", "answer.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if writeRealOutput {
		if err := os.WriteFile(filepath.Join(work, "out", "answer.json"), []byte(`{"ok":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Proves the decoy is really there and really first; without this the test
	// could pass because the walk found nothing at all.
	if _, err := os.Stat(filepath.Join(runDir, "jobs", "egress", "out")); err != nil {
		t.Fatalf("decoy out directory missing, so this test proves nothing: %v", err)
	}
	e := &engine{
		golds:  &goldens{want: map[string][]byte{"answer.json": []byte(`{"ok":true}`)}},
		work:   work,
		runDir: runDir,
		cfg: &config.Config{AI: config.AI{Goldens: &config.Goldens{
			Outputs: "out",
			Expect:  "goldens",
		}}},
	}
	// What a run does after each job.
	if err := e.keepResults(work, filepath.Join(runDir, "jobs", "summarise", "out")); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestGoldenReadsTheWorkTreeOutputNotAnEmptyJobDir(t *testing.T) {
	e := goldenFixture(t, true)
	r := &report.JobResult{Name: "golden"}
	e.golden(r, &bytes.Buffer{})

	if len(r.Failures) != 0 {
		t.Fatalf("golden failed although the output was produced: %+v", r.Failures)
	}
	if len(r.Tests) != 1 || r.Tests[0].Status != "pass" {
		t.Fatalf("want one passing golden test, got %+v", r.Tests)
	}
}

func TestGoldenStillReportsAGenuinelyMissingOutput(t *testing.T) {
	// The negative control for the test above: with no output anywhere, the
	// check must still fail. Otherwise a fix that always resolved to a
	// directory holding the right name would look identical to a correct one.
	e := goldenFixture(t, false)
	r := &report.JobResult{Name: "golden"}
	e.golden(r, &bytes.Buffer{})

	if len(r.Failures) != 1 {
		t.Fatalf("want exactly one failure for a missing output, got %+v", r.Failures)
	}
	if got := r.Failures[0].Message; got != "output not produced" {
		t.Errorf("message = %q, want %q", got, "output not produced")
	}
}

func TestGoldenFindsOutputWrittenToTheJobOutputDir(t *testing.T) {
	// A job that writes to $LOCAL_CI_OUT puts its files under
	// jobs/<slug>/out, and that must still be found -- the fix narrows the
	// search to directories that hold an expected file, it does not drop it.
	e := goldenFixture(t, false)
	real := filepath.Join(e.runDir, "jobs", "summarise", "out", "answer.json")
	if err := os.WriteFile(real, []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &report.JobResult{Name: "golden"}
	e.golden(r, &bytes.Buffer{})

	if len(r.Failures) != 0 {
		t.Fatalf("golden failed although summarise wrote to its out dir: %+v", r.Failures)
	}
}

func TestFindOutDirIgnoresADirectoryWithoutTheWantedFile(t *testing.T) {
	e := goldenFixture(t, false)
	want := []string{"answer.json"}

	if got := e.findOutDir("out", want); got != "" {
		t.Errorf("findOutDir matched %q although no out directory holds answer.json", got)
	}

	real := filepath.Join(e.runDir, "jobs", "summarise", "out")
	if err := os.WriteFile(filepath.Join(real, "answer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.findOutDir("out", want); got != real {
		t.Errorf("findOutDir = %q, want %q", got, real)
	}
}

func TestDirHasAny(t *testing.T) {
	dir := t.TempDir()
	if dirHasAny(dir, []string{"a", "b"}) {
		t.Error("an empty directory holds nothing")
	}
	if err := os.WriteFile(filepath.Join(dir, "b"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !dirHasAny(dir, []string{"a", "b"}) {
		t.Error("b is present, so this must report true")
	}
	if dirHasAny(dir, nil) {
		t.Error("no names wanted means no match, not any match")
	}
	if dirHasAny(filepath.Join(dir, "nope"), []string{"b"}) {
		t.Error("a directory that does not exist holds nothing")
	}
}
