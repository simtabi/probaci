package detect

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Kinds that a folder's files show, with no manifest. The topmost folder that has them holds
// the checks for all below it.

// topmost says whether has is true of dir and of no folder above it.
func topmost(dir string, has func(dir string) bool) bool {
	if !has(dir) {
		return false
	}
	for dir != "." && dir != "" {
		if dir = path.Dir(dir); has(dir) {
			return false
		}
	}
	return true
}

// release is a program that its project publishes as one file for each kind of processor,
// or as a .tar.gz that holds a file of its name.
type release struct {
	name, url  string // %s in url is the processor, as amd64 and arm64 name it there
	amd64, sha string
	arm64, arm string // and its SHA-256
}

// unpack is the Python that takes the program out of a .tar.gz, and nothing for a single file.
func (r release) unpack() string {
	if !strings.HasSuffix(r.url, ".tar.gz") {
		return ""
	}
	return `import io, tarfile
with tarfile.open(fileobj=io.BytesIO(data)) as t:
    data = t.extractfile([m for m in t.getmembers() if m.isfile() and os.path.basename(m.name) == "` + r.name + `"][0]).read()
`
}

// fetch is shell that puts the program in .probaci-tools, a folder only the job sees. Python
// fetches it, as slim images have neither curl nor wget.
func (r release) fetch() string {
	return `python3 -c '
import hashlib, os, platform, sys, urllib.request
pinned = {"x86_64": ("` + r.amd64 + `", "` + r.sha + `"), "aarch64": ("` + r.arm64 + `", "` + r.arm + `")}
if platform.system() != "Linux" or platform.machine() not in pinned:
    sys.exit("` + r.name + `: fetched for Linux on x86_64 and aarch64 only; run this job in a container")
kind, want = pinned[platform.machine()]
data = urllib.request.urlopen("` + r.url + `" % kind).read()
if hashlib.sha256(data).hexdigest() != want:
    sys.exit("` + r.name + `: not the file that was published")
` + r.unpack() + `os.makedirs(".probaci-tools", exist_ok=True)
with open(".probaci-tools/` + r.name + `", "wb") as f:
    f.write(data)
os.chmod(f.name, 0o755)
'`
}

// ---------- GraphQL ----------

type graphqlDetector struct{}

func (graphqlDetector) Name() string { return "graphql" }

var graphqlFiles = []string{"schema.graphql", "schema.graphqls", "schema.gql"}

func (graphqlDetector) Detect(t Tree, dir string) (*Package, bool) {
	if !slices.ContainsFunc(graphqlFiles, func(f string) bool { return t.Exists(join(dir, f)) }) {
		return nil, false
	}
	return &Package{Languages: []string{"graphql"}, PackageManagers: []string{"npm"}, Image: "node", Linters: []string{"graphql-js"},
		Install: "npm install --no-save --no-audit --no-fund --silent --prefix .graphql-check graphql@16",
		Checks: []Check{{Name: "graphql", Kind: KindLint, Run: "NODE_PATH=.graphql-check/node_modules node -e '" + graphqlCheck + "'", Tiers: pc,
			Paths: []string{"**/*.graphql", "**/*.graphqls", "**/*.gql"}}}}, true
}

