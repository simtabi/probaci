package aiproxy_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/simtabi/local-ci/src/internal/aiproxy"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

const body = `{"model":"gpt-test","messages":[{"role":"user","content":"hi"}]}`

func post(t *testing.T, env map[string]string, b string) (int, string) {
	t.Helper()
	resp, err := http.Post(env["OPENAI_BASE_URL"]+"/chat/completions", "application/json", strings.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func start(t *testing.T, opt aiproxy.Options) *aiproxy.Server {
	s, err := aiproxy.Start("127.0.0.1:0", opt)
	if err != nil {
		t.Skipf("cannot listen locally: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOfflineReplayAndMiss(t *testing.T) {
	testutil.RequireListen(t)
	dir := t.TempDir()
	key := aiproxy.Key("openai", "POST", "/v1/chat/completions", []byte(body))
	c := aiproxy.Cassette{Status: 200, Type: "application/json", Body: `{"choices":[{"message":{"content":"recorded"}}]}`}
	b, _ := json.Marshal(c)
	_ = os.MkdirAll(filepath.Join(dir, "openai"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "openai", key+".json"), b, 0o644)
	s := start(t, aiproxy.Options{Mode: "offline", Dir: dir})
	env := s.Env("127.0.0.1")
	// Key order must not matter.
	code, out := post(t, env, `{"messages":[{"content":"hi","role":"user"}],"model":"gpt-test"}`)
	if code != 200 || !strings.Contains(out, "recorded") {
		t.Fatalf("replay: %d %s", code, out)
	}
	code, out = post(t, env, `{"model":"gpt-test","messages":[]}`)
	if code != http.StatusNotImplemented || !strings.Contains(out, "no recording") {
		t.Fatalf("miss must fail loudly: %d %s", code, out)
	}
	st := s.Stats()
	if st.Replayed != 1 || len(st.Missing) != 1 || st.Forwarded != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRecordModeSaves(t *testing.T) {
	testutil.RequireListen(t)
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	defer up.Close()
	dir := t.TempDir()
	old := aiproxy.Providers[0].Upstream
	aiproxy.Providers[0].Upstream = up.URL
	defer func() { aiproxy.Providers[0].Upstream = old }()
	s := start(t, aiproxy.Options{Mode: "offline", Record: true, Dir: dir})
	env := s.Env("127.0.0.1")
	if code, _ := post(t, env, body); code != 200 {
		t.Fatal(code)
	}
	if code, _ := post(t, env, body); code != 200 {
		t.Fatal(code)
	}
	if hits.Load() != 1 || s.Stats().Recorded != 1 || s.Stats().Replayed != 1 {
		t.Fatalf("second identical request must replay: hits=%d stats=%+v", hits.Load(), s.Stats())
	}
}

func TestLiveCaps(t *testing.T) {
	testutil.RequireListen(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"usage":{"prompt_tokens":1000000,"completion_tokens":0}}`)
	}))
	defer up.Close()
	old := aiproxy.Providers[0].Upstream
	aiproxy.Providers[0].Upstream = up.URL
	defer func() { aiproxy.Providers[0].Upstream = old }()
	s := start(t, aiproxy.Options{Mode: "live", Dir: t.TempDir(), MaxRequests: 10, MaxUSD: 2, PriceInPerM: 1})
	env := s.Env("127.0.0.1")
	codes := []int{}
	for i := 0; i < 4; i++ {
		c, _ := post(t, env, body)
		codes = append(codes, c)
	}
	st := s.Stats()
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 429 || st.Forwarded != 2 || st.SpendUSD != 2 || st.CapHit == "" {
		t.Fatalf("spend cap not enforced: codes=%v stats=%+v", codes, st)
	}
}

func TestLocalModelRewritesModel(t *testing.T) {
	testutil.RequireListen(t)
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.URL.Path + " " + string(b)
		io.WriteString(w, `{}`)
	}))
	defer up.Close()
	s := start(t, aiproxy.Options{Mode: "local", LocalURL: up.URL + "/v1", LocalModel: "llama3.2:1b"})
	if c, _ := post(t, s.Env("127.0.0.1"), body); c != 200 || !strings.Contains(got, `"model":"llama3.2:1b"`) || !strings.HasPrefix(got, "/v1/chat/completions") {
		t.Fatalf("local forward: %d %s", c, got)
	}
}
