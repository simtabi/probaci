package relay_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/relay"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestRequestsReachOnlyTheTarget(t *testing.T) {
	testutil.RequireListen(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://192.0.2.1/", http.StatusFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Seen", r.Header.Get("X-Sent"))
		w.WriteHeader(http.StatusTeapot)
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.RequestURI(), b)
	}))
	defer target.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	reqR, reqW := io.Pipe()
	ansR, ansW := io.Pipe()
	served, answered, ready := make(chan error, 1), make(chan error, 1), make(chan struct{})
	go func() { served <- relay.Serve(ln, ansR, reqW); _ = reqW.Close() }()
	go func() {
		answered <- relay.Answer(t.Context(), reqR, ansW, strings.TrimPrefix(target.URL, "http://"), func() { close(ready) })
	}()
	<-ready

	base := "http://" + ln.Addr().String()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/v1/x?n=%d", base, i), strings.NewReader(fmt.Sprint("body", i)))
			req.Header.Set("X-Sent", fmt.Sprint(i))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if want := fmt.Sprintf("POST /v1/x?n=%d body%d", i, i); string(b) != want || resp.StatusCode != http.StatusTeapot || resp.Header.Get("X-Seen") != fmt.Sprint(i) {
				t.Errorf("got %d %q, want %q", resp.StatusCode, b, want)
			}
		})
	}
	wg.Wait()
	// A request naming another host still goes to the target, and a redirect is
	// handed back rather than followed from the host.
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(conn, "GET http://192.0.2.1/other HTTP/1.1\r\nHost: 192.0.2.1\r\nConnection: close\r\n\r\n")
	b, _ := io.ReadAll(conn)
	if !strings.Contains(string(b), "GET /other") {
		t.Errorf("another host: %q", b)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(base + "/away")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Errorf("redirect: %d", resp.StatusCode)
	}

	_ = ansW.Close()
	if err := <-served; err != nil {
		t.Errorf("serve: %v", err)
	}
	if err := <-answered; err != nil {
		t.Errorf("answer: %v", err)
	}
	if _, err := net.Dial("tcp", ln.Addr().String()); err == nil {
		t.Error("still listening after the other side went away")
	}
}

func TestAnswerRefusesWhatIsNotAPath(t *testing.T) {
	var out strings.Builder
	in := `{"id":1,"method":"GET","uri":"http://192.0.2.1/"}` + "\n"
	if err := relay.Answer(t.Context(), strings.NewReader(in), &out, "127.0.0.1:9", func() {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"status":502`) {
		t.Errorf("%s", out.String())
	}
}

func TestAnswerEndsWithItsInput(t *testing.T) {
	testutil.RequireListen(t)
	asked, release := make(chan struct{}), make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(asked)
		<-release
	}))
	defer slow.Close()
	defer close(release)
	in, w := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- relay.Answer(t.Context(), in, io.Discard, strings.TrimPrefix(slow.URL, "http://"), func() {})
	}()
	if _, err := io.WriteString(w, "{\"id\":1,\"method\":\"GET\",\"uri\":\"/x\"}\n"); err != nil {
		t.Fatal(err)
	}
	<-asked
	_ = w.Close()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it waits for an answer nobody reads")
	}
}
