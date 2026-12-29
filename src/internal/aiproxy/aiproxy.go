// Package aiproxy keeps paid model calls out of normal test runs.
//
// Jobs get base-URL variables (OPENAI_BASE_URL, ANTHROPIC_BASE_URL, ...) pointing
// at this server, which every major SDK honours. What happens next depends on
// ai.mode in the protected config:
//
//	offline  serve recorded responses; an unrecorded request fails loudly
//	local    forward OpenAI-compatible requests to a local model (Ollama, llama.cpp)
//	live     forward to the real API under a hard request and dollar cap (eval job only)
//
// With ai.record: true (a human edit), unrecorded requests are forwarded once and
// saved, which is how recordings are made.
package aiproxy

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/listen"
)

// Provider maps a path prefix to an upstream and the env var SDKs read.
type Provider struct {
	Name     string
	Upstream string // https://api.openai.com
	EnvVar   string
	Suffix   string // appended to the base URL in EnvVar, e.g. /v1
}

// Providers are the SDK base-URL conventions probaci knows. An SDK that reads none
// of these still cannot reach a paid host: the egress guard blocks and records it.
var Providers = []Provider{
	{Name: "openai", Upstream: "https://api.openai.com", EnvVar: "OPENAI_BASE_URL", Suffix: "/v1"},
	{Name: "anthropic", Upstream: "https://api.anthropic.com", EnvVar: "ANTHROPIC_BASE_URL"},
	{Name: "mistral", Upstream: "https://api.mistral.ai", EnvVar: "MISTRAL_BASE_URL"},
	{Name: "groq", Upstream: "https://api.groq.com", EnvVar: "GROQ_BASE_URL"},
	{Name: "gemini", Upstream: "https://generativelanguage.googleapis.com", EnvVar: "GOOGLE_GEMINI_BASE_URL"},
}

// Options configure the server.
type Options struct {
	Mode         string // offline | local | live
	Record       bool
	Dir          string // recordings directory
	LocalURL     string // OpenAI-compatible local endpoint, e.g. http://127.0.0.1:11434/v1
	LocalModel   string
	MaxRequests  int
	MaxUSD       float64
	PriceInPerM  float64
	PriceOutPerM float64
	Client       *http.Client
	// Token, when set, is the first part of every path. In container mode the server
	// is reachable from the local network, and only jobs know it.
	Token string
}

// Stats summarises what the server did; it goes into the run record.
type Stats struct {
	Replayed  int      `json:"replayed"`
	Recorded  int      `json:"recorded"`
	Forwarded int      `json:"forwarded"`
	Missing   []string `json:"missing,omitempty"`
	Unsaved   []string `json:"unsaved,omitempty"` // answers that could not be recorded, and why
	Refused   int      `json:"refused"`
	SpendUSD  float64  `json:"spend_usd"`
	CapHit    string   `json:"cap_hit,omitempty"`
}

// Server is the replay/record/meter server.
type Server struct {
	opt   Options
	mu    sync.Mutex
	stats Stats
	// unmetered is why spend can no longer be known; once set, nothing more is sent.
	unmetered string
	// paid is held for the length of a call when a dollar cap applies: a call's cost
	// is known only from its answer, so the next one waits for it.
	paid sync.Mutex
	ln   net.Listener
	srv  *http.Server
}

// Start listens on addr.
func Start(addr string, opt Options) (*Server, error) {
	lns, err := listen.Open(addr)
	if err != nil {
		return nil, err
	}
	if opt.Client == nil {
		opt.Client = &http.Client{Timeout: 5 * time.Minute}
	}
	s := &Server{opt: opt, ln: lns[0]}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	for _, ln := range lns {
		go func() { _ = s.srv.Serve(ln) }()
	}
	return s, nil
}

// Close stops the server.
func (s *Server) Close() error { return s.srv.Close() }

// Port is the port the server listens on.
func (s *Server) Port() string {
	_, port, _ := net.SplitHostPort(s.ln.Addr().String())
	return port
}

