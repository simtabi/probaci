// Package secrets resolves secrets for the one job that declares them, and masks
// them (and anything shaped like a credential) in every byte probaci writes.
package secrets

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
)

// Resolver fetches secret values. Values are held only in memory for the job's
// duration and are never written to the run directory.
type Resolver struct {
	Root string
	Defs map[string]config.Secret
	// Exec runs an external provider; replaced in tests.
	Exec func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func defaultExec(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		// stderr can echo the reference, never the value; still trimmed to one line.
		return nil, fmt.Errorf("%s: %s", name, firstLine(errb.String()))
	}
	return out.Bytes(), nil
}

// Resolve returns NAME=value pairs for the requested names.
func (r *Resolver) Resolve(names []string) (map[string]string, error) {
	out := map[string]string{}
	run := r.Exec
	if run == nil {
		run = defaultExec
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, name := range names {
		def, ok := r.Defs[name]
		if !ok {
			return nil, fmt.Errorf("secret %s is not declared", name)
		}
		ref := def.Ref
		if ref == "" {
			ref = name
		}
		var val string
		switch def.From {
		case "env":
			v, ok := os.LookupEnv(ref)
			if !ok {
				return nil, fmt.Errorf("secret %s: environment variable %s is not set", name, ref)
			}
			val = v
		case "dotenv":
			v, err := readDotenv(r.dotenvPath(def), ref)
			if err != nil {
				return nil, fmt.Errorf("secret %s: %w", name, err)
			}
			val = v
		case "keychain":
			b, err := run(ctx, "security", "find-generic-password", "-s", ref, "-w")
			if err != nil {
				return nil, fmt.Errorf("secret %s: %w", name, err)
			}
			val = strings.TrimRight(string(b), "\n")
		case "1password":
			b, err := run(ctx, "op", "read", ref)
			if err != nil {
				return nil, fmt.Errorf("secret %s: %w", name, err)
			}
			val = strings.TrimRight(string(b), "\n")
		case "sops":
			b, err := run(ctx, "sops", "--decrypt", "--extract", `["`+ref+`"]`, filepath.Join(r.Root, def.File))
			if err != nil {
				return nil, fmt.Errorf("secret %s: %w", name, err)
			}
			val = strings.TrimRight(string(b), "\n")
		default:
			return nil, fmt.Errorf("secret %s: unknown source %q", name, def.From)
		}
		out[name] = val
	}
	return out, nil
}

// MaskBeside registers the values that stand in the same dotenv files as the named
// secrets and look like credentials themselves. A job with one value of a file can
// often read the rest of it, so they are masked as well.
func (r *Resolver) MaskBeside(m *Masker, names []string) error {
	read := map[string]bool{}
	for _, name := range names {
		def, ok := r.Defs[name]
		if !ok || def.From != "dotenv" || read[r.dotenvPath(def)] {
			continue
		}
		read[r.dotenvPath(def)] = true
		err := EachDotenv(r.dotenvPath(def), func(k, v string) bool {
			for _, form := range dotenvForms(v) {
				maskNeighbour(m, k, form)
			}
			return true
		})
		if err != nil {
			return fmt.Errorf("the rest of %s cannot be read, so it cannot be masked: %w", filepath.Base(r.dotenvPath(def)), err)
		}
	}
	return nil
}

// dotenvForms is a value as it stands, and as loaders read it that end one at its
// closing quote or at a comment.
func dotenvForms(v string) []string {
	forms := []string{v}
	if v != "" && (v[0] == '"' || v[0] == '\'') {
		if end := strings.IndexByte(v[1:], v[0]); end >= 0 {
			forms = append(forms, v[1:1+end])
		}
	} else if value, _, ok := strings.Cut(v, " #"); ok {
		forms = append(forms, strings.TrimSpace(value))
	}
	return forms
}

var (
	// secretName is a name whose value is a credential; aboutSecret one that only says
	// something about a credential, such as how long it lasts.
	secretName  = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret|token|credential|api_?key|(^|_)(pass|pwd|auth|pin|private|webhook|key|dsn)(_|$))`)
	aboutSecret = regexp.MustCompile(`(?i)_(ttl|expir[a-z]*|lifetime|length|size|rounds|cost|issuer|name|type|host|port|user|username|algorithm|enabled|driver|method|mode|path|file)$`)
	// plainValue is an answer to a question, not a credential.
	plainValue = regexp.MustCompile(`(?i)^(true|false|null|none|nil|yes|no|on|off|[0-9]{1,5}|[0-9]+\.[0-9]+)$`)
	word       = regexp.MustCompile(`^[A-Za-z]{1,15}$`)
	address    = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
	longRun    = regexp.MustCompile(`[A-Za-z0-9+/_=]{16,}`)
)

// random reports a long run of letters and digits, as in a key.
func random(s string) bool {
	return slices.ContainsFunc(longRun.FindAllString(s, -1), func(run string) bool {
		return strings.ContainsAny(run, "0123456789") && strings.ContainsAny(strings.ToLower(run), "abcdefghijklmnopqrstuvwxyz")
	})
}

// maskNeighbour decides on one value nobody declared. Nothing says it is a secret, and
// masking an ordinary word everywhere would spoil logs and break the reports a job
// writes, so a short one is masked only where it stands alone.
func maskNeighbour(m *Masker, name, v string) {
	named := secretName.MatchString(name) && !aboutSecret.MatchString(name)
	if address.MatchString(v) {
		u, err := url.Parse(v)
		if err != nil {
			m.Add(v)
			return
		}
		pass, _ := u.User.Password()
		if len(pass) >= 8 && !word.MatchString(pass) {
			m.Add(pass, url.QueryEscape(pass), url.PathEscape(pass))
		}
		hook := strings.Contains(strings.ToLower(name), "webhook") && len(u.Path) > 1
		if pass != "" || u.RawQuery != "" || hook || slices.ContainsFunc(strings.Split(u.Path, "/"), random) {
			m.Add(v)
		}
		return
	}
	switch {
	case plainValue.MatchString(v):
	case named && len(v) >= 8 && !word.MatchString(v):
		m.Add(v)
	case named:
		m.AddWord(v)
	case !strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "./") && random(v):
		m.Add(v)
	}
}

func (r *Resolver) dotenvPath(def config.Secret) string {
	file := def.File
	if file == "" {
		file = ".env"
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(r.Root, file)
	}
	return file
}

func readDotenv(path, key string) (string, error) {
	val, found := "", false
	err := EachDotenv(path, func(k, v string) bool {
		if k == key {
			val, found = v, true
		}
		return !found
	})
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("%s not found in %s", key, filepath.Base(path))
	}
	return val, nil
}

// EachDotenv calls do with each name and value in the file until it returns false.
func EachDotenv(path string, do func(k, v string) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20) // a certificate can be one very long line
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		if !do(strings.TrimSpace(k), v) {
			return nil
		}
	}
	return sc.Err()
}

// Masker redacts registered values and credential-shaped strings.
type Masker struct {
	mu     sync.RWMutex
	values []string
	words  []string // redacted only where they stand alone
}

// Mask is the replacement text.
const Mask = "***"

// patterns are well-known credential shapes, redacted even when probaci did not
// inject them (a test that prints a key it read from disk, for example).
var patterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:sk|rk|pk)-(?:proj-|ant-|live_|test_)?[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\b[rsp]k_(?:live|test)_[0-9A-Za-z]{16,}`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\bgl(?:pat|rt)-[A-Za-z0-9_.-]{20,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----`),
}

// needed is, for each of patterns and then of keptAround, the texts of which a match holds
// at least one. Looking for them is far quicker than the expression, and most output has none.
var needed = [][]string{
	{"sk-", "rk-", "pk-"},
	{"ghp_", "gho_", "ghu_", "ghs_", "ghr_"},
	{"github_pat_"},
	{"AKIA", "ASIA"},
	{"k_live_", "k_test_"},
	{"xox"},
	{"npm_"},
	{"AIza"},
	{"glpat-", "glrt-"},
	{"eyJ"},
	{"-----BEGIN "},
	{"authorization:"},
	{"bearer"},
	{"://"},
}

// candidates are the shapes that s may hold: the indexes of patterns, and after them those
// of keptAround.
func candidates(s string) []int {
	lower := strings.ToLower(s) // two of the shapes ignore the case
	var out []int
	for i, texts := range needed {
		if slices.ContainsFunc(texts, func(t string) bool {
			return strings.Contains(s, t) || i >= len(patterns) && strings.Contains(lower, t)
		}) {
			out = append(out, i)
		}
	}
	return out
}

// keptAround are shapes where only the middle is secret.
var keptAround = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)[A-Za-z0-9._~+/=-]{8,}()`),
	regexp.MustCompile(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{20,}()`),
	regexp.MustCompile(`(?i)(://[^:/\s"<>]+:)[^@\s"<>]{3,}(@)`),
}

// Add registers values to redact, with the forms they take inside XML and JSON
// reports, and each line of a multi-line value, since logs are masked by the line.
// Values shorter than 4 bytes are ignored: masking "a" would destroy the log
// without protecting anything.
func (m *Masker) Add(vals ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range vals {
		for _, part := range append([]string{v}, strings.Split(v, "\n")...) {
			part = strings.TrimSuffix(part, "\r")
			if len(part) < 4 {
				continue
			}
			for _, form := range []string{part, jsonText(part, true), jsonText(part, false), xmlText(part), html.EscapeString(part), xmlTextOnly.Replace(part)} {
				if !slices.Contains(m.values, form) {
					m.values = append(m.values, form)
				}
			}
		}
	}
	sort.Slice(m.values, func(i, j int) bool { return len(m.values[i]) > len(m.values[j]) })
}

// AddWord registers a value that is redacted only where no letter, digit or
// underscore touches it, and never as the name of an XML element.
func (m *Masker) AddWord(v string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(v) >= 4 && !slices.Contains(m.words, v) {
		m.words = append(m.words, v)
	}
}

// replaceWord redacts v in s where it stands alone.
func replaceWord(s, v string) string {
	inWord := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	var b strings.Builder
	last := 0
	for at := 0; ; {
		i := strings.Index(s[at:], v)
		if i < 0 {
			break
		}
		from, to := at+i, at+i+len(v)
		at = to
		joined := from > 0 && inWord(s[from-1]) && inWord(v[0]) || to < len(s) && inWord(s[to]) && inWord(v[len(v)-1])
		if joined || strings.HasSuffix(s[:from], "<") || strings.HasSuffix(s[:from], "</") {
			continue
		}
		b.WriteString(s[last:from] + Mask)
		last = to
	}
	return b.String() + s[last:]
}

// jsonText is v as it appears between the quotes of a JSON string. Go escapes
// &, < and > unless told not to; most other encoders leave them alone.
func jsonText(v string, escapeHTML bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	if enc.Encode(v) != nil {
		return v
	}
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(b.String(), "\n"), `"`), `"`)
}

