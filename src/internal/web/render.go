package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/version"
)

type asset struct {
	body []byte
	hash string
}

// loadAssets reads the embedded files with a hash each, so their addresses change
// with their content and browsers may keep them for good.
func loadAssets() (map[string]asset, error) {
	out := map[string]asset{}
	err := fs.WalkDir(assetFS, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := assetFS.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		out[strings.TrimPrefix(p, "assets/")] = asset{body, hex.EncodeToString(sum[:])[:12]}
		return nil
	})
	return out, err
}

// parsePages parses every page over the layout, so a broken template stops the
// server from starting.
func parsePages(assets map[string]asset) (map[string]*template.Template, error) {
	base, err := template.New("layout.html").Funcs(funcs(assets)).ParseFS(templateFS, "templates/layout.html")
	if err != nil {
		return nil, err
	}
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	out := map[string]*template.Template{}
	for _, f := range files {
		name := strings.TrimSuffix(path.Base(f), ".html")
		if name == "layout" {
			continue
		}
		t, err := template.Must(base.Clone()).ParseFS(templateFS, f)
		if err != nil {
			return nil, err
		}
		out[name] = t
	}
	return out, nil
}

func funcs(assets map[string]asset) template.FuncMap {
	return template.FuncMap{
		"asset": func(name string) (string, error) {
			a, ok := assets[name]
			if !ok {
				return "", fmt.Errorf("no asset %q", name)
			}
			return "/assets/" + a.hash + "/" + name, nil
		},
		// Icons stand beside text that says the same, so readers skip them. They are
		// Tabler's own files, not input.
		"icon": func(name string) (template.HTML, error) {
			a, ok := assets["vendor/icons/"+name+".svg"]
			if !ok {
				return "", fmt.Errorf("no icon %q", name)
			}
			return template.HTML(strings.Replace(string(a.body), "<svg", `<svg aria-hidden="true"`, 1)), nil
		},
		"plain": report.Plain,
		"base":  filepath.Base,
		"add":   func(a, b int) int { return a + b },
		"when":  func(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") },
		"clock": func(t time.Time) string { return t.Local().Format("15:04:05") },
		"iso":   func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
		"stamp": func(s string) string { // the record's own time format
			t, err := time.Parse(time.RFC3339, s)
			if err != nil {
				return report.Plain(s)
			}
			return t.Local().Format("2006-01-02 15:04:05")
		},
		"dur": func(ms int64) string {
			d := time.Duration(ms) * time.Millisecond
			switch {
			case d < time.Second:
				return d.String()
			case d < time.Minute:
				return d.Round(100 * time.Millisecond).String()
			}
			return d.Round(time.Second).String()
		},
		"short": func(s string) string {
			s = strings.TrimPrefix(s, "sha256:")
			return s[:min(len(s), 12)]
		},
		"status": statusClass,
		"dict": func(k1 string, v1 any, k2 string, v2 any) map[string]any { // for a template that needs two values
			return map[string]any{k1: v1, k2: v2}
		},
		"jobs": func(n int) string {
			if n == 1 {
				return "1 job"
			}
			return strconv.Itoa(n) + " jobs"
		},
		"stage": func(s string) string { // of a runner
			switch s {
			case "busy", "starting":
				return "status-blue"
			case "idle":
				return "status-green"
			case "unknown":
				return "status-yellow"
			}
			return "status-secondary"
		},
		"happened": func(kind string) string {
			switch kind {
			case "problem":
				return "status-red"
			case "started":
				return "status-blue"
			case "ended":
				return "status-green"
			}
			return "status-secondary"
		},
	}
}

// statusClass is Tabler's colour for the status of a job, check or run.
func statusClass(status string) string {
	switch status {
	case report.StatusPass, "ok":
		return "status-green"
	case report.StatusSkipped, "pending", report.StatusCancelled:
		return "status-secondary"
	case "running":
		return "status-blue"
	case report.StatusFlaky, "warn":
		return "status-yellow"
	}
	return "status-red"
}

// view is what every page gets.
type view struct {
	Title    string
	Nav      string // the menu entry that is open
	CSRF     string // "" for a browser that is not signed in
	Version  string
	ReadOnly bool
	Manage   bool // the pools of runners can be changed
	Running  bool
	Data     any
	query    url.Values
}

// Open is the tab that is open: the one the address names, if the page has it.
func (v view) Open(first string, others ...string) string {
	if asked := v.query.Get("tab"); slices.Contains(others, asked) {
		return asked
	}
	return first
}

type tab struct {
	Href, ID, Name string
	Count          int // not shown below 0
	Open           bool
}

// Tab is one tab. Its link opens it without the script too, and keeps the project.
func (v view) Tab(open, id, name string, count int) tab {
	q := url.Values{"tab": {id}}
	if p := v.query.Get("project"); p != "" {
		q.Set("project", p)
	}
	return tab{"?" + q.Encode(), id, name, count, open == id}
}

func (s *Server) page(w http.ResponseWriter, r *http.Request, status int, name, nav, title string, data any) {
	v := view{Title: title, Nav: nav, CSRF: csrfOf(r), Version: version.Version, ReadOnly: s.opts.ReadOnly, Manage: s.manages(), Data: data, query: r.URL.Query()}
	if v.CSRF != "" {
		run, _, ok := s.live.get(0)
		v.Running = ok && run.Running()
	}
	var buf bytes.Buffer // so an error is an error and not half a page
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", v); err != nil {
		http.Error(w, "probaci could not draw this page: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

type failure struct {
	Status         int
	Heading, Text  string
	Link, LinkText string
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, heading, text string) {
	s.failLink(w, r, status, heading, text, "/", "Back to the overview")
}

func (s *Server) failLink(w http.ResponseWriter, r *http.Request, status int, heading, text, link, linkText string) {
	s.page(w, r, status, "error", "", heading, failure{status, heading, report.Plain(text), link, linkText})
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("path")
	a, ok := s.assets[name]
	if !ok || r.PathValue("hash") != a.hash { // an address that is kept for good must not change content
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	writeAsset(w, name, a.body)
}

// serveFavicon answers the address browsers ask for by themselves.
func (s *Server) serveFavicon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=86400")
	writeAsset(w, "favicon.svg", s.assets["favicon.svg"].body)
}

func writeAsset(w http.ResponseWriter, name string, body []byte) {
	kind := "text/plain; charset=utf-8"
	switch path.Ext(name) {
	case ".css":
		kind = "text/css; charset=utf-8"
	case ".js":
		kind = "text/javascript; charset=utf-8"
	case ".svg":
		kind = "image/svg+xml"
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(body)
}
