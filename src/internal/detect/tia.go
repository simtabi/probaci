package detect

import "strings"

// kept starts a tia command that keeps something from one run to the next, in $at. It is
// thrown away when a file changed that the tool does not follow, as any test may use one.
// code is what the tool does follow, as names for find.
func kept(name string, code ...string) string {
	return `at="${PROBACI_TIA:-${XDG_CACHE_HOME:-$HOME/.cache}/probaci/tia}/` + slug(name) + `"
mkdir -p "$at"
others=$(find . \( -name .git -o -name .venv -o -name _build -o -name deps -o -name node_modules -o -name __pycache__ -o -name '*.egg-info' \) -prune -o -type f ! -name '*.md' ! -name '` + strings.Join(code, "' ! -name '") + `' -exec cksum {} + | LC_ALL=C sort | cksum)
if [ "$(cat "$at/others" 2>/dev/null)" != "$others" ]; then
  rm -rf "$at"/kept* "$at/files"
  echo "$others" > "$at/others"
fi
`
}

// testmonAffected keeps testmon's map of which test runs which line. Only in a container has
// every run the same path; elsewhere a package installed for editing is read from another
// copy of the project, where testmon does not look.
func testmonAffected(name, runner, pytest, options string) string {
	return "if [ -z \"$PROBACI_TIA\" ]; then\n  echo 'probaci: testmon is used in containers only, so every test runs'\n  " + runner + pytest + "\n  exit\nfi\n" +
		kept(name, "*.py") + `TESTMON_DATAFILE="$at/kept" ` + runner + pytest + " --testmon" + options
}

// mixNoReport says that no test ran, as the formatter then writes nothing.
const mixNoReport = `
for app in _build/test/lib/*/; do
  ls _build/test/lib/*/test-junit-report.xml >/dev/null 2>&1 || echo '<testsuites></testsuites>' > "$app/test-junit-report.xml"
done`

// mixStale runs mix test --stale, which goes by the dates of files, and those of a run are
// all new. So a file gets an old date, unless it differs from when the tests last passed. The
// kept build is dated between the two: dates count in seconds, and two runs can share one.
// Links in a build lead to deps, which is not there in what is kept, so they get no date.
func mixStale(name, options string) string {
	return kept(name, "*.ex", "*_test.exs") + `if [ -d "$at/kept" ]; then
  rm -rf _build/test && mkdir -p _build && cp -Rp "$at/kept" _build/test
  find _build/test -name '*.xml' -exec rm -f {} +
fi
touch "$at/files"
find . \( -name _build -o -name deps -o -name node_modules -o -name .git \) -prune -o -type f -print | while IFS= read -r f; do
  touch -t 200001010000 "$f"
  cksum "$f"
done | LC_ALL=C sort > "$PROBACI_OUT/files.txt"
LC_ALL=C comm -13 "$at/files" "$PROBACI_OUT/files.txt" | cut -d ' ' -f 3- | while IFS= read -r f; do touch "$f"; done
mix test --stale` + options + ` || exit $?
{ rm -rf "$at/new" && cp -Rp _build/test "$at/new" && find "$at/new" ! -type l -exec touch -t 200101010000 {} + && rm -rf "$at/kept" && mv "$at/new" "$at/kept" && cp "$PROBACI_OUT/files.txt" "$at/files"; } || rm -rf "$at/new" "$at/kept" "$at/files"`
}

// noTests is the report of a run that had no test to run, for tools that then write none.
const noTests = `[ -e "$PROBACI_OUT/junit.xml" ] || echo '<testsuites></testsuites>' > "$PROBACI_OUT/junit.xml"`

// bunAffected runs bun test --changed, which asks Git what changed and follows the imports
// from there. A run has no history and the image no Git, so a stand-in gives the answer to
// each of its three questions, and fails for any other.
func bunAffected(run string) string {
	return `if ! bun test --help 2>&1 | grep -q -e --changed; then
  echo 'probaci: this version of Bun has no --changed, so every test runs'
  ` + run + `
  exit
fi
mkdir -p "$PROBACI_OUT/bin"
cat > "$PROBACI_OUT/bin/git" <<'EOF'
#!/bin/sh
case "$*" in
  *'rev-parse --show-toplevel') pwd ;;
  *'diff --name-only HEAD --') tr '\0' '\n' < "$PROBACI_OUT/changed.txt" | sed 's|^\./||' ;;
  *'ls-files --others --exclude-standard --full-name') ;;
  *) echo "probaci: a stand-in for git, which does not know: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$PROBACI_OUT/bin/git"
PATH="$PROBACI_OUT/bin:$PATH" ` + run + ` --changed || exit $?
` + noTests
}

// playwrightAffected runs the changed files of tests. Playwright's own --only-changed follows
// the imports of a test and not the pages it opens, so after any other change every test
// runs. No test file can import another. Names are patterns to Playwright, hence sed.
func playwrightAffected(run string) string {
	report, command, _ := strings.Cut(run, " ")
	return `if tr '\0' '\n' < "$PROBACI_OUT/changed.txt" | grep -qvE '\.(spec|test)\.[cm]?[jt]sx?$'; then
  echo 'probaci: a page may use what changed, so every test runs'
  ` + run + `
  exit
fi
export ` + report + `
tr '\0' '\n' < "$PROBACI_OUT/changed.txt" | sed 's|^\./||; s/[][\\.*^$+?(){}|]/\\&/g' | tr '\n' '\0' | xargs -0 ` + command + ` --pass-with-no-tests || exit $?
` + noTests
}