// graphqlCheck reads every file below as one schema, with the reference implementation of
// GraphQL, and checks the queries against it. It has no single quote, as it is in a pair.
const graphqlCheck = `
const fs = require("fs"), path = require("path"), g = require("graphql");
const { specifiedSDLRules } = require("graphql/validation/specifiedRules"), { validateSDL } = require("graphql/validation/validate");
const found = [];
let failed = false;
const report = (e) => {
  failed = true;
  const at = e.locations && e.locations[0], file = e.source || (e.nodes && e.nodes[0] && e.nodes[0].loc && e.nodes[0].loc.source);
  console.log((file ? file.name + ":" + (at ? at.line + ":" + at.column : "1:1") + ": " : "") + "error: " + e.message.replace(/\s+/g, " "));
};
const read = (dir) => {
  const all = fs.readdirSync(dir, { withFileTypes: true });
  if (dir !== "." && all.some((f) => /^schema\.(graphqls?|gql)$/.test(f.name))) return; // it has a check of its own
  for (const f of all) {
    const name = path.join(dir, f.name);
    if (f.isDirectory() && !/^(\.|(node_modules|vendor)$)/.test(f.name)) read(name);
    if (f.isFile() && /\.(graphqls?|gql)$/.test(f.name)) {
      try { found.push(g.parse(new g.Source(fs.readFileSync(name, "utf8"), name))); }
      catch (e) { if (/Unexpected <EOF>/.test(e.message)) continue; report(e); }
    }
  }
};
read(".");
const all = g.concatAST(found), pick = (want) => ({ kind: g.Kind.DOCUMENT, definitions: all.definitions.filter(want) });
const types = pick((d) => g.isTypeSystemDefinitionNode(d) || g.isTypeSystemExtensionNode(d)), queries = pick(g.isExecutableDefinitionNode);
// Servers and clients have directives of their own, and each file names its operations alone.
const left = [g.KnownDirectivesRule, g.UniqueOperationNamesRule, g.LoneAnonymousOperationRule, g.NoUnusedFragmentsRule];
const rules = (list) => list.filter((r) => !left.includes(r));
if (!failed && types.definitions.length) {
  try {
    let wrong = validateSDL(types, null, rules(specifiedSDLRules));
    if (!wrong.length) {
      const schema = g.buildASTSchema(types, { assumeValidSDL: true });
      wrong = g.validateSchema(schema);
      if (!wrong.length) wrong = g.validate(schema, queries, rules(g.specifiedRules));
    }
    wrong.forEach(report);
  } catch (e) { report(e); }
}
console.log(found.length + " file(s), " + types.definitions.length + " definition(s) of the schema, " + queries.definitions.length + " operation(s) and fragment(s)");
process.exit(failed ? 1 : 0);
`

// ---------- Groovy without Gradle or Maven: scripts and Jenkinsfiles ----------

type groovyDetector struct{}

func (groovyDetector) Name() string { return "groovy" }

func (groovyDetector) Detect(t Tree, dir string) (*Package, bool) {
	jvm := func(dir string) bool {
		return t.Exists(join(dir, "pom.xml")) || len(t.Glob(dir, "build.gradle*"))+len(t.Glob(dir, "settings.gradle*")) > 0
	}
	has := func(dir string) bool {
		if len(t.Glob(dir, "Jenkinsfile*"))+len(t.Glob(dir, "*.jenkinsfile")) > 0 {
			return true
		}
		scripts := len(t.Glob(dir, "*.groovy")) + len(t.Glob(dir, "vars/*.groovy")) // the second is a Jenkins library
		for at := dir; scripts > 0; at = path.Dir(at) {
			if jvm(at) {
				return false // which compiles them
			}
			if at == "." {
				return true
			}
		}
		return false
	}
	if !topmost(dir, has) {
		return nil, false
	}
	return &Package{Languages: []string{"groovy"}, Image: "groovy", Linters: []string{"groovy"},
		Checks: []Check{{Name: "groovy", Kind: KindLint, Run: `find . \( -name '.?*' -o -name node_modules -o -name build -o -name target \) -prune -o -type f \( -name '*.groovy' -o -name 'Jenkinsfile*' -o -name '*.jenkinsfile' \) -print0 | xargs -0 groovy -e '` + groovyCheck + `'`,
			Tiers: pc, Paths: []string{"**/*.groovy", "**/Jenkinsfile*", "**/*.jenkinsfile"}}}}, true
}

// groovyCheck reads each file as far as its grammar goes. Further needs the libraries it
// imports, which are Jenkins's or are named nowhere.
const groovyCheck = `
import org.codehaus.groovy.control.*
int bad = 0
args.each { name ->
  def unit = new CompilationUnit()
  unit.addSource(new File(name))
  try { unit.compile(Phases.CONVERSION) } catch (MultipleCompilationErrorsException e) {
    bad++
    e.errorCollector.errors.each {
      def why = it.properties.cause
      println(why instanceof org.codehaus.groovy.syntax.SyntaxException ? "$name:$why.line:$why.startColumn: error: $why.originalMessage" : "$name:1:1: error: $it")
    }
  }
}
println "${args.length} file(s), $bad with errors"
System.exit(bad ? 1 : 0)
`

// ---------- CloudFormation ----------

type cloudformationDetector struct{}

func (cloudformationDetector) Name() string { return "cloudformation" }

var cfnType = regexp.MustCompile(`(?m)^\s+["']?Type["']?\s*:\s*["']?AWS::\w+::\w+`)

