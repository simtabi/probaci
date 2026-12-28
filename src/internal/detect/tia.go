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
rm -rf "$at/new" && cp -Rp _build/test "$at/new" && find "$at/new" -exec touch -t 200101010000 {} + && rm -rf "$at/kept" && mv "$at/new" "$at/kept" && cp "$PROBACI_OUT/files.txt" "$at/files"`
}
