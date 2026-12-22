package secrets_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// gen returns a fresh random value per call: test credentials are never literals.
func gen(prefix string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func TestMaskerRedactsValuesAndShapes(t *testing.T) {
	m := &secrets.Masker{}
	injected := gen("", 12)
	m.Add(injected, "abc") // too short to mask
	gh := gen("ghp_", 18)  // 36 hex chars
	line := "value=" + injected + " token " + gh + " url https://user:" + gen("", 6) + "@db.example abc"
	out := m.String(line)
	if strings.Contains(out, injected) || strings.Contains(out, gh) || strings.Contains(out, "user:"+line[strings.Index(line, "user:")+5:strings.Index(line, "@db")]) {
		t.Fatalf("not masked: %s", out)
	}
	if !strings.HasSuffix(out, " abc") {
		t.Fatalf("short values must not be masked: %s", out)
	}
}

func TestWriterCatchesSplitSecret(t *testing.T) {
	m := &secrets.Masker{}
	s := gen("", 16)
	m.Add(s)
	var buf bytes.Buffer
	w := m.NewWriter(&buf)
	_, _ = w.Write([]byte("x=" + s[:10]))
	_, _ = w.Write([]byte(s[10:] + "\nnext"))
	_ = w.Flush()
	if strings.Contains(buf.String(), s) || !strings.Contains(buf.String(), "x=***") {
		t.Fatalf("split secret leaked: %q", buf.String())
	}
}

func TestResolver(t *testing.T) {
	dir := t.TempDir()
	dot := gen("", 8)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("# c\nexport FROM_DOTENV=\""+dot+"\"\n"), 0o600)
	envVal := gen("", 8)
	t.Setenv("LCI_TEST_SECRET", envVal)
	var calls []string
	r := &secrets.Resolver{Root: dir, Defs: map[string]config.Secret{
		"A": {From: "env", Ref: "LCI_TEST_SECRET"},
		"B": {From: "dotenv", Ref: "FROM_DOTENV"},
		"C": {From: "1password", Ref: "op://vault/item/field"},
		"D": {From: "keychain", Ref: "svc"},
		"E": {From: "sops", Ref: "key", File: "s.enc.yaml"},
	}, Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return []byte("v-" + name + "\n"), nil
	}}
	got, err := r.Resolve([]string{"A", "B", "C", "D", "E"})
	if err != nil {
		t.Fatal(err)
	}
	if got["A"] != envVal || got["B"] != dot || got["C"] != "v-op" || got["D"] != "v-security" || got["E"] != "v-sops" {
		t.Fatalf("got %v", got)
	}
	want := []string{"op read op://vault/item/field", "security find-generic-password -s svc -w", `sops --decrypt --extract ["key"] ` + filepath.Join(dir, "s.enc.yaml")}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Fatalf("provider argv:\n%v\nwant\n%v", calls, want)
	}
	if _, err := r.Resolve([]string{"NOPE"}); err == nil {
		t.Fatal("undeclared secret must fail")
	}
	r.Exec = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("locked") }
	if _, err := r.Resolve([]string{"C"}); err == nil {
		t.Fatal("provider failure must surface")
	}
}

func TestScan(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"leak.env":    "AWS_KEY=AKIA" + strings.ToUpper(gen("", 8)) + "\n",
		"ok.txt":      "nothing to see\n",
		"allowed.txt": "# local-ci:allow-secret\nAKIA" + strings.ToUpper(gen("", 8)) + "\n",
		"example.md":  "key: sk-XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX\n",
		"pk.pem":      "-----BEGIN " + "PRIVATE KEY-----\nabc\n",
	}
	var names []string
	for n, c := range files {
		_ = os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644)
		names = append(names, n)
	}
	found, scanned, _ := secrets.Scan(dir, names)
	if scanned != len(files) {
		t.Fatalf("scanned %d of %d", scanned, len(files))
	}
	rules := map[string]string{}
	for _, f := range found {
		rules[f.File] = f.Rule
	}
	if rules["leak.env"] != "aws-access-key" || rules["pk.pem"] != "private-key" || len(found) != 2 {
		t.Fatalf("got %+v", found)
	}
}
