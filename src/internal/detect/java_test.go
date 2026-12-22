package detect_test

import (
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/detect"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

func TestPoetryKeepsItsVirtualenvInTheProject(t *testing.T) {
	dir := t.TempDir()
	testutil.Write(t, dir, map[string]string{"pyproject.toml": "[project]\nname = \"x\"\n", "poetry.lock": ""})
	res, err := detect.Run(dir, detect.Options{})
	if err != nil || !strings.HasPrefix(res.Packages[0].Install, "POETRY_VIRTUALENVS_IN_PROJECT=true ") {
		t.Errorf("%v %+v", err, res)
	}
}

func TestJavaDependenciesAreAudited(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		reads string
	}{
		"maven":               {map[string]string{"pom.xml": "<project/>"}, "pom.xml"},
		"gradle with a lock":  {map[string]string{"build.gradle": "plugins {}", "gradle.lockfile": "a:b:1=x"}, "gradle.lockfile"},
		"gradle without lock": {map[string]string{"build.gradle": "plugins {}"}, ""},
	} {
		dir := t.TempDir()
		testutil.Write(t, dir, c.files)
		res, err := detect.Run(dir, detect.Options{})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, j := range config.Generate(res).Jobs {
			if j.Name != "audit" {
				continue
			}
			found = true
			// The Java image has no trivy, and the tools image has no Maven to install with.
			if !strings.HasSuffix(j.Run, " "+c.reads) || j.Image != "tools" || j.Install != "" || j.Network != "registry" {
				t.Errorf("%s: %+v", name, j)
			}
		}
		if found != (c.reads != "") {
			t.Errorf("%s: audited %v", name, found)
		}
		if warned := strings.Contains(strings.Join(res.Packages[0].Warnings, " "), "no gradle.lockfile"); warned == found {
			t.Errorf("%s: warnings %q", name, res.Packages[0].Warnings)
		}
	}
}