// xmlText is v as Go's XML encoder writes it.
func xmlText(v string) string {
	var b bytes.Buffer
	if xml.EscapeText(&b, []byte(v)) != nil {
		return v
	}
	return b.String()
}

// xmlTextOnly escapes what XML requires in element text and leaves quotes alone,
// as many report writers do.
var xmlTextOnly = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Registered redacts only the values given to Add and AddWord. It is for a job's own output
// files, where text that merely looks like a credential may be real content.
func (m *Masker) Registered(s string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.values {
		s = strings.ReplaceAll(s, v, Mask)
	}
	for _, v := range m.words {
		s = replaceWord(s, v)
	}
	return s
}

// String redacts s.
func (m *Masker) String(s string) string {
	s = m.Registered(s)
	for _, i := range candidates(s) {
		if i < len(patterns) {
			s = patterns[i].ReplaceAllString(s, Mask)
		} else {
			s = keptAround[i-len(patterns)].ReplaceAllString(s, "${1}"+Mask+"${2}")
		}
	}
	return s
}

// Writer wraps w so every write is redacted. Lines are buffered so a secret split
// across two writes is still caught.
type Writer struct {
	m   *Masker
	w   interface{ Write([]byte) (int, error) }
	buf []byte
	key keyState
	mu  sync.Mutex
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY( BLOCK)?-----`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY( BLOCK)?-----`)
	keyRun   = regexp.MustCompile(`[A-Za-z0-9+/=]{40,}`)
	keyLast  = regexp.MustCompile(`^[A-Za-z0-9+/=]+\W*$`)
	keyShort = regexp.MustCompile(`[A-Za-z0-9+/=]{24,}\W*$`)
	keyWord  = regexp.MustCompile(`[A-Za-z0-9+/=]{16,}`)
	keyField = regexp.MustCompile(`\b(?:Proc-Type|DEK-Info|Version|Comment|Hash|Charset|MessageID): `)
)

