package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	csrfField = "csrf"
	// HealthPath answers a script that sends the token in HealthHeader.
	HealthPath   = "/healthz"
	HealthHeader = "X-Probaci-Token"
	// sessionLife ends a session however busy it is; `serve` prints a new link.
	sessionLife = 12 * time.Hour
	// maxBody is far more than any form here sends.
	maxBody = 64 << 10
	// contentPolicy lets a page load from this server only, with nothing inline.
	// Tabler's CSS draws checkboxes and selects from data: images.
	contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; font-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
)

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the program instead
	return base64.RawURLEncoding.EncodeToString(b)
}

func equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// gate holds the sign-in token, which works once, and the session it became.
// One link signs in one browser, so there is never more than one session.
type gate struct {
	mu      sync.Mutex
	token   string // "" once used
	session string
	csrf    string
	ends    time.Time
}

// signIn exchanges the token for a session ID.
func (g *gate) signIn(token string, now time.Time) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token == "" || !equal(token, g.token) {
		return "", false
	}
	g.token, g.session, g.csrf, g.ends = "", randomToken(), randomToken(), now.Add(sessionLife)
	return g.session, true
}

// check returns the session's form token, or false when id is not a live session.
func (g *gate) check(id string, now time.Time) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.session == "" || !equal(id, g.session) || !now.Before(g.ends) {
		return "", false
	}
	return g.csrf, true
}

// signedIn reports whether the session of a request that is still being answered is
// live. A stream asks again and again, as it can outlast its session.
func (s *Server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(s.cookie)
	if err != nil {
		return false
	}
	_, ok := s.gate.check(c.Value, s.now())
	return ok
}

type ctxKey struct{}

// csrfOf is the form token of the signed-in request, or "".
func csrfOf(r *http.Request) string {
	s, _ := r.Context().Value(ctxKey{}).(string)
	return s
}

// protect wraps every route: headers, known host, session, then form checks.
func (s *Server) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)

		if !slices.ContainsFunc(s.hosts, func(a string) bool { return strings.EqualFold(a, r.Host) }) {
			s.fail(w, r, http.StatusMisdirectedRequest, "Unknown host", "This server answers only to the address it printed when it started.")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/favicon.ico" {
			next.ServeHTTP(w, r) // public files, which the sign-in page uses too
			return
		}
		if r.URL.Path == HealthPath {
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Cache-Control", "no-store")
			if !equal(r.Header.Get(HealthHeader), s.health) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("probaci\n"))
			return
		}
		if token := r.URL.Query().Get("token"); token != "" && r.Method == http.MethodGet {
			id, ok := s.gate.signIn(token, s.now())
			if !ok {
				s.fail(w, r, http.StatusUnauthorized, "This link does not work", "A sign-in link works once. Stop probaci serve and start it again for a new one.")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(sessionLife.Seconds())})
			// Go to a fixed page, so the token leaves the address bar and a crafted
			// path cannot send the browser elsewhere.
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(s.cookie)
		if err != nil {
			s.signedOut(w, r)
			return
		}
		csrf, ok := s.gate.check(c.Value, s.now())
		if !ok {
			s.signedOut(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, csrf))
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) {
				s.fail(w, r, http.StatusForbidden, "Refused", "Changes can only be made from this server's own pages.")
				return
			}
			if !equal(r.PostFormValue(csrfField), csrf) {
				s.fail(w, r, http.StatusForbidden, "This form is out of date", "Reload the page and try again.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) signedOut(w http.ResponseWriter, r *http.Request) {
	s.fail(w, r, http.StatusUnauthorized, "Sign in with the link", "Open the link probaci serve printed when it started. It signs in one browser, once, for 12 hours.")
}

// sameOrigin reports whether a change comes from one of this server's pages. The
// host was checked already, so the origin only has to name the same one. It is https
// behind a proxy that adds TLS.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		return r.Header.Get("Sec-Fetch-Site") == "same-origin"
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}
