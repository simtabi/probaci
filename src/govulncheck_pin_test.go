package src_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// govulncheck's version is pinned in two places and they must agree:
//
//   - src/go.mod names it as a `tool` dependency with a version, which is what
//     puts x/vuln in go.sum and therefore in setup-go's module cache. That is
//     the whole reason the vulncheck job no longer fetches it through the
//     egress proxy, where reaching sum.golang.org failed intermittently and
//     took the pipeline red with it.
//   - .local-ci.yml runs `go run golang.org/x/vuln/cmd/govulncheck@<version>`.
//     That command is kept byte-identical on purpose: the config-weakened
//     guardrail flags ANY change to a job's command, with no approval path, so
//     editing it would fail every run until the change reached main.
//
// Two pins are parallel metadata, and parallel metadata drifts. If the YAML
// asks for a version the module cache was not warmed with, the job silently
// goes back to fetching -- the exact flakiness this arrangement removes, and it
// would look like a network fault rather than a stale pin. This test is the
// reason the duplication is safe to keep.
func TestGovulncheckVersionAgreesBetweenGoModAndLocalCIConfig(t *testing.T) {
	const module = "golang.org/x/vuln"

	goMod := readOrFail(t, "go.mod")
	// `tool golang.org/x/vuln/cmd/govulncheck` carries no version itself; the
	// version lives on the require line for the module.
	reqRe := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(module) + `\s+(v[0-9][^\s]*)`)
	req := reqRe.FindStringSubmatch(goMod)
	if req == nil {
		t.Fatalf("go.mod has no %s requirement; the tool dependency is what warms the module cache", module)
	}
	modVersion := req[1]

	if !strings.Contains(goMod, "tool "+module+"/cmd/govulncheck") {
		t.Errorf("go.mod no longer declares %s/cmd/govulncheck as a tool; without it x/vuln drops out of go.sum, the cache stops being warmed, and the vulncheck job silently fetches through the egress proxy again", module)
	}

	cfg := readOrFail(t, "../.local-ci.yml")
	ymlRe := regexp.MustCompile(regexp.QuoteMeta(module+"/cmd/govulncheck@") + `(v[0-9][^\s]*)`)
	yml := ymlRe.FindStringSubmatch(cfg)
	if yml == nil {
		t.Fatalf(".local-ci.yml does not run %s/cmd/govulncheck@<version>; if the command changed, this test and the comment above it need changing with it", module)
	}
	ymlVersion := yml[1]

	if modVersion != ymlVersion {
		t.Errorf("govulncheck pinned at %s in go.mod but %s in .local-ci.yml; the cache is warmed for one version and the job asks for the other, so it will fetch through the egress proxy", modVersion, ymlVersion)
	}
}

func readOrFail(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		// Read failures must not pass as "nothing to check": this test exists
		// to compare two files, so not reading one is a failure of the test.
		t.Fatalf("%s must be readable for this check: %v", path, err)
	}
	if len(b) == 0 {
		t.Fatalf("%s is empty; this check would compare nothing", path)
	}
	return string(b)
}