// keyState follows a private key that is printed line by line, with or without
// something before each line (a line number, a time, the name of a file) and with or
// without other lines between.
type keyState struct {
	open   bool
	others int // lines without a part of the key since the last one with
	at     int // where the key's text starts in a line; -1 until there was one
	last   string
	lastAt int // the last short line that may be a part, and where it started
}

// maxOthers is how many of those end the search for the rest of the key.
const maxOthers = 8

// hides reports whether a line, without colours, holds part of a private key.
func (k *keyState) hides(text string) bool {
	if begin := keyBegin.FindStringIndex(text); begin != nil {
		*k = keyState{open: !keyEnd.MatchString(text), at: -1}
		return k.open && looksEncoded(text[begin[1]:])
	}
	if !k.open {
		return false
	}
	if keyEnd.MatchString(text) {
		k.open = false
		return true
	}
	after := k.at >= 0 && k.others == 0 // the last line of a key is shorter
	switch run := keyRun.FindStringIndex(text); {
	case run != nil && !pathLike(text[run[0]:run[1]]):
		k.at, k.others = run[0], 0
		return true
	case keyField.MatchString(text):
		k.others = 0
		return true
	case k.follows(text):
		return true
	case run != nil || looksEncoded(text):
		// Perhaps a short line of the key, perhaps a path or a test's name. It is hidden,
		// but it does not keep the search going, or one stray header could hide a whole log.
		k.others++
		k.open = k.others < maxOthers
		return true
	case after && len(text) > k.at && keyLast.MatchString(text[k.at:]):
		k.others++
		return true
	case strings.TrimSpace(text) != "":
		k.others++
		k.open = k.others < maxOthers
	}
	return false
}

