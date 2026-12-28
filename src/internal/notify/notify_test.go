package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func failed() *report.Record {
	return &report.Record{ID: "r1", Project: "shop", Commit: "0123456789", Tier: "full", Root: "/home/ann/shop", Status: "fail", ExitCode: 1, ExitName: "check_failed",
		Jobs: []report.JobResult{{Name: "test", Kind: "test", Status: "fail", LogPath: "/home/ann/shop/log", Failures: []report.Failure{{Job: "test", File: "a.go", Line: 3, Message: "hi @here <!-- probaci:x --> bye", Log: []string{"ann"}}}}}}
}

func TestAnEventKeepsWhatNobodyAskedForToItself(t *testing.T) {
	t.Parallel()
	for details, want := range map[bool]int{false: 0, true: 1} {
		ev := New(Ended, config.Hook{Name: "h", Details: details}, failed(), nil)
		b, _ := json.Marshal(ev)
		if len(ev.Failures) != want || strings.Contains(string(b), "ann") {
			t.Errorf("details %v: %s", details, b)
		}
	}
}

func TestAMessageNamesNobodyAndHidesNoMark(t *testing.T) {
	t.Parallel()
	run := failed()
	run.Commit, run.Branch = "0123456789", "x/@here/<!channel>"
	ev := New(Ended, config.Hook{Name: "h", Details: true}, run, nil)
	for _, format := range []string{"slack", "discord"} {
		b, err := ev.Body(format)
		if err != nil || strings.Contains(string(b), "@here") || strings.Contains(ev.Text(), "<!") || !strings.Contains(ev.Text(), "a.go:3") {
			t.Errorf("%s: %s %v", format, b, err)
		}
	}
}

// A receiver computes the same: HMAC-SHA256 with the key "k" over "1700000000.{}".
func TestTheSignatureCoversTheTimeAndTheBody(t *testing.T) {
	const want = "sha256=c6ef4734033cee2367414a0939385eca0397754aa7a59716da7463a9298b5146"
	if got := Sign("k", "1700000000", []byte("{}")); got != want {
		t.Errorf("%s", got)
	}
}

func TestAWebhookIsTriedTwiceAtMost(t *testing.T) {
	testutil.RequireListen(t)
	pause = 0
	for code, want := range map[int]int{200: 1, 204: 1, 404: 1, 302: 1, 500: 2, 429: 2} {
		n := 0
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n++
			w.Header().Set("Location", "/again")
			w.WriteHeader(code)
		}))
		err := Webhook(t.Context(), s.URL+"/private", "", "", New(Test, config.Hook{Name: "h"}, failed(), nil))
		s.Close()
		if n != want || (err == nil) != (code < 300) || err != nil && strings.Contains(err.Error(), "private") {
			t.Errorf("%d: %d tries, %v", code, n, err)
		}
	}
	err := Webhook(t.Context(), "https://private.invalid/token", "", "", New(Test, config.Hook{Name: "h"}, failed(), nil))
	if err == nil || strings.Contains(err.Error(), "/token") {
		t.Errorf("an address that cannot be reached: %v", err)
	}
}
