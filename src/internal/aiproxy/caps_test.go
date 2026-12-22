package aiproxy_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/simtabi/local-ci/src/internal/aiproxy"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// upstream answers every provider's calls with h for the length of the test.
func upstream(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	up := httptest.NewServer(h)
	old := append([]aiproxy.Provider(nil), aiproxy.Providers...)
	for i := range aiproxy.Providers {
		aiproxy.Providers[i].Upstream = up.URL
	}
	t.Cleanup(func() { up.Close(); copy(aiproxy.Providers, old) })
}

func live(t *testing.T, requests int, usd float64) *aiproxy.Server {
	return start(t, aiproxy.Options{Mode: "live", Dir: t.TempDir(), MaxRequests: requests, MaxUSD: usd, PriceInPerM: 1, PriceOutPerM: 1})
}

// Every shape a paid answer can take moves the meter: $1 per call, $2 cap.
func TestSpendCapCountsEveryResponseShape(t *testing.T) {
	testutil.RequireListen(t)
	const m = "1000000"
	for name, c := range map[string]struct{ typ, body string }{
		"openai json":      {"application/json", `{"usage":{"prompt_tokens":` + m + `}}`},
		"openai stream":    {"text/event-stream", "data: {\"choices\":[],\"usage\":null}\n\ndata: {\"usage\":{\"prompt_tokens\":" + m + "}}\n\ndata: [DONE]\n\n"},
		"responses stream": {"text/event-stream", "event: response.completed\ndata: {\"response\":{\"usage\":{\"input_tokens\":" + m + "}}}\n\n"},
		"anthropic stream": {"text/event-stream", "event: message_start\r\ndata: {\"message\":{\"usage\":{\"input_tokens\":500000,\"output_tokens\":1}}}\r\n\r\nevent: message_delta\r\ndata: {\"usage\":{\"output_tokens\":500000}}\r\n\r\n"},
		"gemini json":      {"application/json", `{"usageMetadata":{"promptTokenCount":500000,"candidatesTokenCount":400000,"thoughtsTokenCount":100000}}`},
		"gemini stream":    {"text/event-stream", "data: {\"usageMetadata\":{\"promptTokenCount\":500000,\"candidatesTokenCount\":1}}\n\ndata: {\"usageMetadata\":{\"promptTokenCount\":500000,\"candidatesTokenCount\":500000}}\n\n"},
	} {
		for _, zipped := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " gzip"}[zipped], func(t *testing.T) {
				upstream(t, func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", c.typ)
					if zipped && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
						w.Header().Set("Content-Encoding", "gzip")
						z := gzip.NewWriter(w)
						_, _ = io.WriteString(z, c.body)
						_ = z.Close()
						return
					}
					_, _ = io.WriteString(w, c.body)
				})
				s := live(t, 100, 2)
				var codes []int
				for range 4 {
					req, _ := http.NewRequest("POST", s.Env("127.0.0.1")["OPENAI_BASE_URL"]+"/chat/completions", strings.NewReader(body))
					req.Header.Set("Accept-Encoding", "gzip") // set by hand, as SDKs do
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					if resp.StatusCode == 200 && string(b) != c.body {
						t.Fatalf("the client got a changed body: %q", b)
					}
					codes = append(codes, resp.StatusCode)
				}
				st := s.Stats()
				if codes[1] != 200 || codes[2] != 429 || st.Forwarded != 2 || st.SpendUSD < 1.99 || st.SpendUSD > 2.01 {
					t.Errorf("codes %v, stats %+v", codes, st)
				}
			})
		}
	}
}

// A paid answer whose cost cannot be read must stop the spending, not count as free.
func TestUnmeteredAnswerStopsTheEval(t *testing.T) {
	testutil.RequireListen(t)
	upstream(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {\"choices\":[]}\n\ndata: [DONE]\n\n")
	})
	s := live(t, 100, 2)
	first, _ := post(t, s.Env("127.0.0.1"), body)
	second, msg := post(t, s.Env("127.0.0.1"), body)
	if first != 200 || second != 429 || !strings.Contains(msg, "usage") || s.Stats().CapHit == "" {
		t.Errorf("%d %d %q %+v", first, second, msg, s.Stats())
	}
	// Without a dollar cap there is nothing to enforce.
	s = live(t, 100, 0)
	for range 3 {
		if c, _ := post(t, s.Env("127.0.0.1"), body); c != 200 {
			t.Errorf("no dollar cap: %d", c)
		}
	}
}

func TestParallelRequestsStayWithinTheCaps(t *testing.T) {
	testutil.RequireListen(t)
	for name, c := range map[string]struct {
		requests int
		usd      float64
	}{"requests": {2, 0}, "dollars": {100, 2}} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			hits := 0
			upstream(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hits++
				mu.Unlock()
				_, _ = io.WriteString(w, `{"usage":{"prompt_tokens":1000000}}`)
			})
			s := live(t, c.requests, c.usd)
			env := s.Env("127.0.0.1")
			var wg sync.WaitGroup
			for range 20 {
				wg.Go(func() {
					resp, err := http.Post(env["OPENAI_BASE_URL"]+"/chat/completions", "application/json", strings.NewReader(body))
					if err != nil {
						t.Error(err)
						return
					}
					resp.Body.Close()
				})
			}
			wg.Wait()
			if st := s.Stats(); hits != 2 || st.Forwarded != 2 || st.Refused != 18 {
				t.Errorf("upstream saw %d calls, stats %+v", hits, st)
			}
		})
	}
}