// cfnTemplates are the names in dir that are templates of CloudFormation or SAM.
func cfnTemplates(t Tree, dir string) []string {
	var out []string
	for _, pattern := range []string{"*.yaml", "*.yml", "*.json", "*.template"} {
		for _, f := range t.Glob(dir, pattern) {
			if text := t.Read(f); has(text, "AWSTemplateFormatVersion") || strings.Contains(text, "Resources") && cfnType.MatchString(text) {
				out = append(out, below(dir, f))
			}
		}
	}
	return out
}

func (cloudformationDetector) Detect(t Tree, dir string) (*Package, bool) {
	files := cfnTemplates(t, dir)
	if len(files) == 0 || path.Base(dir) == "cdk.out" {
		return nil, false
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = shellArg(f)
	}
	p := &Package{Languages: []string{"cloudformation"}, PackageManagers: []string{"pip"}, Image: "python", Linters: []string{"cfn-lint"},
		Install: "python3 -m venv .cfn-lint-venv && .cfn-lint-venv/bin/pip install --quiet --disable-pip-version-check 'cfn-lint>=1,<2'",
		Checks:  []Check{{Name: "cfn-lint", Kind: KindLint, Run: ".cfn-lint-venv/bin/cfn-lint --format parseable --non-zero-exit-code warning -- " + strings.Join(names, " "), Tiers: pc, Paths: append(files, ".cfnlintrc*")}}}
	if slices.ContainsFunc(files, func(f string) bool { return strings.Contains(t.Read(join(dir, f)), "AWS::Serverless") }) {
		p.Frameworks = []string{"sam"}
	}
	return p, true
}

// ---------- Bicep ----------

type bicepDetector struct{}

func (bicepDetector) Name() string { return "bicep" }

var (
	bicepCLI = release{"bicep", "https://github.com/Azure/bicep/releases/download/v0.50.24/bicep-linux-%s",
		"x64", "34ed5bae619f0f3ed2a131ea8b297a4a7236ca848ff31118a36732b52885a01f", "arm64", "d14c0eca310fba0e57215b8b36c00f8e7bdd08cff82ed7ab30a749effc971f7d"}
	bicepRemote = regexp.MustCompile(`(?m)^\s*(?:module\s+\w+|using|extension)\s+'(?:br|ts)[:/]`)
)

func (bicepDetector) Detect(t Tree, dir string) (*Package, bool) {
	if !topmost(dir, func(dir string) bool { return len(t.Glob(dir, "*.bicep"))+len(t.Glob(dir, "bicepconfig.json")) > 0 }) {
		return nil, false
	}
	const bicep = "DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1 .probaci-tools/bicep " // the image has no tables of languages
	lint := Check{Name: "lint", Kind: KindLint, Run: bicep + "lint --no-restore --pattern './**/*.bicep'", Tiers: pc, Paths: []string{"**/*.bicep", "**/*.bicepparam", "**/bicepconfig.json"}}
	if slices.ContainsFunc(t.below(dir, "*.bicep"), func(f string) bool { return bicepRemote.MatchString(t.Read(f)) }) {
		lint.Run, lint.Network = strings.Replace(lint.Run, " --no-restore", "", 1), "registry"
	}
	return &Package{Languages: []string{"bicep"}, Image: "python", Linters: []string{"bicep"}, Formatters: []string{"bicep"}, Install: bicepCLI.fetch(),
		Checks: []Check{
			{Name: "format", Kind: KindFormat, Run: `find . -name '.?*' -prune -o -type f -name '*.bicep' -print0 | xargs -0 sh -c 'code=0
for f; do ` + bicep + `format --stdout "$f" > "$PROBACI_OUT/formatted" && diff -u "$f" "$PROBACI_OUT/formatted" || { echo "$f:1:1: error: not formatted as bicep format does it"; code=1; }; done
exit $code' sh`, Tiers: pc, Paths: []string{"**/*.bicep", "**/bicepconfig.json"}},
			lint,
		}}, true
}

// ---------- Nix ----------

type nixDetector struct{}

func (nixDetector) Name() string { return "nix" }

