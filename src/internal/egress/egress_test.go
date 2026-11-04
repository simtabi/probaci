package egress_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/egress"

	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestMatch(t *testing.T) {
	pats := []string{"registry.npmjs.org", "*.openai.azure.com", "bedrock-runtime.*.amazonaws.com"}
	for host, want := range map[string]bool{
		"registry.npmjs.org": true, "REGISTRY.npmjs.org.": true, "evil-registry.npmjs.org": false,
		"x.openai.azure.com": true, "openai.azure.com": false,
		"bedrock-runtime.us-east-1.amazonaws.com": true, "bedrock-runtime..amazonaws.com": false,
	} {
		if got := egress.Match(host, pats); got != want {
			t.Errorf("%s: %v want %v", host, got, want)
		}
	}
}

func TestProxyAllowsBlocksAndRecords(t *testing.T) {
	testutil.RequireListen(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "pkg") }))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	p, err := egress.Start("127.0.0.1:0")
	if err != nil {
		t.Skipf("cannot listen locally: %v", err)
	}
	defer p.Close()
	p.Register("job1", egress.Policy{Allow: []string{u.Hostname()}, Paid: []string{"api.openai.com"}})
	client := func(tok string) *http.Client {
		pu, _ := url.Parse("http://" + tok + "@" + p.Addr())
		return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	}
	resp, err := client("job1").Get(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "pkg" {
		t.Fatalf("allowlisted host: %d %s", resp.StatusCode, body)
	}
	resp, err = client("job1").Get("http://api.openai.com/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(body), "paid API host") {
		t.Fatalf("paid host must be refused: %d %s", resp.StatusCode, body)
	}
	resp, err = client("stranger").Get(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("unknown token must be refused, got %d", resp.StatusCode)
	}
	evs := p.Events("job1")
	paid := 0
	for _, e := range evs {
		if e.Paid && !e.Allowed {
			paid++
		}
	}
	if len(evs) != 2 || paid != 1 {
		t.Fatalf("events: %+v", evs)
	}
}
