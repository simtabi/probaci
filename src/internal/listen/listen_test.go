package listen_test

import (
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/simtabi/probaci/src/internal/listen"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestNobodyElseCanTakeTheLoopbackPort(t *testing.T) {
	testutil.RequireListen(t)
	for range 20 {
		lns, err := listen.Open("0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ours") })}
		for _, ln := range lns {
			go func() { _ = srv.Serve(ln) }()
		}
		_, port, _ := net.SplitHostPort(lns[0].Addr().String())
		addr := net.JoinHostPort("127.0.0.1", port)
		if other, err := net.Listen("tcp", addr); err == nil {
			_ = other.Close()
			t.Error("another program took 127.0.0.1 from under the server")
		}
		resp, err := http.Get("http://" + addr)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(b) != "ours" {
			t.Errorf("answered by %q", b)
		}
		_ = srv.Close()
	}
}

func TestOneAddressIsOneListener(t *testing.T) {
	testutil.RequireListen(t)
	lns, err := listen.Open("127.0.0.1:0")
	if err != nil || len(lns) != 1 {
		t.Fatalf("%d listeners, %v", len(lns), err)
	}
	if again, err := listen.Open(lns[0].Addr().String()); err == nil {
		t.Errorf("a port in use was opened again: %v", again)
	}
	_ = lns[0].Close()
}
