package secrets

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Finding is a suspected committed secret.
type Finding struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Rule string `json:"rule"`
}

type rule struct {
	id string
	re *regexp.Regexp
}

// Built-in rules for the secret-scan builtin. This scanner exists so the
// pre-commit tier works with no external tool; when gitleaks is installed,
// `local-ci run` also runs it (see runner/builtins.go) and both must pass.
var scanRules = []rule{
	{"aws-access-key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"github-token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{60,}`)},
	{"openai-key", regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{32,}`)},
	{"anthropic-key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{32,}`)},
	{"slack-token", regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{20,}`)},
	{"stripe-live-key", regexp.MustCompile(`\b[rs]k_live_[0-9A-Za-z]{20,}`)},
	{"google-api-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"npm-token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"private-key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA |PGP )?PRIVATE KEY(?: BLOCK)?-----`)},
	{"url-credentials", regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^:/\s"'@]{1,64}:[^@\s"'/]{8,}@[a-z0-9.-]+`)},
}

// allowMarker on the line above (or the same line) exempts a deliberate fixture.
const allowMarker = "local-ci:allow-secret"

// Scan checks files (relative to root). Binary and large files are skipped.
func Scan(root string, files []string) ([]Finding, int) {
	var out []Finding
	scanned := 0
	for _, f := range files {
		if skipFile(f) {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(f))
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Size() > 1<<20 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			continue
		}
		scanned++
		sc := bufio.NewScanner(bytes.NewReader(b))
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		n, prevAllow := 0, false
		for sc.Scan() {
			n++
			line := sc.Text()
			allow := strings.Contains(line, allowMarker)
			if !allow && !prevAllow {
				for _, r := range scanRules {
					if hasSecret(r.re, line) {
						out = append(out, Finding{File: f, Line: n, Rule: r.id})
						break
					}
				}
			}
			prevAllow = allow
		}
	}
	return out, scanned
}

func skipFile(f string) bool {
	base := filepath.Base(f)
	if strings.HasSuffix(base, ".lock") || base == "package-lock.json" || base == "go.sum" || base == "pnpm-lock.yaml" || base == "yarn.lock" {
		return true
	}
	return strings.HasPrefix(f, ".local-ci/runs/")
}

// hasSecret judges each matched value, not the line: a real key often sits next to
// a word like "example".
func hasSecret(re *regexp.Regexp, line string) bool {
	for _, m := range re.FindAllString(line, -1) {
		if !placeholder(m) {
			return true
		}
	}
	return false
}

// placeholder skips obvious examples like sk-XXXXXXXX or user:password@example.com.
func placeholder(value string) bool {
	l := strings.ToLower(value)
	return strings.Contains(l, "xxxxxxxx") || strings.Contains(l, "your-") || strings.Contains(l, "<redacted>") || strings.Contains(l, "example") || strings.Contains(l, "${")
}
