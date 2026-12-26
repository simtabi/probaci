package src_test

import (
	"os"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/fleet"
)

// The tools image and the images of VMs give a job the same tools. Each has the versions
// and checksums where it needs them, so this keeps the two from drifting apart.
func TestBothKindsOfImagesHaveTheSameTools(t *testing.T) {
	raw, err := os.ReadFile("../image/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range (fleet.Choice{}).Items("linux", "arm64") {
		if it.Kind != "tool" {
			continue
		}
		seen++
		for _, want := range []string{strings.ToUpper(it.ID) + "=" + it.Version, it.Files["linux-arm64"].SHA256, it.Files["linux-x64"].SHA256} {
			if want == "" || !strings.Contains(string(raw), want) {
				t.Errorf("image/Dockerfile does not have %s", want)
			}
		}
	}
	if seen != 7 {
		t.Errorf("%d tools compared", seen)
	}
}