func (nixDetector) Detect(t Tree, dir string) (*Package, bool) {
	if !topmost(dir, func(dir string) bool { return len(t.Glob(dir, "*.nix")) > 0 }) {
		return nil, false
	}
	p := &Package{Languages: []string{"nix"}, PackageManagers: []string{"nix"}, Image: "nix", Linters: []string{"nix"}}
	// It reads files only, so it needs no store.
	p.Checks = []Check{{Name: "nix", Kind: KindLint, Run: `find . -name '.?*' -prune -o -type f -name '*.nix' -print0 | xargs -0 -n 1 nix-instantiate --parse --store dummy:// >/dev/null`, Tiers: pc, Paths: []string{"**/*.nix"}}}
	if t.Exists(join(dir, "flake.nix")) {
		if t.Exists(join(dir, "flake.lock")) {
			p.Lockfiles = []string{"flake.lock"}
		} else {
			p.Warnings = append(p.Warnings, "flake.nix has no flake.lock: each check takes the newest of its inputs")
		}
		p.Checks = append(p.Checks, Check{Name: "flake", Kind: KindTypecheck, Run: nixFlake, Tiers: pp, Network: "registry", Paths: []string{"**/*.nix", "flake.lock"}})
	}
	return p, true
}

// nixFlake evaluates every output of a flake and builds none. Its store is in the cache, as
// the image's own is read-only, and so are the inputs, which are too large for a home folder.
const nixFlake = `root="$HOME/.cache"; [ ! -w /cache ] || root=/cache
XDG_CACHE_HOME="$root" nix --extra-experimental-features 'nix-command flakes' --store "local?root=$root/nix-store" flake check --no-build --no-write-lock-file "path:$PWD"`

// ---------- Bazel ----------

type bazelDetector struct{}

func (bazelDetector) Name() string { return "bazel" }

var bazelisk = release{"bazelisk", "https://github.com/bazelbuild/bazelisk/releases/download/v1.31.0/bazelisk-linux-%s",
	"amd64", "37c6c243a5a0d2cb6a16a74012c108c47ae9eb5c0455251881e66e7f393a4ce1", "arm64", "202bd85dfd6b427187ffa0cf4892dbae7796ddd37a66f69c75519260492c4aaf"}

func (bazelDetector) Detect(t Tree, dir string) (*Package, bool) {
	file := ""
	for _, f := range []string{"MODULE.bazel", "WORKSPACE.bazel", "WORKSPACE"} {
		if t.Exists(join(dir, f)) {
			file = cmp.Or(file, f)
		}
	}
	if file == "" {
		return nil, false
	}
	p := &Package{Languages: []string{"starlark"}, PackageManagers: []string{"bazel"}, Image: "python-full", TestFrameworks: []string{"bazel test"}, VersionFiles: map[string]string{}, Install: bazelisk.fetch()}
	if t.Exists(join(dir, "MODULE.bazel.lock")) {
		p.Lockfiles = []string{"MODULE.bazel.lock"}
	}
	if v := firstLine(t.Read(join(dir, ".bazelversion"))); v != "" {
		p.VersionFiles[".bazelversion"] = v
	} else {
		p.Warnings = append(p.Warnings, "no .bazelversion: the newest Bazel is used")
	}
	p.Checks = []Check{{Name: "test", Kind: KindTest, Run: bazelTest, JUnit: "$PROBACI_OUT/bazel/*.xml", Tiers: pp, Network: "registry"}}
	return p, true
}

// bazelTest keeps what Bazel fetches and builds in the cache, and copies the report of each
// test of this run: all have the same name, and the folder has those of other runs too.
// Bazel exits 4 when it built everything and there was no test.
const bazelTest = `root="$HOME/.cache"; [ ! -w /cache ] || root=/cache
export BAZELISK_HOME="$root/bazelisk"
.probaci-tools/bazelisk --output_user_root="$root/bazel" test --test_output=errors --noshow_progress --color=no --build_event_json_file="$PROBACI_OUT/bazel.json" -- //...
code=$?
mkdir -p "$PROBACI_OUT/bazel"
echo '<testsuites></testsuites>' > "$PROBACI_OUT/bazel/0.xml"
grep -o '"uri":"file://[^"]*/test\.xml"' "$PROBACI_OUT/bazel.json" | sed 's|^"uri":"file://||; s|"$||' | sort -u | {
  n=0
  while IFS= read -r file; do n=$((n+1)); cp "$file" "$PROBACI_OUT/bazel/$n.xml"; done
}
.probaci-tools/bazelisk --output_user_root="$root/bazel" shutdown
[ "$code" -ne 4 ] || { echo 'probaci: this project has no Bazel test; everything was built'; code=0; }
exit $code`
