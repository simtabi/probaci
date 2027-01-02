package config_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/testutil"
)

func TestGenerateValidatesForEveryFixture(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(testutil.Fixtures(t))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		n++
		t.Run(e.Name(), func(t *testing.T) {
			res, err := detect.Run(filepath.Join(testutil.Fixtures(t), e.Name()), detect.Options{})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := config.Marshal(config.Generate(res))
			if err != nil {
				t.Fatal(err)
			}
			c, err := config.Parse(raw, e.Name())
			if err != nil {
				t.Fatalf("generated config does not validate: %v\n%s", err, raw)
			}
			names := map[string]bool{}
			for _, j := range c.Jobs {
				names[j.Name] = true
			}
			for _, b := range []string{"guardrails", "secret-scan", "personal-data"} {
				if !names[b] {
					t.Errorf("builtin %s missing", b)
				}
			}
		})
	}
	if n < 20 {
		t.Fatalf("only %d fixtures inspected", n)
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]string{
		"bad version":       "version: 2\njobs: []\n",
		"unknown field":     "version: 1\njobs: []\nbogus: 1\n",
		"bad tier":          "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [nightly], run: x}\n",
		"two retries":       "version: 1\njobs:\n  - {name: a, kind: test, tiers: [pre-push], run: x, retries: 2}\n",
		"run and builtin":   "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, builtin: sbom}\n",
		"duplicate":         "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x}\n  - {name: a, kind: lint, tiers: [pre-push], run: y}\n",
		"undeclared secret": "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, secrets: [TOKEN]}\n",
		"bad duration":      "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, timeout: soon}\n",
		"eval unpriced":     "version: 1\njobs: []\nai:\n  eval: {enabled: true, run: x, max_usd: 5, max_requests: 9, timeout: 1m}\n",
		"eval half priced":  "version: 1\njobs: []\nai:\n  eval: {enabled: true, run: x, max_usd: 5, max_requests: 9, timeout: 1m, price_per_mtok_in: 3}\n",
		"eval unbounded":    "version: 1\njobs: []\nai:\n  eval: {enabled: true, run: x, max_usd: 0, max_requests: 1, timeout: 1m}\n",
		"not yaml":          "version: [1\n",
		"dir escapes":       "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: ../other}\n",
		"dir escapes later": "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: pkg/../../other}\n",
		"dir backslash":     "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: '..\\x'}\n",
		"dir drive":         "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: 'C:/x'}\n",
		"dir absolute":      "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: /etc}\n",
		"image is a flag":   "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, image: --privileged}\n",
		"images is a flag":  "version: 1\nimages: {node: --privileged}\njobs: []\n",
		"unknown region":    "version: 1\njobs: []\npersonal_data: {regions: [EU, XX]}\n",
		"no region":         "version: 1\njobs: []\npersonal_data: {regions: []}\n",
		"service flag":      "version: 1\nservices: {db: {image: -v/:/host}}\njobs: []\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse([]byte(raw), "x")
			if exitcode.Of(err) != exitcode.ConfigError {
				t.Fatalf("want config error, got %v", err)
			}
		})
	}
}

func TestDefaultsAndProtectedCannotBeRemoved(t *testing.T) {
	c, err := config.Parse([]byte("version: 1\njobs: []\nguardrails:\n  protected: [extra.yml]\n"), "x")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(c.Guardrails.Protected, ",")
	if !strings.Contains(joined, config.FileName) || !strings.Contains(joined, "extra.yml") {
		t.Fatalf("protected list lost its defaults or the extra entry: %v", c.Guardrails.Protected)
	}
	if c.AI.Mode != "offline" || c.AI.Egress != "fail" || c.Tiers["pre-commit"].Budget != "30s" {
		t.Fatalf("defaults not applied: %+v %+v", c.AI, c.Tiers)
	}
}

func TestHashIsStableAndSensitive(t *testing.T) {
	a, _ := config.Parse([]byte("version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x}\n"), "x")
	b, _ := config.Parse([]byte("version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x}\n"), "x")
	c, _ := config.Parse([]byte("version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: y}\n"), "x")
	if a.Hash() != b.Hash() || a.Hash() == c.Hash() || !strings.HasPrefix(a.Hash(), "sha256:") {
		t.Fatal("hash must be deterministic and change with content")
	}
}

