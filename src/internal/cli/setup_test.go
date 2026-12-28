package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestSetupMakesAProjectReadyAndIsSafeToRepeat(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"go.mod": "module x\n\ngo 1.27\n", "x.go": "package x\n"})
	out, _ := pbc(t, dir, "setup", "--json")
	first := oneJSON(t, out)
	if first["new_config"] != true || first["hooks"] != "git" || first["jobs"].(float64) < 2 {
		t.Fatalf("%s", out)
	}
	config := filepath.Join(dir, ".probaci.yml")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git/hooks/pre-push")); err != nil {
		t.Error(err)
	}
	out, _ = pbc(t, dir, "setup", "--json")
	after, _ := os.ReadFile(config)
	if oneJSON(t, out)["new_config"] != false || string(after) != string(before) {
		t.Errorf("the second time: %s", out)
	}
	testutil.Write(t, dir, map[string]string{".probaci.yml": "version: 1\nnope: 1\n"})
	if out, code := pbc(t, dir, "setup", "--json"); code != 3 {
		t.Errorf("a faulty configuration: exit %d %s", code, out)
	}
}

func TestSetupLeavesOutWhatIsNotWanted(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"go.mod": "module x\n\ngo 1.27\n", "x.go": "package x\n"})
	pbc(t, dir, "setup", "--no-hooks", "--no-agent-docs", "--json")
	for _, f := range []string{".git/hooks/pre-push", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s was written", f)
		}
	}
	if _, code := pbc(t, dir, "setup", filepath.Join(dir, "none")); code != 2 {
		t.Errorf("a folder that is not there: exit %d", code)
	}
}

func TestNotifyShowsTheMessageAndNotTheAddress(t *testing.T) {
	testutil.Isolate(t)
	address := "https://chat.example.com/" + testutil.Hex(t, 8)
	t.Setenv("CHAT", address)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": "version: 1\nproject: shop\nsecrets: {CHAT: {from: env}}\njobs: [{name: a, kind: test, tiers: [full], run: 'true'}]\nhooks: [{name: chat, at: after, webhook: 'secret:CHAT', format: slack}]\n"})
	if out, code := pbc(t, dir, "notify", "chat"); code != 0 || !strings.Contains(out, "a test of a hook of shop") || strings.Contains(out, address) {
		t.Errorf("exit %d %s", code, out)
	}
	if out, code := pbc(t, dir, "notify", "nope", "--json"); code != 2 || !strings.Contains(out, "chat") {
		t.Errorf("exit %d %s", code, out)
	}
}
