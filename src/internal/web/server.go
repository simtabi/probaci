// Package web is the `serve` command: pages on this machine that start runs, show
// them as they go, and open the records of earlier ones. It reads the same config
// and writes the same records as `probaci run`.
//
// A browser can choose a project, a tier and jobs from the project's config. It
// cannot send a command, a path or a setting. With ManageRunners it can also pause
// and resume a pool of runners, change its size within the limit set in the
// terminal, describe a new pool of containers or VMs, and end one runner.
package web

import (
	"context"
	"errors"
	"html/template"
	"net"
	"net/http"
	"time"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/fleet"
)

// Options configure a Server.
type Options struct {
	Projects []string // project roots, each with its own .probaci.yml
	ReadOnly bool     // show runs, but start and stop nothing
	// ManageRunners lets the browser change the pools of this person's own runners.
	ManageRunners bool
	// Health looks at all that the runners need. With ask it also asks the servers that jobs
	// come from, which uses their tokens.
	Health func(ctx context.Context, setup *fleet.Setup, ask bool) []doctor.Check
	Hosts  []string // more names it is reached by, as a proxy's
}

// Server is the web UI on one listener.
type Server struct {
	opts    Options
	ln      net.Listener
	hosts   []string
	cookie  string
	gate    gate
	health  string // the token of /healthz
	live    live
	assets  map[string]asset
	pages   map[string]*template.Template
	handler http.Handler
	now     func() time.Time
	ctx     context.Context // ends with the server, and with it a run
	cancel  context.CancelFunc
	// readTimeout is how long a browser may take to send a request.
	readTimeout time.Duration
}

// New prepares the web UI for ln.
func New(ln net.Listener, opts Options) (*Server, error) {
	if len(opts.Projects) == 0 {
		return nil, errors.New("no project to show")
	}
	s := &Server{opts: opts, ln: ln, hosts: allowedHosts(ln.Addr(), opts.Hosts), health: randomToken(), now: time.Now, readTimeout: 30 * time.Second}
	s.gate.token = randomToken()
	// Cookies are shared by every port of a host; the name keeps two servers apart.
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return nil, err
	}
	s.cookie = "probaci_session_" + port
	if s.assets, err = loadAssets(); err != nil {
		return nil, err
	}
	if s.pages, err = parsePages(s.assets); err != nil {
		return nil, err
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.handler = s.protect(s.routes())
	return s, nil
}

// URL is the address that signs a browser in, once.
func (s *Server) URL() string { return "http://" + reachable(s.ln.Addr()) + "/?token=" + s.gate.token }

// HealthToken is what a request for /healthz has to send in the HealthHeader.
func (s *Server) HealthToken() string { return s.health }

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/{hash}/{path...}", s.serveAsset)
	mux.HandleFunc("GET /favicon.ico", s.serveFavicon)
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /project", s.overview)
	mux.HandleFunc("GET /runs", s.runs)
	mux.HandleFunc("GET /runs/current", s.current)
	mux.HandleFunc("GET /runs/current/events", s.events)
	mux.HandleFunc("GET /runs/{id}", s.run)
	mux.HandleFunc("GET /runs/{id}/record.json", s.record)
	mux.HandleFunc("GET /runs/{id}/log", s.jobLog)
	mux.HandleFunc("GET /config", s.config)
	mux.HandleFunc("GET /environment", s.environment)
	mux.HandleFunc("GET /licenses", s.licenses)
	mux.HandleFunc("GET /runners", s.runners)
	mux.HandleFunc("GET /runners/events", s.runnersChanged)
	mux.HandleFunc("GET /runners/connections", s.connections)
	mux.HandleFunc("GET /runners/images", s.images)
	mux.HandleFunc("GET /runners/activity", s.activity)
	mux.HandleFunc("GET /runners/usage", s.usage)
	mux.HandleFunc("GET /runners/health", s.healthPage)
	mux.HandleFunc("GET /runners/check", s.workflowCheck)
	mux.HandleFunc("GET /runners/pools/{name}", s.pool)
	mux.HandleFunc("GET /runners/{name}", s.oneRunner)
	if s.manages() {
		mux.HandleFunc("GET /runners/new-pool", s.newPool)
		mux.HandleFunc("POST /runners/new-pool", s.addPool)
		mux.HandleFunc("POST /runners/images", s.buildImage)
		mux.HandleFunc("POST /runners/images/{name}/refresh", s.refreshImage)
		mux.HandleFunc("POST /runners/images/{name}/remove", s.removeImage)
		mux.HandleFunc("POST /runners/pools/{name}/pause", s.pausePool)
		mux.HandleFunc("POST /runners/pools/{name}/resume", s.resumePool)
		mux.HandleFunc("POST /runners/pools/{name}/scale", s.scalePool)
		mux.HandleFunc("POST /runners/{name}/drain", s.drainRunner)
		mux.HandleFunc("POST /runners/{name}/remove", s.removeRunner)
	}
	if !s.opts.ReadOnly {
		// A read-only server does not have these routes, so no mistake in a check can open them.
		mux.HandleFunc("POST /runs", s.start)
		mux.HandleFunc("POST /runs/current/cancel", s.cancelRun)
		mux.HandleFunc("POST /server/stop", s.stopServer)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if s.opts.ReadOnly && r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			s.fail(w, r, http.StatusMethodNotAllowed, "Read-only", "This server was started with --read-only. It cannot start or stop anything.")
			return
		}
		s.fail(w, r, http.StatusNotFound, "Not found", "There is no page at this address.")
	})
	return mux
}

// Serve answers until ctx ends or someone stops the server from a page. A run in
// progress is cancelled, and its record is written, before it returns.
func (s *Server) Serve(ctx context.Context) error {
	srv := &http.Server{Handler: s.handler, ReadTimeout: s.readTimeout, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(s.ln) }()
	select {
	case err := <-failed:
		s.Close()
		return err
	case <-ctx.Done():
	case <-s.ctx.Done():
	}
	s.Close() // ends the event streams too, which Shutdown would wait for
	grace, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	return srv.Shutdown(grace)
}

// Close cancels a run in progress and waits for it.
func (s *Server) Close() {
	s.cancel()
	s.live.wg.Wait()
}
