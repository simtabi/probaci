package secrets_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// A job that reads a dotenv file for one value can print the others too.
func TestTheRestOfADotenvFileIsMasked(t *testing.T) {
	dir := t.TempDir()
	declared, other, weak, dsn := gen("", 8), gen("", 8), "lemon", "postgres://app:"+gen("", 6)+"@db/app"
	text := "DECLARED=" + declared + "\n# a comment\nOTHER='" + other + "'\nMAIL_PASSWORD=" + weak + "\nDATABASE_URL=" + dsn +
		"\nAPP_ENV=production\nAPP_NAME=\"Lemon Shop\"\nAPP_URL=http://localhost:8080/app\nPORT=54320\nDEBUG=true\nHOST=db.example.org\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &secrets.Resolver{Root: dir, Defs: map[string]config.Secret{"DECLARED": {From: "dotenv"}, "ELSEWHERE": {From: "env"}}}
	m := &secrets.Masker{}
	m.Add(r.Beside([]string{"DECLARED"})...)
	for name, v := range map[string]string{"other": other, "named a password": weak, "address with a password": dsn} {
		if out := m.String("x " + v + " y"); strings.Contains(out, v) {
			t.Errorf("%s is shown: %s", name, out)
		}
	}
	// Masking these would make a log unreadable and hides nothing.
	for _, v := range []string{"production", "Lemon Shop", "http://localhost:8080/app", "54320", "true", "db.example.org"} {
		if out := m.String(v); out != v {
			t.Errorf("%s became %s", v, out)
		}
	}
	if got := r.Beside([]string{"ELSEWHERE"}); len(got) != 0 {
		t.Errorf("no dotenv file is used, but %d values are masked", len(got))
	}
}
