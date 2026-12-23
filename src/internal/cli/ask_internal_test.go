package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/exitcode"
)

func TestQuestionsKeepWhatAnEmptyLineMeans(t *testing.T) {
	a, b, c, d := true, false, true, false
	qs := []question{{"a", &a}, {"b", &b}, {"c", &c}, {"d", &d}}
	if err := ask(strings.NewReader("\nmaybe\nY\nno\nyes"), io.Discard, qs); err != nil || !a || !b || c || !d {
		t.Errorf("%v %v %v %v, %v", a, b, c, d, err)
	}
	if err := ask(strings.NewReader("y\n"), io.Discard, qs); exitcode.Of(err) != exitcode.Cancelled {
		t.Errorf("the input ended early: %v", err)
	}
}

func TestEnvExampleKeepsWhatIsThere(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ".env.example")
	if err := os.WriteFile(p, []byte("APP_NAME=shop"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		if changed, err := ensureEnvExample(root); err != nil || changed != want {
			t.Errorf("time %d: %v %v", i+1, changed, err)
		}
	}
	b, _ := os.ReadFile(p)
	text := string(b)
	if !strings.HasPrefix(text, "APP_NAME=shop\n\n"+envExampleHead) || strings.Count(text, envExampleHead) != 1 {
		t.Errorf("%s", text)
	}
	for _, l := range strings.Split(strings.TrimSpace(text), "\n")[2:] {
		if !strings.HasPrefix(l, "#") {
			t.Errorf("a line that sets something: %q", l)
		}
	}
}
