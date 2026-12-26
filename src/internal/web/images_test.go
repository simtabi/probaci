package web

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/simtabi/probaci/src/internal/doctor"
	"github.com/simtabi/probaci/src/internal/fleet"
	"github.com/simtabi/probaci/src/internal/testutil"
)

const (
	baseImage = `{"name":"probaci-base","vm":"ID-1","system":"ubuntu","processor":"arm64","made":true,"only":["github"],"languages":false,"parts":[{"kind":"runner","id":"github","version":"1.0.0"}],"built":"2026-12-25T10:00:00Z","by":"dev"}`
	labImage  = `{"name":"lab","vm":"ID-2","processor":"arm64","made":false,"only":["gitlab"],"languages":false,"parts":[{"kind":"runner","id":"gitlab","version":"19.7.0"}],"built":"2026-12-25T10:00:00Z","by":"dev"}`
)

// vmpalSays puts a vmpal on the PATH that lists these VMs, notes what it is asked, and does nothing.
func vmpalSays(t *testing.T, vms string) (asked func() string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nd=$(dirname \"$0\")\necho \"$*\" >> \"$d/argv\"\ncase \"$1\" in\nlist) echo '{\"vms\":[" + vms + "]}' ;;\ninfo) echo '{\"id\":\"ID-1\",\"guest\":\"linux\",\"state\":\"stopped\"}' ;;\ncreate) echo 'no network' >&2; exit 1 ;;\nesac\n"
	for _, name := range []string{"vmpal", "vmpal.exe"} { // Windows finds it by the second, and cannot start it
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	was := doctor.FreeBytes
	t.Cleanup(func() { doctor.FreeBytes = was })
	doctor.FreeBytes = func(string) (uint64, bool) { return 100 << 30, true }
	return func() string {
		raw, _ := os.ReadFile(filepath.Join(dir, "argv"))
		return string(raw)
	}
}

func written(t *testing.T, files map[string]string) {
	t.Helper()
	testutil.Write(t, filepath.Join(os.Getenv("PROBACI_CONFIG_DIR"), "images"), files)
}

const bothVMs = `{"id":"ID-1","name":"probaci-base","guest":"linux","state":"stopped"},{"id":"ID-2","name":"lab","guest":"linux","state":"running"}`

func TestTheImagesAreDrawn(t *testing.T) {
	testutil.Isolate(t)
	vmpalSays(t, bothVMs)
	b := signIn(t, newServer(t, false, project(t, conf)))
	has := func(what string, words ...string) string {
		t.Helper()
		w := b.get("/runners/images")
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, "style=") {
			t.Errorf("%s: %d, or inline code", what, w.Code)
		}
		for _, word := range words {
			if !strings.Contains(body, word) {
				t.Errorf("%s: %q is missing", what, word)
			}
		}
		return body
	}
	has("none", "No image yet", "probaci runners image build")
	written(t, map[string]string{"probaci-base.json": baseImage, "lab.json": labImage})
	body := has("two", "github 1.0.0", "outdated", "This probaci has other versions", "not shut down", "probaci runners vm prepare &#34;lab&#34;", "probaci runners image refresh &#34;probaci-base&#34;")
	if strings.Contains(body, `action="/runners/images`) {
		t.Error("a change is offered without --manage-runners")
	}
	written(t, map[string]string{"work/last.json": `{"image":"new","doing":"build","steps":["making the VM","<b>installing"],"started":"2026-12-25T10:00:00Z","ended":"2026-12-25T10:01:00Z","error":"no space\u001b[31m left","pid":1}`})
	has("failed", "failed", "&lt;b&gt;installing", "no space")
	written(t, map[string]string{"probaci-base.json": "{"})
	has("unreadable", "Your images cannot be read")
}

func TestImagesAreChangedFromTheirPage(t *testing.T) {
	testutil.Isolate(t)
	asked := vmpalSays(t, bothVMs)
	setup(t, oneConnection)
	written(t, map[string]string{"probaci-base.json": baseImage, "lab.json": labImage})
	b := managing(t)
	for _, want := range []string{`action="/runners/images"`, `action="/runners/images/probaci-base/refresh"`, `action="/runners/images/probaci-base/remove"`} {
		if !strings.Contains(b.get("/runners/images").Body.String(), want) {
			t.Errorf("%s is missing", want)
		}
	}
	if strings.Contains(b.get("/runners/images").Body.String(), "/runners/images/lab/") {
		t.Error("a VM of the user's can be replaced or removed")
	}
	for name, form := range map[string]url.Values{
		"cannot be the name":         {"name": {"--force"}, "system": {"ubuntu-arm64"}, "with-github": {"on"}},
		"Choose one of the systems":  {"name": {"one"}, "system": {"macos-x64"}, "with-github": {"on"}},
		"Choose at least one runner": {"name": {"one"}, "system": {"ubuntu-arm64"}},
		"the browser may not set":    {"name": {"one"}, "system": {"ubuntu-arm64"}, "with-github": {"on"}, "processor": {"x64"}},
	} {
		if w := b.post("/runners/images", form); w.Code != 400 || !strings.Contains(w.Body.String(), name) {
			t.Errorf("%v: %d, not %q", form, w.Code, name)
		}
	}
	if strings.Contains(asked(), "create") {
		t.Errorf("something was made: %s", asked())
	}
	for _, path := range []string{"/runners/images/lab/refresh", "/runners/images/lab/remove"} {
		if w := b.post(path, url.Values{}); w.Code != 400 || !strings.Contains(w.Body.String(), "did not make") {
			t.Errorf("%s: %d", path, w.Code)
		}
	}

	if w := b.post("/runners/images", url.Values{"name": {"one"}, "system": {"windows-x64"}, "with-gitlab": {"on"}, "with-github": {"on"}}); w.Code != 303 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b.s.live.wg.Wait()
	if !strings.Contains(asked(), "create download:windowsIntel --name one ") {
		t.Errorf("%s", asked())
	}
	if work, err := fleet.LastWork(); err != nil || work.Image != "one" || !strings.Contains(work.Error, "no network") {
		t.Errorf("%+v %v", work, err)
	}
	if body := b.get("/runners/images").Body.String(); !strings.Contains(body, "no network") {
		t.Error("the page does not say why it failed")
	}

	if w := b.post("/runners/images/probaci-base/remove", url.Values{}); w.Code != 303 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	b.s.live.wg.Wait()
	if !strings.HasSuffix(strings.TrimSpace(asked()), "delete probaci-base") {
		t.Errorf("%s", asked())
	}
	if all, _ := fleet.Images(); slices.ContainsFunc(all, func(i fleet.VMImage) bool { return i.Name == "probaci-base" }) {
		t.Error("it is still written down")
	}
}

func TestAPoolIsGivenAnImageThatIsKnown(t *testing.T) {
	testutil.Isolate(t)
	setup(t, oneConnection)
	written(t, map[string]string{"lab.json": labImage, "big.json": strings.Replace(baseImage, "probaci-base", "big", 1)})
	b := managing(t)
	page := b.get("/runners/new-pool").Body.String()
	if !strings.Contains(page, `<option value="big">`) || strings.Contains(page, `value="lab"`) { // lab has no runner of GitHub's
		t.Error("the images are not offered as they should be")
	}
	form := func(name, vm string) url.Values {
		return url.Values{"name": {name}, "on": {"widgets"}, "labels": {"linux"}, "min": {"0"}, "max": {"1"}, "cpus": {"1"}, "memory": {"1"}, "minutes": {"30"}, "backend": {"vm"}, "vm": {vm}}
	}
	for _, vm := range []string{"lab", "my own vm"} {
		if w := b.post("/runners/new-pool", form("first", vm)); w.Code != 400 {
			t.Errorf("%s: %d", vm, w.Code)
		}
	}
	if w := b.post("/runners/new-pool", form("first", "big")); w.Code != 303 {
		t.Fatalf("%d", w.Code)
	}
	if p := pools(t); len(p) != 1 || p[0].VM != "big" {
		t.Errorf("%+v", p)
	}
}

func TestWorkOnAnImageReachesTheBrowser(t *testing.T) {
	testutil.Isolate(t)
	written(t, map[string]string{"lab.json": labImage})
	s := newServer(t, false, project(t, conf))
	now := time.Now().UTC().Format(time.RFC3339)
	written(t, map[string]string{"work/last.json": `{"image":"new","doing":"build","steps":["making"],"started":"` + now + `","pid":` + strconv.Itoa(os.Getpid()) + `}`})
	d := s.imagesNow(t.Context())
	if !d.Work.Running() || d.Summary != "making" || len(d.Rows) != 1 {
		t.Errorf("%+v", d)
	}
}