// Env returns the variables a job needs, for a server reachable at host.
func (s *Server) Env(host string) map[string]string {
	port := s.Port()
	env := map[string]string{"PROBACI_AI_MODE": s.opt.Mode}
	prefix := ""
	if s.opt.Token != "" {
		prefix = "/" + s.opt.Token
	}
	for _, p := range Providers {
		env[p.EnvVar] = "http://" + net.JoinHostPort(host, port) + prefix + "/" + p.Name + p.Suffix
	}
	return env
}

// Stats returns a copy of the counters.
func (s *Server) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.Missing = append([]string(nil), s.stats.Missing...)
	st.Unsaved = append([]string(nil), s.stats.Unsaved...)
	return st
}

// Cassette is one recorded exchange.
type Cassette struct {
	Provider string          `json:"provider"`
	Method   string          `json:"method"`
	Path     string          `json:"path"`
	Request  json.RawMessage `json:"request,omitempty"`
	Status   int             `json:"status"`
	Type     string          `json:"content_type"`
	Body     string          `json:"body"`
	Recorded string          `json:"recorded"`
	file     string
}

// Key identifies a request independent of JSON key order and auth headers.
func Key(provider, method, path string, body []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%s\n", provider, method, path)
	h.Write(canonical(body))
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// publicQuery is a query without the parameters that hold a credential, in one order.
func publicQuery(q neturl.Values) string {
	for name := range q {
		switch strings.ToLower(name) {
		case "key", "api_key", "api-key", "apikey", "access_token", "token", "signature", "sig":
			q.Del(name)
		}
	}
	return q.Encode()
}

func canonical(body []byte) []byte {
	var v any
	if json.Unmarshal(body, &v) != nil {
		return body
	}
	b, _ := json.Marshal(v) // encoding/json sorts map keys
	return b
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	full := strings.TrimPrefix(r.URL.Path, "/")
	if s.opt.Token != "" {
		tok, rest, _ := strings.Cut(full, "/")
		if subtle.ConstantTimeCompare([]byte(tok), []byte(s.opt.Token)) != 1 {
			fail(w, http.StatusForbidden, "probaci ai proxy: use the base URL from the job's environment")
			return
		}
		full = rest
	}
	parts := strings.SplitN(full, "/", 2)
	var prov *Provider
	for i := range Providers {
		if Providers[i].Name == parts[0] {
			prov = &Providers[i]
		}
	}
	if prov == nil {
		fail(w, http.StatusNotFound, "probaci ai proxy: unknown provider prefix "+parts[0])
		return
	}
	rest := "/"
	if len(parts) == 2 {
		rest += parts[1]
	}
	// Some providers take the API key and the kind of answer in the query, so it goes
	// upstream as it came, but only what is not a credential identifies the call.
	query, saved := "", rest
	if r.URL.RawQuery != "" {
		query = "?" + r.URL.RawQuery
	}
	if q := publicQuery(r.URL.Query()); q != "" {
		saved += "?" + q
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	key := Key(prov.Name, r.Method, saved, body)
	path := filepath.Join(s.opt.Dir, prov.Name, key+".json")

	switch s.opt.Mode {
	case "local":
		if prov.Name != "openai" {
			fail(w, http.StatusNotImplemented, "probaci ai proxy: local mode serves the OpenAI-compatible API only; record "+prov.Name+" responses instead")
			return
		}
		s.forward(w, r, strings.TrimSuffix(s.opt.LocalURL, "/v1")+rest+query, rewriteModel(body, s.opt.LocalModel), nil, false)
		return
	case "live":
		if s.opt.MaxUSD > 0 {
			s.paid.Lock()
			defer s.paid.Unlock()
		}
		if msg := s.checkCap(); msg != "" {
			fail(w, http.StatusTooManyRequests, msg)
			return
		}
		s.forward(w, r, prov.Upstream+rest+query, body, &Cassette{Provider: prov.Name, Path: saved, file: path}, true)
		return
	}
	// offline
	if c, err := load(path); err == nil {
		s.mu.Lock()
		s.stats.Replayed++
		s.mu.Unlock()
		w.Header().Set("Content-Type", c.Type)
		w.Header().Set("X-Probaci-Replay", key)
		w.WriteHeader(c.Status)
		_, _ = io.WriteString(w, c.Body)
		return
	}
	if s.opt.Record {
		s.forward(w, r, prov.Upstream+rest+query, body, &Cassette{Provider: prov.Name, Path: saved, file: path}, false)
		return
	}
	s.mu.Lock()
	s.stats.Missing = append(s.stats.Missing, prov.Name+" "+r.Method+" "+saved+" key="+key)
	s.mu.Unlock()
	fail(w, http.StatusNotImplemented, fmt.Sprintf("probaci: no recording for %s %s (key %s). Tests run offline; ask a human to record it with ai.record: true, or mock the call.", r.Method, saved, key))
}

// checkCap reserves one request, or says why no more may be sent. The request is
// counted here, under the same lock as the check, so parallel calls cannot pass
// the cap together.
func (s *Server) checkCap() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opt.MaxRequests > 0 && s.stats.Forwarded >= s.opt.MaxRequests {
		s.stats.Refused++
		s.stats.CapHit = fmt.Sprintf("request cap %d reached", s.opt.MaxRequests)
		return "probaci: eval " + s.stats.CapHit
	}
	if s.opt.MaxUSD > 0 && s.stats.SpendUSD >= s.opt.MaxUSD {
		s.stats.Refused++
		s.stats.CapHit = fmt.Sprintf("spend cap $%.2f reached", s.opt.MaxUSD)
		return "probaci: eval " + s.stats.CapHit
	}
	if s.unmetered != "" {
		s.stats.Refused++
		s.stats.CapHit = "spend unknown: " + s.unmetered
		return "probaci: eval stopped, " + s.stats.CapHit
	}
	s.stats.Forwarded++
	return ""
}

func (s *Server) forward(w http.ResponseWriter, r *http.Request, url string, body []byte, save *Cassette, meter bool) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, url, bytes.NewReader(body))
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	for k, v := range r.Header {
		// Without Accept-Encoding the client decompresses by itself, so the usage
		// block can be read and a recording holds text.
		if !strings.EqualFold(k, "Host") && !strings.EqualFold(k, "Content-Length") && !strings.EqualFold(k, "Accept-Encoding") {
			req.Header[k] = v
		}
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		if meter && r.Context().Err() != nil {
			// The caller hung up after the request went out; it may have been billed.
			s.stopSpending(r.Method + " " + r.URL.Path + " was cancelled before its answer arrived")
		}
		// The message quotes the address, whose query can hold the API key.
		var ue *neturl.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		fail(w, http.StatusBadGateway, "probaci ai proxy: "+err.Error())
		return
	}
	defer resp.Body.Close()
	rb, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	in, out, metered := usage(rb)
	s.mu.Lock()
	if meter {
		s.stats.SpendUSD += in*s.opt.PriceInPerM/1e6 + out*s.opt.PriceOutPerM/1e6
	} else {
		s.stats.Forwarded++ // a metered call was counted by checkCap
	}
	s.mu.Unlock()
	if meter && r.Method == http.MethodPost && resp.StatusCode < 300 && !strings.HasSuffix(r.URL.Path, "/count_tokens") && (!metered || readErr != nil) {
		s.stopSpending("the answer to " + r.Method + " " + r.URL.Path + " carried no usage (for an OpenAI chat stream, send stream_options.include_usage)")
	}
	// A refused or failed call is not the answer a test should replay from then on.
	if save != nil && resp.StatusCode < 400 && readErr == nil {
		c := *save
		c.Method, c.Request, c.Status = r.Method, json.RawMessage(canonical(body)), resp.StatusCode
		c.Type, c.Body, c.Recorded = resp.Header.Get("Content-Type"), string(rb), time.Now().UTC().Format(time.RFC3339)
		if !json.Valid(c.Request) {
			c.Request = nil
		}
		b, _ := json.MarshalIndent(c, "", "  ")
		err := os.MkdirAll(filepath.Dir(save.file), 0o755)
		if err == nil {
			err = os.WriteFile(save.file, b, 0o644)
		}
		s.mu.Lock()
		if err == nil {
			s.stats.Recorded++
		} else {
			s.stats.Unsaved = append(s.stats.Unsaved, save.Provider+" "+r.Method+" "+save.Path+": "+err.Error())
		}
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(rb)
}

