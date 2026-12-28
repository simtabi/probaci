package detect

import (
	"encoding/xml"
	"regexp"
	"strings"
)

// gradlePlugins are the format and lint plugins of Gradle, with the tasks each adds. SpotBugs
// is left to the check task, which runs it: it reads compiled code, so it is no faster alone.
var gradlePlugins = []struct {
	name, tasks string
	ids         []string
}{
	{"spotless", "spotlessCheck", []string{"com.diffplug.spotless"}},
	{"ktlint", "ktlintCheck", []string{"org.jlleitschuh.gradle.ktlint"}},
	{"kotlinter", "lintKotlin", []string{"org.jmailen.kotlinter"}},
	{"detekt", "detekt", []string{"io.gitlab.arturbosch.detekt", "dev.detekt"}},
	{"checkstyle", "checkstyleMain checkstyleTest", []string{"checkstyle"}},
	{"spotbugs", "", []string{"com.github.spotbugs"}},
}

var (
	// Lines that name a plugin and do not apply it.
	gradleOnlyNamed = regexp.MustCompile(`(?m)^.*(?:\bapply\s*\(?\s*false\b|\bwithId\s*\(|\bhasPlugin\s*\().*$`)
	gradleCatalog   = regexp.MustCompile(`(?m)^\s*([A-Za-z][\w-]*)\s*=\s*(?:\{[^}\n]*\bid\s*=\s*"([^"]+)"|"([^":]+):)`)
)

// gradleLinters adds one job for all of them, as most of its time is Gradle's own start. The
// check task runs them too, after the tests; this says so before a commit.
func gradleLinters(t Tree, dir, settings string, p *Package) {
	var build strings.Builder
	for _, m := range append([]string{"."}, gradleModules(settings)...) {
		for _, f := range []string{"build.gradle", "build.gradle.kts"} {
			build.WriteString(t.Read(join(join(dir, m), f)) + "\n")
		}
	}
	text := gradleOnlyNamed.ReplaceAllString(gradleOther.ReplaceAllString(build.String(), ""), "")
	aliases := map[string][]string{} // by the plugin's id
	if _, plugins, ok := strings.Cut(t.Read(join(dir, "gradle/libs.versions.toml")), "[plugins]"); ok {
		plugins, _, _ = strings.Cut(plugins, "\n[")
		for _, m := range gradleCatalog.FindAllStringSubmatch(plugins, -1) {
			id := m[2] + m[3]
			aliases[id] = append(aliases[id], strings.NewReplacer("-", ".", "_", ".").Replace(m[1]))
		}
	}
	applied := func(id string) bool {
		if strings.Contains(text, `"`+id+`"`) || strings.Contains(text, `'`+id+`'`) {
			return true
		}
		for _, a := range aliases[id] {
			if regexp.MustCompile(`\blibs\.plugins\.` + regexp.QuoteMeta(a) + `\s*\)`).MatchString(text) {
				return true
			}
		}
		// Gradle's own ones need no quotes in Kotlin.
		return !strings.Contains(id, ".") && regexp.MustCompile("(?m)(?:^|[{;])[ \\t]*`?"+id+"`?[ \\t]*(?:[;}]|$)").MatchString(text)
	}
	var tasks []string
	for _, g := range gradlePlugins {
		used := false
		for _, id := range g.ids {
			used = used || applied(id)
		}
		if !used {
			continue
		}
		p.Linters = append(p.Linters, g.name)
		switch {
		case g.name == "spotless" && strings.Contains(text, "ratchetFrom"):
			p.Warnings = append(p.Warnings, ratchet)
		case g.name == "checkstyle" && contains(p.Frameworks, "android"): // which has no such tasks
		case g.tasks != "":
			tasks = append(tasks, g.tasks)
		}
	}
	if len(tasks) > 0 {
		gw := "gradle"
		if t.Exists(join(dir, "gradlew")) {
			gw = "./gradlew"
		}
		p.Checks = append(p.Checks, Check{Name: "lint", Kind: KindLint, Run: gw + " --no-daemon --continue " + strings.Join(tasks, " "), Tiers: pc, Network: "registry", // each fetches its own tool
			Paths: []string{"**/*.java", "**/*.kt", "**/*.kts", "**/*.gradle", "config/**", ".editorconfig"}})
	}
}

// ratchet is why a job for Spotless is missing.
const ratchet = "Spotless compares with a branch (ratchetFrom), and a job has no Git history: run it yourself"

// mavenLinters adds a job for each plugin that the project sets up and no phase runs. One
// that a phase runs is part of verify already, with settings a job of its own might not see.
func mavenLinters(t Tree, dir, pom string, p *Package) {
	var project struct {
		Plugins []struct {
			Artifact   string     `xml:"artifactId"`
			Executions []struct{} `xml:"executions>execution"`
			Config     struct {
				Text string `xml:",innerxml"`
			} `xml:"configuration"`
		} `xml:"build>plugins>plugin"`
	}
	dec := xml.NewDecoder(strings.NewReader(pom))
	dec.Strict, dec.Entity = false, xml.HTMLEntity
	_ = dec.Decode(&project) // what a broken file has before the fault counts
	mvn := "mvn"
	for _, c := range p.Checks {
		if c.Name == "verify" {
			mvn = firstWord(c.Run)
		}
	}
	for _, pl := range project.Plugins {
		c := Check{Kind: KindLint, Tiers: pc, Network: "registry", Paths: []string{"**/*.java", "**/*.kt", "**/pom.xml", "**/*.xml"}}
		switch pl.Artifact {
		case "maven-checkstyle-plugin":
			// Without a file of rules it applies Sun's, which hardly any project keeps to.
			if !strings.Contains(pl.Config.Text, "<configLocation>") && !strings.Contains(pom, "<checkstyle.config.location>") {
				continue
			}
			c.Name, c.Run = "checkstyle", "checkstyle:check"
		case "spotless-maven-plugin":
			if strings.Contains(pl.Config.Text, "<ratchetFrom>") {
				p.Warnings = append(p.Warnings, ratchet)
				continue
			}
			c.Name, c.Run, c.Kind = "spotless", "spotless:check", KindFormat
		case "spotbugs-maven-plugin":
			c.Name, c.Run, c.Tiers = "spotbugs", "compile spotbugs:check", pp
		case "ktlint-maven-plugin":
			c.Name, c.Run = "ktlint", "ktlint:check"
		case "detekt-maven-plugin":
			c.Name, c.Run = "detekt", "detekt:check"
		default:
			continue
		}
		p.Linters = append(p.Linters, c.Name)
		if len(pl.Executions) == 0 {
			c.Run = mvn + " -B -q " + c.Run
			p.Checks = append(p.Checks, c)
		}
	}
}
