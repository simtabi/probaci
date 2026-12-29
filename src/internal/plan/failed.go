package plan

import (
	"regexp"
	"slices"
	"strings"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/report"
)

// most is how many failed tests are named one by one. With more, a job runs whole.
const most = 50

var (
	// oneCommand is a command without another one before, behind or in it.
	oneCommand = regexp.MustCompile("^[^\\n;&|<>(){}`#]+$")
	// testTool is a test tool at the start of a command, behind variables and what starts it.
	testTool = regexp.MustCompile(`^(?:\w+=\S*\s+)*(?:(?:npx|pnpm|yarn|bunx|npm|exec|uv|poetry|pipenv|run|python3?|php|-m|--no-install|--no|--)\s+)*(?:\./)?(?:vendor/bin/|node_modules/\.bin/)?(go test|pytest|vitest run|jest|pest|phpunit)(?:\s|$)`)
	// chosenTests is an option by which the command itself leaves tests out, or behind which
	// no other option can stand.
	chosenTests = regexp.MustCompile(`\s(?:-run|-skip|-args|-k|-t|--testNamePattern|--filter|--exclude-filter|--grep|--)(?:[\s=]|$)`)
	goTest      = regexp.MustCompile(`^(.+?)/((?:Test|Fuzz|Example)[^/]*)`)
	identifier  = regexp.MustCompile(`^\w+$`)
	plainPath   = regexp.MustCompile(`^[\w./@-]+$`)
	notWord     = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

// failedTests are the tests a job failed in, or nil when it failed in anything else too.
func failedTests(j report.JobResult) []string {
	if j.Status != report.StatusFail || len(j.Failures) == 0 {
		return nil
	}
	for _, f := range j.Failures {
		if f.Test == "" {
			return nil // it did not build, or crashed: no name says what to run
		}
	}
	var out []string
	for _, t := range j.Tests {
		if t.Status == report.StatusFail {
			out = append(out, t.Name)
		}
	}
	if len(out) > most {
		return nil
	}
	return out
}

// onlyTests returns a job's command so that it runs these tests, or "" when it is not a
// plain call of a test tool known here. It may run more than those, never fewer: the
// runner checks that each of them ran, and runs the whole job when one did not.
func onlyTests(j config.Job, tests []string) string {
	run := strings.TrimSpace(j.Run)
	m := testTool.FindStringSubmatchIndex(run)
	if len(tests) == 0 || m == nil || !oneCommand.MatchString(run) || chosenTests.MatchString(run[m[3]:]) {
		return ""
	}
	var names, files []string
	add := func(l *[]string, s string) {
		if !slices.Contains(*l, s) {
			*l = append(*l, s)
		}
	}
	tool, rest := run[m[2]:m[3]], run[m[3]:]
	for _, t := range tests {
		if strings.ContainsAny(t, "\n\r\x00") {
			return ""
		}
		group, name, ok := strings.Cut(t, "::")
		if !ok {
			group, name = "", t
		}
		switch tool {
		case "go test":
			g := goTest.FindStringSubmatch(t)
			if g == nil || !plainPath.MatchString(g[1]) {
				return ""
			}
			add(&files, g[1])
			add(&names, g[2])
		case "pytest":
			name, _, _ = strings.Cut(name, "[")
			if !identifier.MatchString(name) || name == "and" || name == "or" || name == "not" {
				return ""
			}
			add(&names, name)
		case "vitest run":
			// The tool joins the names of the groups with a space, its report with this sign.
			add(&names, strings.ReplaceAll(regexp.QuoteMeta(name), " > ", ".*"))
			if plainPath.MatchString(group) && !strings.HasPrefix(group, "-") {
				add(&files, group)
			}
		case "jest":
			add(&names, regexp.QuoteMeta(name))
		default: // pest and phpunit: a test is a method, whose name Pest makes from the text
			name, _, _ = strings.Cut(name, " with ")
			add(&names, strings.Trim(notWord.ReplaceAllString(name, ".+"), ".+"))
		}
	}
	if slices.Contains(names, "") {
		return ""
	}
	head := run[:m[3]]
	switch tool {
	case "go test":
		if strings.Count(rest, "./...") == 1 && strings.HasSuffix(rest, " ./...") {
			rest = strings.TrimSuffix(rest, "./...") + strings.Join(files, " ")
		}
		return head + " -run '^(" + strings.Join(names, "|") + ")$'" + rest
	case "pytest":
		return run + " -k '" + strings.Join(names, " or ") + "'"
	case "vitest run":
		return head + strings.Join(append([]string{""}, files...), " ") + rest + " -t " + quote(strings.Join(names, "|"))
	case "jest":
		return run + " -t " + quote(strings.Join(names, "|"))
	}
	return run + " --filter " + quote("/("+strings.Join(names, "|")+")/")
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
