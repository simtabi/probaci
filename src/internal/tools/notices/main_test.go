package main

import (
	"os"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/notices"
)

// The binary and the archives ship this file, so it must cover what is linked now.
func TestNoticesCoverWhatIsLinked(t *testing.T) {
	t.Parallel()
	text, names, err := collect("../../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < 25 {
		t.Fatalf("only %d parts were found, so this proves little: %q", len(names), names)
	}
	if text != notices.Text {
		t.Error("the notices are out of date; run make notices")
	}
	for _, n := range append(names, "github.com/spf13/cobra", "golang.org/x/sys", "Web UI: tabler") {
		if !strings.Contains(notices.Text, "\n"+n) {
			t.Errorf("%s has no notice", n)
		}
	}
	cfg, err := os.ReadFile("../../../.goreleaser.yaml")
	if err != nil || !strings.Contains(string(cfg), "- src: src/"+target+"\n") {
		t.Errorf("the release archives leave the notices out (%v)", err)
	}
}
