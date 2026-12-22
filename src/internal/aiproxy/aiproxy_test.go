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

// A recording is the answer to one question. It holds no key and no run token, a
// query that changes the question changes the recording, and a failed call is not one.
func TestWhatARecordingHolds(t *testing.T) {
	testutil.RequireListen(t)
	apiKey := testutil.Hex(t, 16)
	var asked []string
	status := http.StatusOK
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		w.WriteHeader(status)
		io.WriteString(w, `{"ok":true}`)
	}))
	defer up.Close()
	old := aiproxy.Providers[0].Upstream
	aiproxy.Providers[0].Upstream = up.URL
	defer func() { aiproxy.Providers[0].Upstream = old }()
	dir, token := t.TempDir(), testutil.Hex(t, 16)
	s := start(t, aiproxy.Options{Mode: "offline", Record: true, Dir: dir, Token: token})
	call := func(query string) int {
		resp, err := http.Post(s.Env("127.0.0.1")["OPENAI_BASE_URL"]+"/chat/completions"+query, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	status = http.StatusUnauthorized
	if code := call("?alt=sse&key=" + apiKey); code != http.StatusUnauthorized || s.Stats().Recorded != 0 {
		t.Fatalf("a refused call: %d, %+v", code, s.Stats())
	}
	status = http.StatusOK
	call("?alt=sse&key=" + apiKey)
	if st := s.Stats(); st.Recorded != 1 || len(asked) != 2 || asked[1] != "alt=sse&key="+apiKey {
		t.Fatalf("the query did not go upstream as sent: %q %+v", asked, st)
	}
	call("?alt=sse") // the key is no part of the question
	if st := s.Stats(); st.Replayed != 1 || st.Recorded != 1 {
		t.Errorf("without the key: %+v", st)
	}
	call("") // another kind of answer
	if st := s.Stats(); st.Recorded != 2 {
		t.Errorf("another query replayed the first answer: %+v", st)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "openai", "*.json"))
	if len(files) != 2 {
		t.Fatalf("recordings: %q", files)
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		var c aiproxy.Cassette
		if err := json.Unmarshal(b, &c); err != nil || c.Provider != "openai" || !strings.HasPrefix(c.Path, "/v1/chat/completions") {
			t.Errorf("%v %+v", err, c)
		}
		if strings.Contains(string(b), apiKey) || strings.Contains(string(b), token) {
			t.Error("a recording holds a key or the run's token")
		}
	}
	up.Close()
	resp, err := http.Post(s.Env("127.0.0.1")["OPENAI_BASE_URL"]+"/models?key="+apiKey, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusBadGateway || strings.Contains(string(b), apiKey) {
		t.Errorf("a failed connection: %d, key shown: %v", resp.StatusCode, strings.Contains(string(b), apiKey))
	}
}

func TestPromptCacheTokensCountTowardsTheCap(t *testing.T) {
	testutil.RequireListen(t)
	answer := ""
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, answer) }))
	defer up.Close()
	old := aiproxy.Providers[0].Upstream
	aiproxy.Providers[0].Upstream = up.URL
	defer func() { aiproxy.Providers[0].Upstream = old }()
	for usage, want := range map[string]float64{
		`"input_tokens":1000000`:                                 1,
		`"input_tokens":0,"cache_creation_input_tokens":1000000`: 1.25,
		`"input_tokens":0,"cache_read_input_tokens":1000000`:     0.1,
		`"input_tokens":0,"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}`: 2,
	} {
		answer = `{"usage":{` + usage + `,"output_tokens":0}}`
		s := start(t, aiproxy.Options{Mode: "live", Dir: t.TempDir(), MaxRequests: 1, MaxUSD: 100, PriceInPerM: 1})
		post(t, s.Env("127.0.0.1"), body)
		if got := s.Stats().SpendUSD; got < want-1e-9 || got > want+1e-9 {
			t.Errorf("%s: $%v, want $%v", usage, got, want)
		}
	}
}
