package guard_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/guard"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const weakenBase = `version: 1
project: demo
runner: {isolation: container, timeout: 10m, registry_allowlist: [registry.npmjs.org]}
tiers: {pre-push: {budget: 10m}}
images: {node: 'node:26'}
services: {db: {image: 'postgres:17'}}
secrets: {A: {from: env}}
coverage: {min: 80, report: coverage.out, format: go}
guardrails: {extra_skip_markers: [skipIt], extra_lint_disables: [quiet]}
ai: {goldens: {outputs: out, expect: golden}, eval: {enabled: true, run: ./eval, max_usd: 1, max_requests: 5, timeout: 5m, price_per_mtok_in: 3, price_per_mtok_out: 15}}
remote: {status_context: ci/one}
jobs:
  - {name: t, kind: test, tiers: [pre-push], run: ./check.sh, image: node, paths: [src/**, lib/**], timeout: 5m, junit: r.xml, retries: 1, network: registry}
`

func parsed(t *testing.T, raw string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(raw), "x")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEveryWayToWeakenAConfigIsReported(t *testing.T) {
	o := parsed(t, weakenBase)
	swap := func(from, to string) *config.Config {
		t.Helper()
		if strings.Count(weakenBase, from) != 1 {
			t.Fatalf("%q is not in the base once", from)
		}
		return parsed(t, strings.Replace(weakenBase, from, to, 1))
	}
	if v := guard.DiffConfig(o, parsed(t, weakenBase)); len(v) != 0 {
		t.Fatalf("no change, yet: %+v", v)
	}
	for name, n := range map[string]*config.Config{
		"paths narrowed":        swap("[src/**, lib/**]", "[src/**]"),
		"env":                   swap("retries: 1,", "retries: 1, env: {GOFLAGS: '-run=NONE'},"),
		"dir":                   swap("retries: 1,", "retries: 1, dir: sub,"),
		"install":               swap("retries: 1,", "retries: 1, install: ./setup.sh,"),
		"parser":                swap("retries: 1,", "retries: 1, parser: generic,"),
		"secrets":               swap("retries: 1,", "retries: 1, secrets: [A],"),
		"kind":                  swap("kind: test", "kind: lint"),
		"junit dropped":         swap("junit: r.xml, ", ""),
		"job timeout raised":    swap("timeout: 5m, junit", "timeout: 9h, junit"),
		"job image":             swap("image: node,", "image: alpine,"),
		"image behind the key":  swap("node:26", "node:1"),
		"service image":         swap("postgres:17", "postgres:1"),
		"tier budget raised":    swap("budget: 10m", "budget: 9h"),
		"any registry":          swap("[registry.npmjs.org]", "['*']"),
		"coverage report":       swap("report: coverage.out", "report: other.out"),
		"skip markers dropped":  swap("extra_skip_markers: [skipIt], ", ""),
		"lint disables dropped": swap(", extra_lint_disables: [quiet]", ""),
		"base branch":           swap("guardrails: {", "guardrails: {base_branch: other, "),
		"approvals file":        swap("guardrails: {", "guardrails: {approvals_file: other.yml, "),
		"goldens dropped":       swap("goldens: {outputs: out, expect: golden}, ", ""),
		"goldens moved":         swap("expect: golden", "expect: out"),
		"paid hosts replaced":   swap("ai: {", "ai: {paid_hosts: [example.test], "),
		"local model":           swap("ai: {", "ai: {mode: local, local_model: {backend: ollama, model: m}, "),
		"egress silenced":       swap("ai: {", "ai: {egress: block, "),
		"recordings moved":      swap("ai: {", "ai: {recordings: other, "),
		"eval command":          swap("run: ./eval", "run: ./other"),
		"eval price":            swap("price_per_mtok_in: 3", "price_per_mtok_in: 0.0001"),
		"secret source":         swap("{from: env}", "{from: dotenv}"),
		"status context":        swap("ci/one", "ci/two"),
		"jobs share a folder":   swap("timeout: 10m,", "timeout: 10m, workspace: shared,"),
		"image may be unpinned": swap("timeout: 10m,", "timeout: 10m, allow_unpinned: [node],"),
		"registry mirror":       swap("timeout: 10m,", "timeout: 10m, registry_mirror: other.example,"),
	} {
		if len(guard.DiffConfig(o, n)) == 0 {
			t.Errorf("%s: not reported", name)
		}
	}
	for name, n := range map[string]*config.Config{
		"paths widened":     swap("[src/**, lib/**]", "[src/**, lib/**, bin/**]"),
		"paths removed":     swap("paths: [src/**, lib/**], ", ""),
		"timeout lowered":   swap("timeout: 5m, junit", "timeout: 1m, junit"),
		"budget lowered":    swap("budget: 10m", "budget: 5m"),
		"retries lowered":   swap("retries: 1,", "retries: 0,"),
		"network narrowed":  swap("network: registry", "network: none"),
		"explained":         swap("retries: 1,", "retries: 1, explain: why,"),
		"tool named":        swap("retries: 1,", "retries: 1, tool: sh,"),
		"tier added":        swap("tiers: [pre-push]", "tiers: [pre-push, full]"),
		"job added":         parsed(t, weakenBase+"  - {name: u, kind: lint, tiers: [full], run: 'true'}\n"),
		"coverage raised":   swap("min: 80", "min: 90"),
		"eval cap lowered":  swap("max_usd: 1", "max_usd: 0.5"),
		"more parallel":     swap("timeout: 10m,", "timeout: 10m, parallel: 8, cpus: '4', memory: 8g,"),
		"own folders named": swap("timeout: 10m,", "timeout: 10m, workspace: isolated,"),
		"project renamed":   swap("project: demo", "project: other"),
	} {
		if v := guard.DiffConfig(o, n); len(v) != 0 {
			t.Errorf("%s is not a weakening: %+v", name, v)
		}
	}
}

// A field added to Job later is reported unless someone decides otherwise here.
func TestEveryJobFieldIsCompared(t *testing.T) {
	harmless := map[string]bool{"Name": true, "Tiers": true, "Paths": true, "AffectedBy": true, "Tool": true, "Explain": true}
	typ, seen := reflect.TypeFor[config.Job](), 0
	for i := range typ.NumField() {
		f := typ.Field(i)
		if harmless[f.Name] {
			continue
		}
		o, n := &config.Config{Jobs: []config.Job{{Name: "t"}}}, &config.Config{Jobs: []config.Job{{Name: "t"}}}
		v := reflect.ValueOf(&n.Jobs[0]).Elem().Field(i)
		switch v.Kind() {
		case reflect.String:
			v.SetString(map[string]string{"Network": "open", "Timeout": "9h"}[f.Name])
			if v.Len() == 0 {
				v.SetString("x")
			}
		case reflect.Int:
			v.SetInt(9)
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Slice:
			v.Set(reflect.ValueOf([]string{"x"}))
		case reflect.Map:
			v.Set(reflect.ValueOf(map[string]string{"x": "y"}))
		default:
			t.Fatalf("%s: teach this test about %s", f.Name, v.Kind())
		}
		if len(guard.DiffConfig(o, n)) == 0 {
			t.Errorf("a change to %s is not reported", f.Name)
		}
		seen++
	}
	if seen < 15 {
		t.Fatalf("only %d fields checked", seen)
	}
}

func TestDeletingAThresholdIsReported(t *testing.T) {
	t.Parallel()
	dir := testutil.Repo(t, map[string]string{config.FileName: layoutCfg, "setup.cfg": "[report]\nfail_under = 90\n", ".coveragerc": "[report]\nfail_under = 90\n"})
	testutil.Write(t, dir, map[string]string{"setup.cfg": "[report]\n", ".coveragerc": "[report]\nshow_missing = true\nfail_under = 90\n"})
	res, err := guard.Check(guard.Input{Root: dir, Config: load(t, dir)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Violations) != 1 || res.Violations[0].Rule != guard.RuleThreshold || res.Violations[0].File != "setup.cfg" {
		t.Errorf("%+v", res.Violations)
	}
}

func TestLooserImageRulesAreReportedAndStricterOnesAreNot(t *testing.T) {
	const strict = "version: 1\nproject: demo\nrunner: {unpinned_images: refuse, image_signer: {identity: a, issuer: b}}\njobs:\n  - {name: t, kind: test, tiers: [full], run: 'true', image: 'localhost/probaci:tools'}\n"
	o := parsed(t, strict)
	for name, to := range map[string]string{
		"warn again": "{unpinned_images: warn, image_signer: {identity: a, issuer: b}}",
		"no signer":  "{unpinned_images: refuse}",
		"another":    "{unpinned_images: refuse, image_signer: {identity: c, issuer: b}}",
	} {
		n := parsed(t, strings.Replace(strict, "{unpinned_images: refuse, image_signer: {identity: a, issuer: b}}", to, 1))
		if len(guard.DiffConfig(o, n)) != 1 {
			t.Errorf("%s: %+v", name, guard.DiffConfig(o, n))
		}
	}
	loose := parsed(t, strings.Replace(strict, "{unpinned_images: refuse, image_signer: {identity: a, issuer: b}}", "{pids: 2048}", 1))
	if v := guard.DiffConfig(loose, o); len(v) != 0 {
		t.Errorf("stricter rules and a process limit weaken nothing: %+v", v)
	}
}

func TestLooserSandboxesAreReportedAndStricterOnesAreNot(t *testing.T) {
	const strict = "oci_runtime: runsc, profile: hardened, apparmor: mine, tmp_noexec: true, max_timeout: 5m, image_signer: {identity: a, issuer: b}"
	with := func(runner string) *config.Config {
		return parsed(t, "version: 1\nproject: demo\nrunner: {"+runner+"}\njobs:\n  - {name: t, kind: test, tiers: [full], run: 'true', timeout: 9m}\n")
	}
	o := with(strict)
	for name, to := range map[string][2]string{
		"another oci runtime": {"runsc", "runc"}, "standard profile": {"profile: hardened, ", ""}, "network again": {"tmp_noexec", "allow_network: true, tmp_noexec"},
		"another apparmor": {"apparmor: mine", "apparmor: unconfined"}, "programs in /tmp": {"tmp_noexec: true, ", ""}, "longer": {"max_timeout: 5m", "max_timeout: 8m"},
		"socket": {"tmp_noexec", "allow_socket_mount: true, tmp_noexec"}, "checkout": {"tmp_noexec", "workspace: checkout, tmp_noexec"}, "advice only": {"issuer: b", "issuer: b, advice: true"},
	} {
		if v := guard.DiffConfig(o, with(strings.Replace(strict, to[0], to[1], 1))); len(v) != 1 {
			t.Errorf("%s: %+v", name, v)
		}
	}
	if v := guard.DiffConfig(with("pull: missing"), with(strict+", pull: always, clean_leftovers: true")); len(v) != 0 {
		t.Errorf("a stricter sandbox weakens nothing: %+v", v)
	}
}

// The hosts of a tool come and go with the jobs that name it, which are seen themselves.
func TestAToolsOwnRegistryIsNoWeakening(t *testing.T) {
	o := parsed(t, weakenBase)
	with := func(hosts string) []string {
		var said []string
		for _, v := range guard.DiffConfig(o, parsed(t, strings.Replace(weakenBase, "[registry.npmjs.org]", "[registry.npmjs.org, "+hosts+"]", 1))) {
			said = append(said, v.Message)
		}
		return said
	}
	if said := with("opam.ocaml.org, hackage.haskell.org"); len(said) != 0 {
		t.Errorf("%v", said)
	}
	if said := strings.Join(with("opam.ocaml.org, evil.example.com"), "\n"); !strings.Contains(said, "evil.example.com") || strings.Contains(said, "opam") {
		t.Errorf("%q", said)
	}
}

func TestAScanForPersonalDataThatLooksForLessIsReported(t *testing.T) {
	t.Parallel()
	const none = "version: 1\njobs: []\n"
	for _, c := range []struct {
		was, now string
		want     int
	}{
		{"", "{regions: [EU]}", 1},
		{"{regions: [EU, US]}", "{regions: [EU]}", 1},
		{"{regions: [EU]}", "{regions: [EU, US]}", 0},
		{"{regions: [EU]}", "", 0},
		{"", "{exclude: [a/**]}", 1},
		{"{exclude: [a/**]}", "", 0},
	} {
		with := func(s string) *config.Config {
			if s == "" {
				return parsed(t, none)
			}
			return parsed(t, none+"personal_data: "+s+"\n")
		}
		if v := guard.DiffConfig(with(c.was), with(c.now)); len(v) != c.want {
			t.Errorf("%q to %q: %+v", c.was, c.now, v)
		}
	}
}