func load(path string) (*Cassette, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Cassette
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.Status == 0 {
		c.Status = 200
	}
	return &c, nil
}

// stopSpending refuses every later paid call: a cap on spend that cannot be read
// is not a cap.
func (s *Server) stopSpending(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opt.MaxUSD > 0 && s.unmetered == "" {
		s.unmetered = why
	}
}

// usage reads the token counts from an answer, plain JSON or a stream of
// server-sent events. A stream reports running totals, so the largest value of
// each count is the final one. ok is false when no count was found.
func usage(body []byte) (in, out float64, ok bool) {
	docs := [][]byte{body}
	if !json.Valid(body) {
		docs = nil
		for _, l := range bytes.Split(body, []byte("\n")) {
			if d, found := bytes.CutPrefix(bytes.TrimSpace(l), []byte("data:")); found {
				docs = append(docs, d)
			}
		}
	}
	for _, d := range docs {
		var v struct {
			tokenCounts
			Message  tokenCounts `json:"message"`  // Anthropic message_start
			Response tokenCounts `json:"response"` // OpenAI Responses API events
		}
		if json.Unmarshal(d, &v) != nil {
			continue
		}
		for _, c := range []tokenCounts{v.tokenCounts, v.Message, v.Response} {
			if c.Usage != nil {
				ok = true
				in = max(in, c.Usage.PromptTokens, c.Usage.InputTokens+c.Usage.cached())
				out = max(out, c.Usage.CompletionTokens, c.Usage.OutputTokens)
			}
			if c.Gemini != nil {
				ok = true
				in = max(in, c.Gemini.Prompt)
				out = max(out, c.Gemini.Candidates+c.Gemini.Thoughts)
			}
		}
	}
	return in, out, ok
}

