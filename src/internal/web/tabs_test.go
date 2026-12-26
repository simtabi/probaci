package web

import (
	"io/fs"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/testutil"
)

var (
	openPane = regexp.MustCompile(`class="tab-pane active" id="([a-z0-9-]+)"`)
	anyPane  = regexp.MustCompile(`class="tab-pane[^"]*" id="([a-z0-9-]+)"`)
	anyTab   = regexp.MustCompile(`data-bs-toggle="tab" data-bs-target="#([a-z0-9-]+)"`)
)

func ids(re *regexp.Regexp, page string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(page, -1) {
		out = append(out, m[1])
	}
	return out
}

// The server draws the tab that the address names, so tabs are links that work without the script.
func TestTheAddressOpensATab(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection+onePool)
	saw(t, running())
	b := signIn(t, newServer(t, false, project(t, conf)))
	id := b.run(url.Values{})
	pages := []string{"/runs/" + id, "/config", "/environment", "/licenses", "/runners", "/runners/health", "/runners/pools/fast", "/runners/" + aRunner}
	for _, path := range pages {
		first := b.get(path).Body.String()
		panes := ids(anyPane, first)
		if len(panes) < 2 || !slices.Equal(panes, ids(anyTab, first)) {
			t.Fatalf("%s has the panes %v for the tabs %v", path, panes, ids(anyTab, first))
		}
		usual := ids(openPane, first)
		if len(usual) != 1 {
			t.Errorf("%s opens %v", path, usual)
		}
		for _, one := range panes {
			page := b.get(path + "?tab=" + one).Body.String()
			if got := ids(openPane, page); !slices.Equal(got, []string{one}) || strings.Count(page, `active" id="tab-`) != 1 || !strings.Contains(page, `active" id="tab-`+one+`"`) {
				t.Errorf("%s?tab=%s opens %v", path, one, got)
			}
		}
		if got := ids(openPane, b.get(path+"?tab=nothing").Body.String()); !slices.Equal(got, usual) {
			t.Errorf("%s opens %v for an unknown tab", path, got)
		}
	}
}

func TestATabKeepsTheProjectAndNothingElse(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf), project(t, conf)))
	page := b.get("/config?project=1&other=x").Body.String()
	if !strings.Contains(page, `href="?project=1&amp;tab=server"`) || strings.Contains(page, "other=x") {
		t.Error("a tab loses the project, or keeps more than it")
	}
}

func TestRunsAreFilteredByTheirResult(t *testing.T) {
	testutil.Isolate(t)
	b := signIn(t, newServer(t, false, project(t, conf)))
	failed := b.run(url.Values{})
	passed := b.run(url.Values{"job": {"good"}})
	for tab, want := range map[string][2]bool{"all": {true, true}, "failed": {true, false}, "passed": {false, true}, "nothing": {true, true}} {
		page := b.get("/runs?tab=" + tab).Body.String()
		if got := [2]bool{strings.Contains(page, "/runs/"+failed+`"`), strings.Contains(page, "/runs/"+passed+`"`)}; got != want {
			t.Errorf("%s shows the failed and the passed run: %v", tab, got)
		}
		for name, n := range map[string]string{"All": "2", "Failed": "1", "Passed": "1"} {
			if !strings.Contains(page, ">"+name+`<span class="badge ms-2">`+n+"</span>") {
				t.Errorf("%s: the tab %s does not say %s", tab, name, n)
			}
		}
	}
}

// Tabler names every class that the pages use, but for the few in app.css.
func TestPagesUseOnlyClassesThatExist(t *testing.T) {
	css, _ := assetFS.ReadFile("assets/vendor/tabler/tabler.min.css")
	own, _ := assetFS.ReadFile("assets/app.css")
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`\.(-?[A-Za-z_][\w-]*)`).FindAllStringSubmatch(string(css)+string(own), -1) {
		known[m[1]] = true
	}
	files, _ := fs.Glob(templateFS, "templates/*.html")
	seen := 0
	for _, f := range files {
		raw, _ := templateFS.ReadFile(f)
		text := regexp.MustCompile(`\{\{[^}]*\}\}`).ReplaceAllString(string(raw), " ")
		for _, m := range regexp.MustCompile(`class="([^"]*)"`).FindAllStringSubmatch(text, -1) {
			for _, c := range strings.Fields(m[1]) {
				if seen++; !known[c] {
					t.Errorf("%s: no style has the class %s", f, c)
				}
			}
		}
	}
	if seen < 300 {
		t.Errorf("only %d classes read", seen)
	}
}

// pane is what the page draws from the pane id up to the one after it.
func pane(t *testing.T, page, id, next string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `" id="`+id+`"`)
	part, _, ended := strings.Cut(rest, `" id="`+next+`"`)
	if !ok || !ended {
		t.Fatalf("no pane %s before %s", id, next)
	}
	return part
}

func TestWhatNeedsALookComesFirst(t *testing.T) {
	testutil.Isolate(t)
	// Without its base branch, the guardrails job is an error with a reason and no failure.
	s := newServer(t, false, project(t, strings.Replace(conf, "base_branch: main", "base_branch: gone", 1)))
	b := signIn(t, s)
	id := b.run(url.Values{})
	wrong, quiet := 0, 0
	read := pane(t, b.get("/runs/"+id).Body.String(), "read", "jobs")
	for _, j := range s.record0(t, id).Jobs {
		bad := statusClass(j.Status) == "status-red"
		if bad {
			wrong++
			if len(j.Failures) == 0 {
				quiet++
			}
		}
		if strings.Contains(read, ">"+j.Name+"</h2>") != (bad || len(j.Failures)+len(j.Warnings) > 0) {
			t.Errorf("%s (%s) is in the wrong place", j.Name, j.Status)
		}
	}
	if wrong == 0 || quiet == 0 {
		t.Errorf("the run has %d failed jobs, %d without a message: too few to tell", wrong, quiet)
	}

	page := b.get("/environment?tab=fix").Body.String()
	fix, rest := pane(t, page, "fix", "all"), pane(t, page+`" id="end"`, "all", "end")
	todo := strings.Count(rest, `"status status-`) - strings.Count(rest, `"status status-green"`)
	if todo == 0 || strings.Count(fix, `"status status-`) != todo || strings.Contains(fix, "status-green") {
		t.Errorf("%d checks need a look, and %d are shown first", todo, strings.Count(fix, `"status status-`))
	}
}
