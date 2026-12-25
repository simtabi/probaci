// Package relay carries HTTP requests over a pair of pipes. A container with no
// network runs Serve on its loopback, and probaci holds the container's stdin and
// stdout and runs Answer, which sends each request to one fixed address. A job that
// shares the container's loopback can therefore reach that address and nothing else.
package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// maxBody matches what the replay server reads of a request.
const maxBody = 32 << 20

// message is one JSON line in either direction.
type message struct {
	Ready  bool        `json:"ready,omitempty"` // first line from Serve: it is listening
	ID     uint64      `json:"id,omitempty"`
	Method string      `json:"method,omitempty"`
	URI    string      `json:"uri,omitempty"` // path and query only
	Status int         `json:"status,omitempty"`
	Header http.Header `json:"header,omitempty"`
	Body   []byte      `json:"body,omitempty"`
}

// writer serialises messages from concurrent requests.
type writer struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (w *writer) send(m message) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.enc.Encode(m)
}

// Serve accepts requests on ln, writes them to out and answers from in. It returns
// when in ends, which is how the other side stops it.
func Serve(ln net.Listener, in io.Reader, out io.Writer) error {
	w := &writer{enc: json.NewEncoder(out)}
	var mu sync.Mutex
	var next uint64
	waiting := map[uint64]chan message{}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxBody))
		if err != nil {
			http.Error(rw, "probaci relay: "+err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		reply := make(chan message, 1)
		mu.Lock()
		next++
		id := next
		waiting[id] = reply
		mu.Unlock()
		defer func() {
			mu.Lock()
			delete(waiting, id)
			mu.Unlock()
		}()
		if err := w.send(message{ID: id, Method: r.Method, URI: r.URL.RequestURI(), Header: r.Header, Body: body}); err != nil {
			http.Error(rw, "probaci relay: "+err.Error(), http.StatusBadGateway)
			return
		}
		select {
		case m := <-reply:
			for k, v := range m.Header {
				rw.Header()[k] = v
			}
			rw.WriteHeader(m.Status)
			_, _ = rw.Write(m.Body)
		case <-r.Context().Done():
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	if err := w.send(message{Ready: true}); err != nil {
		return err
	}
	dec := json.NewDecoder(in)
	for {
		var m message
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		mu.Lock()
		reply := waiting[m.ID]
		mu.Unlock()
		if reply != nil {
			reply <- m
		}
	}
}

// Answer reads requests from in, sends each to target (host:port) and writes the
// answers to out. It calls ready once the other side is listening and returns when
// in ends, which cuts off the requests nobody waits for any more, as the end of ctx
// does. Only the path and query come from the request.
func Answer(ctx context.Context, in io.Reader, out io.Writer, target string, ready func()) error {
	w := &writer{enc: json.NewEncoder(out)}
	client := &http.Client{
		Transport:     &http.Transport{DisableCompression: true}, // and no proxy from the environment
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dec := json.NewDecoder(in)
	for {
		var m message
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if m.Ready {
			ready()
			continue
		}
		wg.Go(func() { _ = w.send(forward(ctx, client, target, m)) })
	}
}

func forward(ctx context.Context, client *http.Client, target string, m message) message {
	fail := func(err error) message {
		return message{ID: m.ID, Status: http.StatusBadGateway, Body: []byte("probaci relay: " + err.Error() + "\n")}
	}
	u, err := url.ParseRequestURI(m.URI)
	if err != nil {
		return fail(err)
	}
	if !strings.HasPrefix(m.URI, "/") {
		return fail(errors.New("not a path"))
	}
	u.Scheme, u.Host, u.User = "http", target, nil
	req, err := http.NewRequestWithContext(ctx, m.Method, u.String(), bytes.NewReader(m.Body))
	if err != nil {
		return fail(err)
	}
	req.Header = m.Header
	resp, err := client.Do(req)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fail(err)
	}
	resp.Header.Del("Content-Length") // set again from the body
	return message{ID: m.ID, Status: resp.StatusCode, Header: resp.Header, Body: body}
}
