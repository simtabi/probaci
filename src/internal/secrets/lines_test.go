package secrets_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func written(t *testing.T, m *secrets.Masker, text string) string {
	t.Helper()
	var out bytes.Buffer
	w := m.NewWriter(&out)
	for _, b := range []byte(text) { // any split into writes gives the same text
		if _, err := w.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAWrittenLogHidesSecretsAnEscapeSplits(t *testing.T) {
	secret := gen("", 12)
	var m secrets.Masker
	m.Add(secret)
	got := written(t, &m, "a "+secret[:5]+"\x1b[1m"+secret[5:]+" b\n\x1b[31mred\x1b[0m\nlast "+secret[:5]+"\x1b[1m"+secret[5:])
	if strings.Contains(report.Plain(got), secret) || strings.Count(got, secrets.Mask) != 2 {
		t.Errorf("a reader without colours sees the secret: %q", got)
	}
	if !strings.Contains(got, "\x1b[31mred\x1b[0m\n") {
		t.Errorf("a line without a secret lost its colours: %q", got)
	}
}

func TestAPrivateKeyIsMaskedLineByLine(t *testing.T) {
	raw := make([]byte, 96)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	body := base64.StdEncoding.EncodeToString(raw)
	text := "before\n-----BEGIN " + "PRIVATE KEY-----\n" + body[:64] + "\r\n" + body[64:] + "\n-----END " + "PRIVATE KEY-----\nafter\n"
	got := written(t, &secrets.Masker{}, text)
	if strings.Contains(got, body[:64]) || strings.Contains(got, body[64:]) {
		t.Errorf("the key shows: %s", got)
	}
	if !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "\nafter\n") || strings.Count(got, "\n") != strings.Count(text, "\n") {
		t.Errorf("other lines changed: %q", got)
	}
	// A key cut short does not take the rest of the log with it.
	if got := written(t, &secrets.Masker{}, "-----BEGIN "+"PRIVATE KEY-----\n"+body[:64]+"\nstep 2 of 3\nword\n"); !strings.HasSuffix(got, "step 2 of 3\nword\n") {
		t.Errorf("the rest of the log is gone: %q", got)
	}
}

func TestScanReadsLockFilesAndLongFilesAndNamesWhatItDidNot(t *testing.T) {
	t.Parallel()
	key := "AKIA" + strings.ToUpper(gen("", 8))
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{
		"yarn.lock":         "x\n" + key + "\n",
		"package-lock.json": key,
		"big.txt":           strings.Repeat("line\n", 300_000) + key + "\n",
		"long.txt":          strings.Repeat("x", 2<<20) + "\n" + key + "\n",
		"data.bin":          "\x00" + key,
	})
	found, scanned, unread := secrets.Scan(dir, []string{"yarn.lock", "package-lock.json", "big.txt", "long.txt", "data.bin", "gone.txt"})
	if scanned != 4 || len(found) != 4 {
		t.Errorf("scanned %d, found %+v", scanned, found)
	}
	if strings.Join(unread, " ") != "data.bin gone.txt" {
		t.Errorf("not read: %v", unread)
	}
}