// tokenCounts holds the usage blocks the known providers send. OpenAI chat uses
// prompt/completion_tokens; Anthropic and the OpenAI Responses API use
// input/output_tokens; Gemini uses usageMetadata.
type tokenCounts struct {
	Usage  *usageBlock `json:"usage"`
	Gemini *struct {
		Prompt     float64 `json:"promptTokenCount"`
		Candidates float64 `json:"candidatesTokenCount"`
		Thoughts   float64 `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

type usageBlock struct {
	PromptTokens     float64 `json:"prompt_tokens"`
	CompletionTokens float64 `json:"completion_tokens"`
	InputTokens      float64 `json:"input_tokens"`
	OutputTokens     float64 `json:"output_tokens"`
	CacheWrite       float64 `json:"cache_creation_input_tokens"`
	CacheRead        float64 `json:"cache_read_input_tokens"`
	CacheCreation    struct {
		OneHour float64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// cached is what Anthropic's prompt cache costs, in input tokens: 1.25 for each token
// written, 2 when it is kept for an hour, and at most 0.1 for each token read
// (https://platform.claude.com/docs/en/build-with-claude/prompt-caching, 2026-12-22).
func (u *usageBlock) cached() float64 {
	return 1.25*u.CacheWrite + 0.75*u.CacheCreation.OneHour + 0.1*u.CacheRead
}

func rewriteModel(body []byte, model string) []byte {
	if model == "" {
		return body
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	if _, ok := m["model"]; ok {
		m["model"] = model
	}
	b, _ := json.Marshal(m)
	return b
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"type": "probaci", "message": msg}})
	_, _ = w.Write(b)
}

// ListRecordings returns recorded keys per provider, for `explain` and doctor.
//
// Deprecated: nothing calls it.
func ListRecordings(dir string) map[string]int {
	out := map[string]int{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			files, _ := filepath.Glob(filepath.Join(dir, e.Name(), "*.json"))
			out[e.Name()] = len(files)
		}
	}
	return out
}
