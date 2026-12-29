package runner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// windowsPrograms finds three programs, as the search does there.
func windowsPrograms(name string) (string, error) {
	if found, ok := map[string]string{"go": `C:\Program Files\Go\bin\go.exe`, "npm": `C:\node\npm.cmd`, "./gradlew": `D:\it's\gradlew.bat`}[name]; ok {
		return found, nil
	}
	return "", errors.New(name + " is not a program on this computer")
}

func TestPlainCommandsAreWrittenForPowerShell(t *testing.T) {
	const goExe, npm = `& 'C:\Program Files\Go\bin\go.exe'`, `& 'C:\node\npm.cmd'`
	for script, want := range map[string]string{
		"go test ./...": goExe + " 'test' './...'\n",
		"# tests\nset -eu\ngo vet\r\n\nnpm run 'a b'": goExe + " 'vet'\n" + afterEach + npm + " 'run' 'a b'\n" + afterEach,
		"npm ci && npm test":                          npm + " 'ci'\nif ($LASTEXITCODE -eq 0) {\n" + npm + " 'test'\n}\n",
		`npm test --out="$PROBACI_OUT/${X}.xml"`:      npm + ` 'test' "--out=${env:PROBACI_OUT}/${env:X}.xml"` + "\n",
		`npm test '$x' "it's" 'a$'"$B"`:               npm + " 'test' '$x' 'it''s' \"a`$${env:B}\"\n",
		"./gradlew check":                             `& 'D:\it''s\gradlew.bat' 'check'` + "\n",
		toolCheck("go") + "go vet":                    goExe + " 'vet'\n",
	} {
		got, err := powerShell(script, windowsPrograms)
		if err != nil || got != scriptStart+want+"exit $LASTEXITCODE\n" {
			t.Errorf("%s: %v\n%s", script, err, strings.TrimPrefix(got, scriptStart))
		}
	}
}

// PowerShell would run part of these, or something else.
func TestWhatNeedsShIsRefusedForPowerShell(t *testing.T) {
	for _, script := range []string{
		"go test > out.txt", "go test | go vet", "go test; go vet", "go vet || go test", "go test &",
		"go test $PROBACI_OUT/x", "$TOOL test", `"$TOOL" test`, "X=1 go test", "export X=1",
		"go test $(go list)", "go test `go list`", `go test "$(go list)"`, `go test "${X:-1}"`, `go test a\ b`, `go test "a\"b"`,
		"go test *.go", "go test ~/x", "if go vet; then", "for x in a", "cd sub", "find . -name x", "bash x.sh", "./check.sh",
		"go test 'open", "&& go test", "go test &&", "go test && && go vet", "go test ''", `go test 'a\'`, "go test '%PATH%'",
		"go test '\u2019; calc'", "go vet # why", "go test {a,b}", "set -x", "go vet \\\n  ./...", toolCheck("ruff") + "go vet",
	} {
		if got, err := powerShell(script, windowsPrograms); err == nil {
			t.Errorf("%s was written as\n%s", script, strings.TrimPrefix(got, scriptStart))
		}
	}
}

func TestAProgramIsOneThatWindowsStarts(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"tool.exe", "check.sh"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := program("tool.exe", "/nowhere", dir); err != nil || got != filepath.Join(dir, "tool.exe") {
		t.Errorf("on the PATH: %q, %v", got, err)
	}
	if got, err := program("./tool.exe", dir, ""); err != nil || got != filepath.Join(dir, "tool.exe") {
		t.Errorf("beside the job: %q, %v", got, err)
	}
	for _, name := range []string{"check.sh", "./check.sh", "absent.exe"} {
		if got, err := program(name, dir, dir); err == nil {
			t.Errorf("%s: %q", name, got)
		}
	}
	t.Chdir(dir)
	if got, err := program("tool.exe", dir, "."); err == nil {
		t.Errorf("a folder of the PATH that is relative was searched: %q", got)
	}
}