func TestAPrivateKeyIsMaskedWhateverIsPrintedBeforeItsLines(t *testing.T) {
	raw := make([]byte, 108)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	b := base64.StdEncoding.EncodeToString(raw)
	key := []string{"-----BEGIN " + "RSA PRIVATE KEY-----", "Proc-Type: 4,ENCRYPTED", "", b[:64], b[64:128], b[128:], "-----END " + "RSA PRIVATE KEY-----"}
	for name, prefix := range map[string]func(int) string{
		"none":    func(int) string { return "" },
		"diff":    func(int) string { return "-" },
		"number":  func(i int) string { return fmt.Sprintf("%6d\t", i) },
		"file":    func(int) string { return "key.pem:" },
		"compose": func(int) string { return "app-1  | " },
		"time":    func(i int) string { return fmt.Sprintf("2026-12-22T10:00:0%d.000Z ", i) },
		"quote":   func(int) string { return `> "` },
	} {
		text := ""
		for i, l := range key {
			text += prefix(i) + l + "\n"
		}
		got := written(t, &secrets.Masker{}, text+"after\n")
		if strings.Contains(got, b[:64]) || strings.Contains(got, b[64:128]) || strings.Contains(got, b[128:]) || !strings.HasSuffix(got, "\nafter\n") {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestTextThatNamesAKeyHidesNothing(t *testing.T) {
	text := "want a file that starts with -----BEGIN " + "RSA PRIVATE KEY-----\nFAILED\nError: tls_test.go:14 got nil\npanic: nil\n"
	if got := written(t, &secrets.Masker{}, text); got != text {
		t.Errorf("the reason of the failure is gone: %q", got)
	}
}

func TestAPrivateKeyIsMaskedHoweverItIsBroken(t *testing.T) {
	raw := make([]byte, 144)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	b := base64.StdEncoding.EncodeToString(raw)
	begin, end := "-----BEGIN "+"PRIVATE KEY-----", "-----END "+"PRIVATE KEY-----"
	wrap := func(n int, sep string) string {
		var parts []string
		for i := 0; i < len(b); i += n {
			parts = append(parts, b[i:min(i+n, len(b))])
		}
		return strings.Join(parts, sep)
	}
	for name, text := range map[string]string{
		"empty lines between":     begin + "\n" + wrap(64, "\n\n") + "\n" + end,
		"narrow":                  begin + "\n" + wrap(32, "\n") + "\n" + end,
		"other output between":    begin + "\n" + wrap(64, "\nserver: ready\n") + "\n" + end,
		"a list of strings":       "\"" + begin + "\",\n\"" + wrap(64, "\",\n\"") + "\",\n\"" + end + "\"",
		"one line, cut":           "got " + begin + b,
		"escaped, cut":            `{"key": "` + begin + `\n` + wrap(64, `\n`),
		"one line, a PGP block":   strings.Replace(begin, "KEY", "KEY BLOCK", 1) + " " + wrap(64, " ") + " " + strings.Replace(end, "KEY", "KEY BLOCK", 1),
		"begin and the first one": begin + " " + wrap(64, "\n") + "\n" + end,
	} {
		got := written(t, &secrets.Masker{}, text+"\nafter\n")
		for i := 0; i+20 <= len(b); i++ {
			if strings.Contains(got, b[i:i+20]) {
				t.Errorf("%s: part of the key shows: %s", name, got)
				break
			}
		}
		if !strings.HasSuffix(got, "\nafter\n") {
			t.Errorf("%s: the line after it is gone: %s", name, got)
		}
	}
}

// A header without its key, as in a test's name, must not hide the log behind it.
func TestAStrayKeyHeaderDoesNotHideTheRestOfTheLog(t *testing.T) {
	for _, line := range []string{"/Users/dev/Projects/app2/src/Main:12: undefined: x", "/Users/dev1/Projects/opensource/packages/application/src/Main:12: undefined: x", "--- FAIL: TestReadsOAuth2TokensFromDisk"} {
		got := written(t, &secrets.Masker{}, "--- RUN rejects -----BEGIN "+"PRIVATE KEY-----\n"+strings.Repeat(line+"\n", 30))
		if n := strings.Count(got, line); n < 22 {
			t.Errorf("%d of 30 lines left: %s", n, line)
		}
	}
}

// Keys printed in short lines. One line in 200 has no digit, and a real key has far more
// lines than the search for its rest goes on for.
func TestAPrivateKeyInShortLinesIsMaskedToItsEnd(t *testing.T) {
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	for _, width := range []int{32, 48} {
		var lines []string
		for i := range 40 {
			raw := make([]byte, width)
			if _, err := rand.Read(raw); err != nil {
				t.Fatal(err)
			}
			for n := range raw {
				raw[n] = letters[int(raw[n])%len(letters)]
			}
			if i%2 == 0 {
				raw[3] = '7'
			}
			raw[0], raw[1] = 'a', 'B'
			if i == 1 { // as many slashes as a path has, and no digit
				raw[5], raw[9], raw[13], raw[20], raw[25] = '/', '/', '/', '/', '/'
			}
			lines = append(lines, string(raw))
		}
		for _, prefix := range []string{"", "app-1  | ", `"`} {
			text := prefix + "-----BEGIN " + "PRIVATE KEY-----\n" + prefix + strings.Join(lines, "\n"+prefix) + "\n" + prefix + "dGhl\n"
			got := written(t, &secrets.Masker{}, text+"after\n")
			for i, l := range lines {
				if strings.Contains(got, l) {
					t.Errorf("width %d after %q: line %d shows", width, prefix, i)
					break
				}
			}
			if strings.Contains(got, "dGhl") || !strings.HasSuffix(got, "\nafter\n") {
				t.Errorf("width %d after %q: the end is %q", width, prefix, got[len(got)-30:])
			}
		}
	}
}
