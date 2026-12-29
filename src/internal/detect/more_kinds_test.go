package detect_test

import (
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// found lists the folders of one kind.
func found(t *testing.T, eco string, files map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	testutil.Write(t, dir, files)
	res, err := detect.Run(dir, detect.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range res.Packages {
		if p.Ecosystem == eco {
			out = append(out, p.Dir)
		}
	}
	return out
}

func TestTheTopmostFolderHoldsTheChecks(t *testing.T) {
	for name, c := range map[string]struct {
		eco   string
		files map[string]string
		want  string
	}{
		"modules of Bicep":        {"bicep", map[string]string{"infra/main.bicep": "", "infra/modules/a.bicep": ""}, "infra"},
		"two of them":             {"bicep", map[string]string{"a/main.bicep": "", "b/main.bicep": ""}, "a b"},
		"packages of Nix":         {"nix", map[string]string{"default.nix": "", "pkgs/a.nix": ""}, "."},
		"a pipeline":              {"groovy", map[string]string{"ci/Jenkinsfile.release": ""}, "ci"},
		"a Jenkins library":       {"groovy", map[string]string{"vars/a.groovy": "", "src/org/B.groovy": ""}, "."},
		"Groovy that Gradle has":  {"groovy", map[string]string{"build.gradle": "", "scripts/a.groovy": "", "src/B.groovy": ""}, ""},
		"beside its pipeline":     {"groovy", map[string]string{"build.gradle": "", "Jenkinsfile": ""}, "."},
		"queries and no schema":   {"graphql", map[string]string{"src/a.graphql": "{ a }"}, ""},
		"a template of SAM":       {"cloudformation", map[string]string{"api/template.yml": "Resources:\n  F:\n    Type: AWS::Serverless::Function\n"}, "api"},
		"one in JSON":             {"cloudformation", map[string]string{"a.json": "{\n \"Resources\": {\"T\": {\n  \"Type\": \"AWS::SNS::Topic\"}}}"}, "."},
		"other YAML":              {"cloudformation", map[string]string{"a.yaml": "Resources:\n  Type: big\n", "b.yaml": "note: AWS::SNS::Topic\n"}, ""},
		"what the CDK writes":     {"cloudformation", map[string]string{"cdk.out/a.template.json": "AWSTemplateFormatVersion"}, ""},
		"a workspace, in the old": {"bazel", map[string]string{"WORKSPACE": "", "a/BUILD": ""}, "."},
	} {
		if got := strings.Join(found(t, c.eco, c.files), " "); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestBicepReachesTheRegistryOnlyForItsModules(t *testing.T) {
	_, p := project(t, "bicep", map[string]string{"main.bicep": "module a 'b.bicep' = {}\n", "b.bicep": ""})
	if c := check(t, p, "lint"); c.Network != "" || !strings.Contains(c.Run, "--no-restore") {
		t.Errorf("its own: %+v", c)
	}
	dir, p := project(t, "bicep", map[string]string{"main.bicep": "module a 'br/public:avm/res/x/y:1.0.0' = {}\n", "bad one.bicep": "x  y\n"})
	if c := check(t, p, "lint"); c.Network != "registry" || strings.Contains(c.Run, "--no-restore") {
		t.Errorf("one of the registry: %+v", c)
	}
	testutil.Write(t, dir, map[string]string{".probaci-tools/bicep": "#!/bin/sh\ntr -s ' ' < \"$3\"\n"})
	out, code := sh(t, dir, t.TempDir(), "chmod +x .probaci-tools/bicep\n"+check(t, p, "format").Run)
	if code == 0 || !strings.Contains(out, "./bad one.bicep:1:1: error:") || strings.Contains(out, "main.bicep:1:1") {
		t.Errorf("exit %d: %s", code, out)
	}
}

// Each program is an argument between single quotes, so it may hold none.
func TestTheProgramsOfAJobReachTheirLanguageWhole(t *testing.T) {
	bin := tools(t, map[string]string{"node": `echo "$#"; echo "$2"`, "groovy": `printf '%s\n' "$2"; shift 2; printf '[%s]\n' "$@"`})
	dir, p := project(t, "graphql", map[string]string{"schema.graphql": "type Query { a: Int }"})
	if out, code := sh(t, dir, bin, check(t, p, "graphql").Run); code != 0 || !strings.HasPrefix(out, "2\n") || !strings.Contains(out, "process.exit(failed ? 1 : 0);") {
		t.Errorf("exit %d: %s", code, out)
	}
	dir, p = project(t, "groovy", map[string]string{"Jenkinsfile": "", "a b.groovy": "", "build/x.groovy": "", ".hid/y.groovy": ""})
	out, code := sh(t, dir, bin, check(t, p, "groovy").Run)
	if code != 0 || !strings.Contains(out, "System.exit(bad ? 1 : 0)") || !strings.Contains(out, "[./a b.groovy]") || !strings.Contains(out, "[./Jenkinsfile]") || strings.Contains(out, "x.groovy") || strings.Contains(out, "y.groovy") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestNixReadsEveryFile(t *testing.T) {
	bin := tools(t, map[string]string{"nix-instantiate": `case "$4" in (*bad*) echo "syntax error in $4" >&2; exit 1 ;; esac`})
	dir, p := project(t, "nix", map[string]string{"default.nix": "", "a bad.nix": "", "z.nix": ""})
	if out, code := sh(t, dir, bin, check(t, p, "nix").Run); code == 0 || !strings.Contains(out, "a bad.nix") {
		t.Errorf("exit %d: %s", code, out)
	}
	if hasCheck(p, "flake") {
		t.Error("a flake without flake.nix")
	}
}

func TestBazelReportsTheTestsOfThisRunOnly(t *testing.T) {
	bin := t.TempDir()
	dir, p := project(t, "bazel", map[string]string{"MODULE.bazel": "", "logs/a/test.xml": "<new/>", "logs/old/test.xml": "<old/>",
		".probaci-tools/bazelisk": `#!/bin/sh
case "$*" in (*shutdown*) exit 0 ;; esac
for a; do case "$a" in (--build_event_json_file=*) echo '{"testActionOutput":[{"name":"test.log","uri":"file://'"$PWD"'/logs/a/test.log"},{"name":"test.xml","uri":"file://'"$PWD"'/logs/a/test.xml"}]}' > "${a#*=}" ;; esac; done
exit "$(cat code)"
`})
	run := "chmod +x .probaci-tools/bazelisk\n(" + check(t, p, "test").Run + "\n)\ncode=$?; cat \"$PROBACI_OUT\"/bazel/*.xml; exit $code"
	for exit, want := range map[string]int{"0": 0, "3": 3, "4": 0, "1": 1} {
		out, code := sh(t, dir, bin, "echo "+exit+" > code\n"+run)
		if code != want || !strings.Contains(out, "<new/>") || strings.Contains(out, "<old/>") || strings.Contains(out, "no Bazel test") != (exit == "4") {
			t.Errorf("%s: exit %d: %s", exit, code, out)
		}
	}
}

func TestAToolIsFetchedWithItsSum(t *testing.T) {
	bin := tools(t, map[string]string{"python3": `echo "$#"; echo "$2"`})
	for eco, file := range map[string]string{"bicep": "main.bicep", "bazel": "MODULE.bazel"} {
		dir, p := project(t, eco, map[string]string{file: ""})
		out, code := sh(t, dir, bin, p.Install)
		if code != 0 || !strings.HasPrefix(out, "2\n") || !strings.Contains(out, "sha256(data).hexdigest() != want") || strings.Count(out, "releases/download/v") != 1 {
			t.Errorf("%s: exit %d: %s", eco, code, out)
		}
	}
}
