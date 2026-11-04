// Package secrets resolves secrets for the one job that declares them, and masks
// them (and anything shaped like a credential) in every byte local-ci writes.
package secrets

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/simtabi/local-ci/src/internal/config"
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
			file := def.File
			if file == "" {
				file = ".env"
			}
			if !filepath.IsAbs(file) {
				file = filepath.Join(r.Root, file)
			}
			v, err := readDotenv(file, ref)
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

func readDotenv(path, key string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = v[1 : len(v)-1]
		}
		return v, nil
	}
	return "", fmt.Errorf("%s not found in %s", key, filepath.Base(path))
}

// Masker redacts registered values and credential-shaped strings.
type Masker struct {
	mu     sync.RWMutex
	values []string
}

// Mask is the replacement text.
const Mask = "***"

// patterns are well-known credential shapes, redacted even when local-ci did not
// inject them (a test that prints a key it read from disk, for example).
var patterns = []*regexp.Regexp{
	regexp.MustCompile(`\b(?:sk|rk|pk)-(?:proj-|ant-|live_|test_)?[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)(://[^:/\s]+:)[^@\s]{3,}(@)`),
}

// Add registers values to redact. Values shorter than 4 bytes are ignored: masking
// "a" would destroy the log without protecting anything.
func (m *Masker) Add(vals ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range vals {
		if len(v) >= 4 {
			m.values = append(m.values, v)
		}
	}
	sort.Slice(m.values, func(i, j int) bool { return len(m.values[i]) > len(m.values[j]) })
}

// String redacts s.
func (m *Masker) String(s string) string {
	m.mu.RLock()
	for _, v := range m.values {
		s = strings.ReplaceAll(s, v, Mask)
	}
	m.mu.RUnlock()
	for i, p := range patterns {
		switch i {
		case 8:
			s = p.ReplaceAllString(s, "${1}"+Mask)
		case 9:
			s = p.ReplaceAllString(s, "${1}"+Mask+"${2}")
		default:
			s = p.ReplaceAllString(s, Mask)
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
	mu  sync.Mutex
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
		if _, err := w.w.Write([]byte(w.m.String(string(w.buf[:i+1])))); err != nil {
			return 0, err
		}
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 64<<10 {
		_, err := w.w.Write([]byte(w.m.String(string(w.buf))))
		w.buf = w.buf[:0]
		if err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush writes any partial line.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) == 0 {
		return nil
	}
	_, err := w.w.Write([]byte(w.m.String(string(w.buf))))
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
