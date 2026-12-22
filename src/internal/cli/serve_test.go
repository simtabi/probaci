package cli_test

import (
	"bufio"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestServePrintsOneDocumentAndServes(t *testing.T) {
	testutil.Isolate(t)
	testutil.RequireListen(t)
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("true"), "sub/a": "1"})
	cmd := exec.Command(bin, "serve", ".", "sub", "--json", "--read-only") // the same project twice
	cmd.Dir = dir
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	out := bufio.NewReader(pipe)
	first, err := out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	doc := oneJSON(t, first)
	if list, _ := doc["projects"].([]any); len(list) != 1 || doc["read_only"] != true || doc["port"].(float64) == 0 {
		t.Errorf("document %s", first)
	}
	jar, _ := cookiejar.New(nil)
	resp, err := (&http.Client{Jar: jar}).Get(doc["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(page), "Overview") {
		t.Errorf("the address answered %d", resp.StatusCode)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(out)
	if err := cmd.Wait(); err != nil || len(rest) > 0 {
		t.Errorf("after Ctrl-C: %v, more output %q", err, rest)
	}
}

func TestServeRefusesOtherMachinesAndBadPaths(t *testing.T) {
	for _, args := range [][]string{
		{"--addr", "0.0.0.0"}, {"--addr", "::"}, {"--addr", ""}, {"--addr", "example.com"}, {"--addr", "127.0.0.1:80"},
		{"--port", "70000"}, {"--port", "-1"}, {"no-such-folder"},
	} {
		if out, code := lci(t, t.TempDir(), append([]string{"serve", "--json"}, args...)...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
}

func TestTUINeedsATerminal(t *testing.T) {
	dir := testutil.Repo(t, map[string]string{".local-ci.yml": job("touch ran")})
	for _, args := range [][]string{{"tui"}, {"tui", "--json"}} {
		if out, code := lci(t, dir, args...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".local-ci")); err == nil {
		t.Error("something ran")
	}
}
