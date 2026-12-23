package guides

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheGuidesAreTheDocumentation(t *testing.T) {
	n := 0
	for _, dir := range []string{"", "tools"} {
		published, err := filepath.Glob(filepath.Join("..", "..", "..", "docs", dir, "*.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range published {
			topic := filepath.Base(p[:len(p)-len(".md")])
			want, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if got, ok := Read(topic); !ok || got != string(want) {
				t.Errorf("%s differs from its copy; run `make guides`", p)
			}
			n++
		}
	}
	if n < 15 || n != len(Topics()) {
		t.Errorf("%d files in docs/, %d guides", n, len(Topics()))
	}
	if _, ok := Read("no-such-guide"); ok {
		t.Error("a guide that is not there was found")
	}
	if Title("sandbox") == "" {
		t.Error("no title")
	}
}
