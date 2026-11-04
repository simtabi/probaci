package config_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestGenerateValidatesForEveryFixture(t *testing.T) {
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
			for _, b := range []string{"guardrails", "secret-scan"} {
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
		"eval unbounded":    "version: 1\njobs: []\nai:\n  eval: {enabled: true, run: x, max_usd: 0, max_requests: 1, timeout: 1m}\n",
		"not yaml":          "version: [1\n",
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
	pub, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "docs", "schema", "local-ci.schema.json"))
	if err != nil {
		t.Fatalf("docs/schema/local-ci.schema.json missing: %v", err)
	}
	if string(pub) != string(config.SchemaJSON) {
		t.Fatal("docs/schema/local-ci.schema.json differs from the embedded schema; run `make schemas`")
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
	testutil.Write(t, dir, map[string]string{".local-ci.yml": "version: 1\njobs: []\n", "a/b/c.txt": ""})
	p, root, err := config.Find(filepath.Join(dir, "a", "b"))
	if err != nil || root != dir || filepath.Base(p) != config.FileName {
		t.Fatalf("got %s %s %v", p, root, err)
	}
}
