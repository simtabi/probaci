package secrets_test

import (
	"crypto/rand"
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
	if err := r.MaskBeside(m, []string{"DECLARED"}); err != nil {
		t.Fatal(err)
	}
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
	none := &secrets.Masker{}
	if err := r.MaskBeside(none, []string{"ELSEWHERE"}); err != nil || none.String(other) != other {
		t.Errorf("no dotenv file is used, but its values are masked (%v)", err)
	}
}

// letters is a random word, digits a random number that does not start with 0.
func letters(n int) string { return pick("abcdefghijklmnopqrstuvwxyz", n) }
func digits(n int) string  { return pick("123456789", n) }

func pick(from string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = from[int(b[i])%len(from)]
	}
	return string(b)
}

// beside masks text with everything but DECLARED in a dotenv file.
func beside(t *testing.T, dotenv, text string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("DECLARED=x\n"+dotenv+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &secrets.Masker{}
	r := &secrets.Resolver{Root: dir, Defs: map[string]config.Secret{"DECLARED": {From: "dotenv"}}}
	if err := r.MaskBeside(m, []string{"DECLARED"}); err != nil {
		t.Fatal(err)
	}
	return m.Registered(text)
}

func TestNeighboursThatAreCredentials(t *testing.T) {
	v, letters, weak, pin := gen("", 12), letters(20), letters(6), digits(6)
	for line, shown := range map[string]string{
		"A_KEY=" + v + " # rotated in May":                                v,
		"A_SECRET=\"" + v + "\" # a note":                                 v,
		"A_SECRET='" + v + "' # a note":                                   v,
		"SLACK_URL=https://hooks.example.test/services/T0/B0/" + v:        "https://hooks.example.test/services/T0/B0/" + v,
		"CHAT_WEBHOOK=https://chat.example.test/hook/" + letters:          "https://chat.example.test/hook/" + letters,
		"MYSQL_PWD=" + letters:                                            letters,
		"REDIS=redis://:" + v + "@cache:6379/0":                           v,
		"DB_PWD=" + weak:                                                  weak,
		"AUTH=" + weak + "x":                                              weak + "x",
		"PIN=" + pin:                                                      pin,
		"CERT_B64=" + strings.Repeat("A", 90_000) + "\nAFTER_SECRET=" + v: v,
	} {
		if out := beside(t, line, "got "+shown+", done"); strings.Contains(out, shown) {
			t.Errorf("%.60s: %s", line, out)
		}
	}
}

// Nobody declared these. Masking them would hide nothing and break what a job writes.
func TestNeighboursThatAreOrdinary(t *testing.T) {
	weak := letters(6)
	text := `<` + weak + `suites><testsuite name="la` + weak + `"><` + weak + `>north true 3600 604800 us-east-1 shop2 session acme</` + weak + `></testsuite></` + weak + `suites> {"con` + weak + `": true, "ttl": 3600}`
	for _, line := range []string{"TEST_USER_PASSWORD=" + weak, "BYPASS=true", "TOKEN_TTL=3600", "SECRET_TTL=604800", "USE_TOKEN=true", "COMPASS=north", "REGION=us-east-1", "NAME=shop2", "AUTH_DRIVER=session", "TOKEN_ISSUER=acme", "DATABASE_URL=postgres://" + weak + ":" + weak + "@db/" + weak} {
		if out := beside(t, line, text); out != text {
			t.Errorf("%s: %s", line, out)
		}
	}
}

func TestAFileThatCannotBeMaskedIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("DECLARED=x\nBIG="+strings.Repeat("A", 17<<20)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &secrets.Resolver{Root: dir, Defs: map[string]config.Secret{"DECLARED": {From: "dotenv"}}}
	if err := r.MaskBeside(&secrets.Masker{}, []string{"DECLARED"}); err == nil || !strings.Contains(err.Error(), ".env") {
		t.Errorf("%v", err)
	}
}