// follows reports whether text ends in what may be a short line of the key: letters of
// both cases, with or without a digit. A second one at the same place and as long, but
// not the same, is taken for the key's and keeps the search going.
func (k *keyState) follows(text string) bool {
	at := keyShort.FindStringIndex(text)
	if at == nil {
		return false
	}
	part := text[at[0]:]
	if strings.ToLower(part) == part || strings.ToUpper(part) == part {
		return false
	}
	if at[0] == k.lastAt && len(part) == len(k.last) && part != k.last && !pathLike(part) {
		k.at, k.others = at[0], 0
	} else {
		k.others++
		k.open = k.others < maxOthers
	}
	k.last, k.lastAt = part, at[0]
	return true
}

// pathLike reports whether s has far more slashes than base64, where one character in
// 64 is one.
func pathLike(s string) bool { return strings.Count(s, "/")*12 > len(s) }

// looksEncoded reports whether s holds base64. A long name has no digit or no capital.
func looksEncoded(s string) bool {
	return slices.ContainsFunc(keyWord.FindAllString(s, -1), func(w string) bool {
		return len(w) >= 40 || strings.ContainsAny(w, "0123456789") && strings.ToLower(w) != w && strings.ToUpper(w) != w
	})
}

// line masks one line. A terminal escape inside a secret hides it from String, and
// whoever shows the log without escapes joins it again, so such a line is written
// without them.
func (w *Writer) line(s string) string {
	s = w.m.String(s)
	plain := report.Plain(s)
	if plain != s {
		if again := w.m.String(plain); again != plain {
			s = again
		}
	}
	if w.key.hides(strings.TrimRight(plain, "\r\n")) {
		return Mask + s[len(strings.TrimRight(s, "\r\n")):]
	}
	return s
}

// NewWriter returns a masking writer.
func (m *Masker) NewWriter(w interface{ Write([]byte) (int, error) }) *Writer {
	return &Writer{m: m, w: w}
}

func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		if _, err := w.w.Write([]byte(w.line(string(w.buf[:i+1])))); err != nil {
			return 0, err
		}
		w.buf = w.buf[i+1:]
	}
	if keep := w.m.longest(); len(w.buf) > max(maxPiece, 2*keep) {
		cut := w.m.cut(string(w.buf), len(w.buf)-keep)
		if _, err := w.w.Write([]byte(w.line(string(w.buf[:cut])))); err != nil {
			return 0, err
		}
		w.buf = append([]byte(nil), w.buf[cut:]...)
	}
	return len(p), nil
}

// maxPiece is how much of a line without an end is held before a part is written.
const maxPiece = 64 << 10

// longest is how much of such a line must stay back, so that no secret is written
// before all of it was seen: the longest one registered, and room for any shape.
func (m *Masker) longest() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 4 << 10
	for _, v := range slices.Concat(m.values, m.words) {
		n = max(n, len(v))
	}
	return n
}

// cut moves at back to where the secret that lies across it begins, so both pieces of
// s can be masked on their own. A secret that fills all of s is not divided.
func (m *Masker) cut(s string, at int) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	shapes := candidates(s)
	for moved := true; moved && at > 0; {
		moved = false
		across := func(from, to int) {
			if from < at && at < to {
				at, moved = from, true
			}
		}
		for _, v := range slices.Concat(m.values, m.words) {
			from := max(0, at-len(v)+1)
			if i := strings.Index(s[from:min(len(s), at+len(v)-1)], v); i >= 0 {
				across(from+i, from+i+len(v))
			}
		}
		for _, i := range shapes {
			for _, hit := range slices.Concat(patterns, keptAround)[i].FindAllStringIndex(s, -1) {
				across(hit[0], hit[1])
			}
		}
	}
	if at <= 0 {
		return len(s)
	}
	return at
}

// Flush writes any partial line.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.w.Write([]byte(w.line(string(w.buf))))
	w.buf = nil
	return err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
