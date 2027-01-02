package detect_test

import (
	"slices"
	"testing"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/plan"
)

// runs says which test jobs a change of file leaves in.
func runs(t *testing.T, files map[string]string, file string) []string {
	t.Helper()
	_, jobs := generated(t, files)
	c := &config.Config{Version: 1}
	for _, j := range jobs {
		c.Jobs = append(c.Jobs, j)
	}
	items, err := plan.Select(c, plan.Request{Tier: "pre-push", ChangedOnly: true, Changed: []string{file}})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if !it.Skip && it.Job.Kind == "test" {
			out = append(out, it.Job.Name)
		}
	}
	slices.Sort(out)
	return out
}

func workspace(files map[string]string) map[string]string {
	all := map[string]string{"package.json": `{"name":"root","workspaces":["packages/*"]}`, "package-lock.json": "{}"}
	for _, name := range []string{"app", "ui", "core", "other"} {
		all["packages/"+name+"/package.json"] = `{"name":"@x/` + name + `","scripts":{"test":"x"}}`
	}
	for k, v := range files {
		all[k] = v
	}
	return all
}

func pkg(name, more string) string {
	return `{"name":"@x/` + name + `","scripts":{"test":"x"},` + more + `}`
}

func TestAChangeReachesEveryPackageThatUsesIt(t *testing.T) {
	t.Parallel()
	const app, ui = "packages/app:test", "packages/ui:test"
	const core = "packages/core:test"
	uiUsesCore := pkg("ui", `"dependencies":{"@x/core":"workspace:*"}`)
	for name, c := range map[string]struct {
		files map[string]string
		file  string
		want  []string
	}{
		"nothing uses it":        {nil, "packages/core/a.ts", []string{core}},
		"any version, by others": {map[string]string{"packages/ui/package.json": uiUsesCore, "packages/app/package.json": pkg("app", `"devDependencies":{"@x/ui":"^1.0.0"}`)}, "packages/core/a.ts", []string{app, core, ui}},
		"a peer":                 {map[string]string{"packages/app/package.json": pkg("app", `"peerDependencies":{"@x/core":"*"}`)}, "packages/core/a.ts", []string{app, core}},
		"another name for it":    {map[string]string{"packages/app/package.json": pkg("app", `"dependencies":{"c":"workspace:@x/core@*"}`)}, "packages/core/a.ts", []string{app, core}},
		"a folder":               {map[string]string{"packages/app/package.json": pkg("app", `"dependencies":{"c":"link:../core"}`)}, "packages/core/a.ts", []string{app, core}},
		"paths in tsconfig": {map[string]string{
			"tsconfig.base.json":        "{\n// the names\n\"compilerOptions\":{\"baseUrl\":\".\",\"paths\":{\"@lib/*\":[\"packages/*/src\"], \"shared\":[\"tools/shared.ts\"],},},}",
			"packages/app/src/index.ts": `const c = import('@lib/ui')`, "packages/ui/src/i.ts": "import '@lib/core'"}, "packages/core/a.ts", []string{app, core, ui}},
		"a file of no package": {map[string]string{"tsconfig.base.json": `{"compilerOptions":{"paths":{"shared":["tools/shared.ts"]}}}`, "tools/shared.ts": "", "packages/app/i.ts": "import x from 'shared'"},
			"tools/shared.ts", []string{app}},
		"a path":              {map[string]string{"packages/app/i.ts": `import x from "../core/a"; import y from "../../tools/b"`}, "packages/core/a.ts", []string{app, core}},
		"a path, unfinished":  {map[string]string{"packages/app/i.ts": `import y from "../../tools/b"`, "tools/b.ts": ""}, "tools/b.ts", []string{app}},
		"turbo, one task":     {map[string]string{"turbo.json": `{"tasks":{"@x/app#test":{"dependsOn":["^build","@x/core#build"]}}}`}, "packages/core/a.ts", []string{app, core}},
		"turbo, every task":   {map[string]string{"turbo.json": `{"pipeline":{"test":{"dependsOn":["@x/core#gen"]}}}`}, "packages/core/a.ts", []string{app, core, "packages/other:test", ui}},
		"turbo, in a package": {map[string]string{"turbo.json": "{}", "packages/app/turbo.json": `{"extends":["//"],"tasks":{"test":{"dependsOn":["@x/core#gen"]}}}`}, "packages/core/a.ts", []string{app, core}},
		"turbo, a file":       {map[string]string{"turbo.json": `{"globalDependencies":["conf/**","!conf/x"]}`, "conf/a": ""}, "conf/a", []string{app, core, "packages/other:test", ui}},
		"turbo, an input":     {map[string]string{"turbo.json": "{}", "packages/ui/turbo.json": `{"tasks":{"test":{"inputs":["$TURBO_ROOT$/conf/a"]}}}`}, "conf/a", []string{ui}},
		"nx, by name":         {map[string]string{"nx.json": "{}", "packages/core/project.json": `{"name":"heart"}`, "packages/app/project.json": `{"implicitDependencies":["heart","!ui"]}`}, "packages/core/a.ts", []string{app, core}},
		"nx, by tag":          {map[string]string{"nx.json": "{}", "packages/core/project.json": `{"tags":["base"]}`, "packages/app/package.json": pkg("app", `"nx":{"implicitDependencies":["tag:ba*"]}`)}, "packages/core/a.ts", []string{app, core}},
		"nx, a task":          {map[string]string{"nx.json": "{}", "packages/app/project.json": `{"targets":{"test":{"dependsOn":["^build",{"projects":["core"],"target":"gen"}]}}}`}, "packages/core/a.ts", []string{app, core}},
		"nx, no package.json": {map[string]string{"nx.json": "{}", "libs/z/project.json": `{"name":"z","implicitDependencies":["core"]}`, "packages/app/project.json": `{"implicitDependencies":["z"]}`}, "packages/core/a.ts", []string{app, core}},
		"nx, a file":          {map[string]string{"nx.json": `{"namedInputs":{"default":["{projectRoot}/**/*","{workspaceRoot}/conf/a"]}}`}, "conf/a", []string{app, core, "packages/other:test", ui}},
	} {
		if got := runs(t, workspace(c.files), c.file); !slices.Equal(got, c.want) {
			t.Errorf("%s: a change of %s runs %v, want %v", name, c.file, got, c.want)
		}
	}
}
