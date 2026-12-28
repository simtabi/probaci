package privacy_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/privacy"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func project(t *testing.T, conf string) (string, *config.Config) {
	testutil.Isolate(t)
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{config.FileName: "version: 1\nproject: shop\n" + conf, ".gitignore": ".probaci/runs/\n"})
	testutil.Git(t, dir, "init", "-q")
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return dir, cfg
}

func said(r *privacy.Report) string {
	var out []string
	for _, s := range r.Sent {
		out = append(out, "sent: "+s.By+" | "+s.To+" | "+s.What)
	}
	for _, f := range r.Findings {
		out = append(out, "find: "+f.Text)
	}
	return strings.Join(out, "\n")
}

func TestAProjectThatSendsNothingHasNothingToLookAt(t *testing.T) {
	dir, cfg := project(t, "jobs:\n  - {name: test, kind: test, tiers: [full], run: 'true', image: alpine}\n")
	if got := said(privacy.Look(dir, cfg, time.Now(), time.Hour)); got != "" {
		t.Errorf("%s", got)
	}
}

func TestWhatLeavesTheComputerIsNamed(t *testing.T) {
	dir, cfg := project(t, `secrets:
  CHAT: {from: env}
jobs:
  - {name: test, kind: test, tiers: [full], run: 'true', image: alpine, network: open}
  - {name: deps, kind: test, tiers: [full], run: 'true', image: alpine, network: registry}
hooks:
  - {name: chat, at: after, webhook: 'secret:CHAT', format: slack}
  - {name: board, at: after, webhook: 'https://board.example.com/in', details: true}
  - {name: pr, at: after, report: comment}
`)
	got := said(privacy.Look(dir, cfg, time.Now(), time.Hour))
	for _, want := range []string{
		"sent: job test | any address", "find: job test can send to any address",
		"sent: 1 jobs and their installs",
		"sent: hook chat | the address in the secret CHAT | names of the project",
		"sent: hook board | board.example.com | ", "and the files, tests and messages of failures",
		"find: hook board sends the messages", "find: hook board is not signed",
		"sent: hook pr | the pull request, for all who can read it",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("it does not say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "hook chat is not signed") {
		t.Error("Slack has no use for a signature")
	}
}

func TestOldAndOpenResultsAreFound(t *testing.T) {
	dir, cfg := project(t, "jobs:\n  - {name: test, kind: test, tiers: [full], run: 'true', image: alpine}\n")
	run := filepath.Join(dir, ".probaci", "runs", "20260101T000000Z-0123456789")
	if err := os.MkdirAll(run, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(run, "log.txt")
	if err := os.WriteFile(log, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(log, old, old); err != nil {
		t.Fatal(err)
	}
	r := privacy.Look(dir, cfg, now, 30*24*time.Hour)
	if len(r.Kept) != 1 || r.Kept[0].Files != 1 || r.Kept[0].Bytes != 5 {
		t.Errorf("%+v", r.Kept)
	}
	if got := said(r); !strings.Contains(got, "longer ago than the 30 days") || !strings.Contains(got, "other users of this computer can read") {
		t.Errorf("%s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := said(privacy.Look(dir, cfg, now, 50*24*time.Hour)); !strings.HasPrefix(got, "find: git does not ignore ") || strings.Contains(got, "\n") {
		t.Errorf("%s", got)
	}
}
