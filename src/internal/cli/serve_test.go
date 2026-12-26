package cli_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestServePrintsOneDocumentAndServes(t *testing.T) {
	testutil.Isolate(t)
	testutil.RequireListen(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": job("true"), "sub/a": "1"})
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
	if resp.StatusCode != 200 || !strings.Contains(string(page), "What your runners did") {
		t.Errorf("the address answered %d", resp.StatusCode)
	}
	if runtime.GOOS == "windows" {
		return // no program can send Ctrl-C to one other there
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(out)
	if err := cmd.Wait(); err != nil || len(rest) > 0 {
		t.Errorf("after Ctrl-C: %v, more output %q", err, rest)
	}
}

// serve starts "probaci serve" and returns what it prints until the address is there.
func serve(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"serve", "--no-open"}, args...)...)
	cmd.Dir = dir
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	var out strings.Builder
	for lines := bufio.NewScanner(pipe); lines.Scan(); {
		out.WriteString(lines.Text() + "\n")
		if strings.Contains(lines.Text(), "/?token=") {
			return out.String()
		}
	}
	t.Fatalf("no address: %s", out.String())
	return ""
}

func TestServeTakesAnAddressWithAPortAndSaysWhenItMoved(t *testing.T) {
	testutil.Isolate(t)
	testutil.RequireListen(t)
	dir := testutil.Repo(t, map[string]string{".probaci.yml": job("true")})
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := free.Addr().String()
	free.Close()
	if out := serve(t, dir, "--addr", at); !strings.Contains(out, "http://"+at+"/") || strings.Contains(out, "in use") {
		t.Errorf("--addr %s: %s", at, out)
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second) // if it finds a port after all, it serves
	defer stop()
	taken := exec.CommandContext(ctx, bin, "serve", "--no-open", "--addr", at)
	taken.Dir = dir
	if out, _ := taken.CombinedOutput(); taken.ProcessState.ExitCode() != 4 {
		t.Errorf("a chosen port that is taken: exit %d %s", taken.ProcessState.ExitCode(), out)
	}
	if held, err := net.Listen("tcp", "127.0.0.1:7844"); err == nil { // else something else has it already
		defer held.Close()
	}
	if out := serve(t, dir); !strings.Contains(out, "port 7844 is in use") {
		t.Errorf("a port that moved: %s", out)
	}
}

func TestServeRefusesOtherMachinesAndBadPaths(t *testing.T) {
	for _, args := range [][]string{
		{"--addr", "0.0.0.0"}, {"--addr", "::"}, {"--addr", ""}, {"--addr", "example.com"}, {"--addr", "0.0.0.0:7850"}, {"--addr", ":7850"},
		{"--addr", "127.0.0.1:70000"}, {"--addr", "127.0.0.1:http"}, {"--addr", "127.0.0.1:7850", "--port", "7851"},
		{"--port", "70000"}, {"--port", "-1"}, {"no-such-folder"},
	} {
		if out, code := pbc(t, t.TempDir(), append([]string{"serve", "--json"}, args...)...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
}

func TestTUINeedsATerminal(t *testing.T) {
	dir := testutil.Repo(t, map[string]string{".probaci.yml": job("touch ran")})
	for _, args := range [][]string{{"tui"}, {"tui", "--json"}} {
		if out, code := pbc(t, dir, args...); code != 2 {
			t.Errorf("%v: exit %d %s", args, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".probaci")); err == nil {
		t.Error("something ran")
	}
}