// The schema shipped in docs/ must be the one the binary embeds.
func TestPublishedSchemaMatchesEmbedded(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	pub, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "docs", "schema", "probaci.schema.json"))
	if err != nil {
		t.Fatalf("docs/schema/probaci.schema.json missing: %v", err)
	}
	if string(pub) != string(config.SchemaJSON) {
		t.Fatal("docs/schema/probaci.schema.json differs from the embedded schema; run `make schemas`")
	}
}

func TestImagesArePinned(t *testing.T) {
	n := 0
	for k, v := range config.DefaultImages {
		if v == "" || k == "tools" {
			continue
		}
		n++
		if !strings.Contains(v, "@sha256:") || len(v[strings.Index(v, "@sha256:")+8:]) != 64 {
			t.Errorf("image %s is not digest-pinned: %s", k, v)
		}
	}
	if n < 15 {
		t.Fatalf("only %d images inspected", n)
	}
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{".probaci.yml": "version: 1\njobs: []\n", "a/b/c.txt": ""})
	p, root, err := config.Find(filepath.Join(dir, "a", "b"))
	if err != nil || root != dir || filepath.Base(p) != config.FileName {
		t.Fatalf("got %s %s %v", p, root, err)
	}
}

// A project from before the program was renamed is told what to do, not that it has nothing.
func TestTheOldConfigurationNameIsExplained(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{config.OldFileName: "version: 1\njobs: []\n", "a/b/c.txt": ""})
	_, _, err := config.Find(filepath.Join(dir, "a", "b"))
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, config.OldFileName)+" is from when") || !strings.Contains(err.Error(), "Rename it to "+config.FileName) {
		t.Fatalf("got %v", err)
	}
}

// The tools image is built locally and never pulled: its name has no registry
// host, and the old, never-published registry name resolves to it.
func TestToolsImageIsLocal(t *testing.T) {
	if config.DefaultImages["tools"] != config.ToolsImage {
		t.Fatalf("DefaultImages[tools] = %q, want config.ToolsImage", config.DefaultImages["tools"])
	}
	if !strings.HasPrefix(config.ToolsImage, "localhost/") {
		t.Fatalf("ToolsImage %q must be a localhost/ name, which no registry serves", config.ToolsImage)
	}
	if !strings.Contains(config.ToolsImageBuild, "tools-image") {
		t.Fatalf("ToolsImageBuild %q does not build the tools image", config.ToolsImageBuild)
	}
	cases := map[string]*config.Config{
		"the default":             {},
		"a config naming the key": {Images: map[string]string{"tools": config.ToolsImage}},
		"an older config":         {Images: map[string]string{"tools": config.LegacyToolsImage}},
	}
	for name, c := range cases {
		if got := c.Image(config.Job{Image: "tools"}); got != config.ToolsImage {
			t.Errorf("%s: tools resolves to %q, want %q", name, got, config.ToolsImage)
		}
	}
	if got := (&config.Config{}).Image(config.Job{Image: config.LegacyToolsImage}); got != config.ToolsImage {
		t.Errorf("a job naming the legacy image resolves to %q", got)
	}
}

func TestParseAcceptsPackageDirsInsideTheProject(t *testing.T) {
	for _, d := range []string{"", ".", "pkg", "apps/web", "./apps/web", "apps/web/../api"} {
		raw := "version: 1\njobs:\n  - {name: a, kind: lint, tiers: [pre-push], run: x, dir: '" + d + "'}\n"
		if _, err := config.Parse([]byte(raw), "x"); err != nil {
			t.Errorf("dir %q should load: %v", d, err)
		}
	}
}

func TestNeedsMustNameJobsThatCanComeFirst(t *testing.T) {
	head := "version: 1\njobs:\n  - {name: check, kind: secrets, tiers: [full], builtin: secret-scan}\n"
	one := func(name, needs string) string {
		return "  - {name: " + name + ", kind: custom, tiers: [full], run: x, needs: [" + needs + "]}\n"
	}
	for jobs, want := range map[string]string{
		one("a", "") + one("b", "a"):                  "",
		one("b", "a") + one("a", ""):                  "",
		one("a", "gone"):                              "unknown job",
		one("a", "a"):                                 "lead back to itself",
		one("a", "c") + one("b", "a") + one("c", "b"): "lead back to itself",
		one("a", "check"):                             "a builtin",
		one("a", "") + "  - {name: g, kind: guardrail, tiers: [full], builtin: guardrails, needs: [a]}\n": "takes no needs",
	} {
		_, err := config.Parse([]byte(head+jobs), "x")
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", jobs, err, want)
		}
	}
}
