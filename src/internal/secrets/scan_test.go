package secrets_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/secrets"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestScanJudgesTheValueNotTheLine(t *testing.T) {
	key := "AKIA" + strings.ToUpper(gen("", 8))
	pass := gen("", 12)
	files := map[string]string{
		"host.txt":        "curl https://api.example.com -H 'X-Key: " + key + "'\n",
		"variable.txt":    "KEY=" + key + " OUT=${HOME}\n",
		"your.txt":        "# your-app: " + key + "\n",
		"second.txt":      "AKIA" + "XXXXXXXXXXXXXXXX " + key + "\n",
		"ok-example.txt":  "AKIA" + "IOSFODNN7EXAMPLE\n",
		"ok-sk.txt":       "key: sk-" + "your-key-goes-here-your-key-goes-here\n",
		"ok-url.txt":      "postgres://app:" + "${DB_PASSWORD}@db.internal/app\n",
		"ok-url-host.txt": "https://app:" + pass + "@example.com/x\n",
	}
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	found, scanned, _ := secrets.Scan(dir, names)
	if scanned != len(files) {
		t.Fatalf("scanned %d of %d", scanned, len(files))
	}
	got := map[string]bool{}
	for _, f := range found {
		got[f.File] = true
	}
	for n := range files {
		if want := !strings.HasPrefix(n, "ok-"); got[n] != want {
			t.Errorf("%s: reported %v, want %v", n, got[n], want)
		}
	}
}
