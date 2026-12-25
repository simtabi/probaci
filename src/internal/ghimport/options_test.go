package ghimport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// importText imports one whole workflow.
func importText(t *testing.T, text string) *Result {
	t.Helper()
	dir := t.TempDir()
	wf := filepath.Join(dir, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wf, "ci.yml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Import(dir)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestAJobRunsInTheFolderItsWorkflowNames(t *testing.T) {
	for dir, want := range map[string]string{
		"src": "src", "${{ env.APP }}/web": "app/web",
		"/tmp": "-outside the project", "../x": "-outside the project", "${{ inputs.dir }}": "-known only on GitHub", "${{ env.VAR }}": "-known only on GitHub",
	} {
		res := importText(t, "on: push\nenv: {APP: app, VAR: \"${{ vars.X }}\"}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    defaults: {run: {working-directory: '"+dir+"'}}\n    steps: [{run: make}]\n  b:\n    runs-on: ubuntu-latest\n    steps: [{run: make}]\n")
		jobNamed(t, res, "gha:ci:b")
		if why, out := strings.CutPrefix(want, "-"); out {
			if len(res.Jobs) != 1 || !strings.Contains(reasons(res), why) {
				t.Errorf("%s: %v\n%s", dir, names(res), reasons(res))
			}
		} else if j := jobNamed(t, res, "gha:ci:a"); j.Dir != want {
			t.Errorf("%s: runs in %q", dir, j.Dir)
		}
	}
}

func TestTheOptionsOfALintActionAreUsedOrListed(t *testing.T) {
	for name, c := range map[string]struct{ step, run, note string }{
		"golangci":   {"{uses: golangci/golangci-lint-action@v8, with: {working-directory: src, args: '--timeout=5m ./...', version: v2.1}}", "(cd src && golangci-lint run --timeout=5m ./...)", "golangci-lint-action: version is not used"},
		"hadolint":   {"{uses: hadolint/hadolint-action@v3, with: {dockerfile: docker/app.Dockerfile, failure-threshold: error}}", "hadolint docker/app.Dockerfile", "hadolint-action: failure-threshold is not used"},
		"shellcheck": {"{uses: ludeeus/action-shellcheck@v2, with: {scandir: ./bin, severity: error}}", "shellcheck $(git ls-files", "action-shellcheck: scandir, severity is not used"},
		"computed":   {"{uses: hadolint/hadolint-action@v3, with: {dockerfile: '${{ inputs.f }}'}}", "hadolint Dockerfile", "dockerfile is not used"},
	} {
		res := importText(t, "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - "+c.step+"\n")
		if j := jobNamed(t, res, "gha:ci:a"); !strings.Contains(strings.ReplaceAll(j.Run, "'", ""), c.run) {
			t.Errorf("%s: %s", name, j.Run)
		}
		if !strings.Contains(reasons(res), c.note) {
			t.Errorf("%s: no %q in\n%s", name, c.note, reasons(res))
		}
	}
}

func TestASecondLanguageIsListed(t *testing.T) {
	res := importText(t, "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - {uses: actions/setup-node@v6, with: {node-version: 22}}\n      - {uses: actions/setup-python@v6, with: {python-version: '3.12'}}\n      - {run: npm test}\n  b:\n    runs-on: ubuntu-latest\n    steps:\n      - {uses: pnpm/action-setup@v4}\n      - {uses: actions/setup-node@v6, with: {node-version: 22}}\n      - {run: npm test}\n")
	if j := jobNamed(t, res, "gha:ci:a"); j.Image != "node:22-slim" || !strings.Contains(reasons(res), "actions/setup-python: the job runs in the image node:22-slim") {
		t.Errorf("%s\n%s", j.Image, reasons(res))
	}
	if j := jobNamed(t, res, "gha:ci:b"); j.Image != "node:22-slim" || strings.Contains(reasons(res), " b: actions/setup-node") {
		t.Errorf("two actions of one language: %s\n%s", j.Image, reasons(res))
	}
}

func TestAnImageProbaciCannotKnowIsListed(t *testing.T) {
	res := importText(t, "on: push\nenv: {REG: ghcr.io/acme}\njobs:\n  a:\n    runs-on: ubuntu-latest\n    services:\n      db: {image: '${{ env.REG }}/pg:17'}\n      other: {image: '${{ vars.X }}'}\n    steps:\n      - {uses: subosito/flutter-action@v2}\n      - {run: flutter test}\n")
	if got := res.Services["db"].Image; got != "ghcr.io/acme/pg:17" {
		t.Errorf("%q", got)
	}
	for _, want := range []string{"service other: image ${{ vars.X }} is known only on GitHub", "no usual image for Flutter"} {
		if !strings.Contains(reasons(res), want) {
			t.Errorf("no %q in\n%s", want, reasons(res))
		}
	}
	if strings.Contains(reasons(res), "service db") {
		t.Error(reasons(res))
	}
}

// GitHub runs an action in the root, whatever folder the job's own commands run in.
func TestALintActionRunsInTheRoot(t *testing.T) {
	for step, want := range map[string]string{
		"{uses: hadolint/hadolint-action@v3, with: {dockerfile: docker/Dockerfile}}": "(cd ../.. && hadolint docker/Dockerfile)",
		"{uses: golangci/golangci-lint-action@v9}":                                   "(cd ../.. && golangci-lint run)",
		"{uses: golangci/golangci-lint-action@v9, with: {working-directory: tools}}": "(cd ../../tools && golangci-lint run)",
	} {
		res := importText(t, "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    defaults: {run: {working-directory: src/app}}\n    steps: ["+step+"]\n")
		if j := jobNamed(t, res, "gha:ci:a"); j.Dir != "src/app" || !strings.Contains(strings.ReplaceAll(j.Run, "'", ""), want) {
			t.Errorf("%s: %s in %s", step, j.Run, j.Dir)
		}
	}
}

func TestASecondVersionOfALanguageIsListed(t *testing.T) {
	res := importText(t, "on: push\njobs:\n  a:\n    runs-on: ubuntu-latest\n    steps:\n      - {uses: actions/setup-python@v6, with: {python-version: '3.11'}}\n      - {uses: actions/setup-python@v6, with: {python-version: '3.13'}}\n      - {run: tox}\n")
	if j := jobNamed(t, res, "gha:ci:a"); j.Image != "python:3.11-slim" || !strings.Contains(reasons(res), "make two jobs") {
		t.Errorf("%s\n%s", j.Image, reasons(res))
	}
}
