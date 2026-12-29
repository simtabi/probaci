package detect_test

import (
	"strings"
	"testing"
)

func TestBunAsksWhatChangedWithoutAHistory(t *testing.T) {
	dir, p := project(t, "node", map[string]string{"package.json": `{"scripts":{"test":"bun test"}}`, "bun.lock": ""})
	bin := tools(t, map[string]string{"bun": `if [ "$1 $2" = "test --help" ]; then cat help; exit; fi
echo "runs $*"
case "$*" in (*--changed) git -c core.quotePath=off rev-parse --show-toplevel; git -c core.quotePath=off diff --name-only HEAD --
git -c core.quotePath=off ls-files --others --exclude-standard --full-name; git log || echo refused ;; esac; exit "$(cat code)"`})
	run := "printf './src/a b.ts\\0./x.ts' > \"$PROBACI_OUT/changed.txt\"\n(" + check(t, p, "test").TIA + "\n)\ncode=$?; cat \"$PROBACI_OUT/junit.xml\"; exit $code"
	out, code := sh(t, dir, bin, "echo --changed > help; echo 0 > code\n"+run)
	for _, want := range []string{"--reporter=junit", " --changed\n", dir + "\n", "\nsrc/a b.ts\nx.ts", "refused", "<testsuites>"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, no %q: %s", code, want, out)
		}
	}
	if out, code := sh(t, dir, bin, "echo 3 > code\n"+run); code != 3 {
		t.Errorf("a failure: exit %d: %s", code, out)
	}
	if out, _ := sh(t, dir, bin, "echo old > help; echo 0 > code\n"+run); strings.Contains(out, "--changed\n") || !strings.Contains(out, "every test runs") {
		t.Errorf("an old Bun: %s", out)
	}
}

func TestPlaywrightChoosesOnlyAmongChangedTests(t *testing.T) {
	dir, p := project(t, "node", map[string]string{"package.json": `{"scripts":{"test:e2e":"playwright test"},"devDependencies":{"@playwright/test":"1"}}`, "package-lock.json": "{}"})
	bin := tools(t, map[string]string{"npm": `echo "report $PLAYWRIGHT_JUNIT_OUTPUT_FILE"; for a; do echo "[$a]"; done; exit "$(cat code)"`})
	script := check(t, p, "e2e").TIA
	for _, c := range []struct {
		changed, want, not string
	}{
		{`./e2e/a b.spec.ts\0./e2e/[id].test.mjs`, "[--pass-with-no-tests]\n[e2e/a b\\.spec\\.ts]\n[e2e/\\[id\\]\\.test\\.mjs]\n", "every test"},
		{`./e2e/a.spec.ts\0./src/page.ts`, "every test runs", "a\\.spec"},
	} {
		out, code := sh(t, dir, bin, "echo 0 > code; printf '"+c.changed+"' > \"$PROBACI_OUT/changed.txt\"\n("+script+"\n)\ncat \"$PROBACI_OUT/junit.xml\" || true")
		if code != 0 || !strings.Contains(strings.ReplaceAll(out, "[--reporter=list,junit]\n", ""), c.want) || strings.Contains(out, c.not) || !strings.Contains(out, "/junit.xml\n") {
			t.Errorf("%s: exit %d: %s", c.changed, code, out)
		}
	}
	if _, code := sh(t, dir, bin, "echo 4 > code; printf ./a.spec.ts > \"$PROBACI_OUT/changed.txt\"\n"+script); code == 0 {
		t.Error("a failed test passes")
	}
}
