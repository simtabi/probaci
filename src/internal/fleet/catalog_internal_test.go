package fleet

import (
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheCatalogIsComplete(t *testing.T) {
	sum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	word := regexp.MustCompile(`^[a-z]+$`)
	ids, sums, runners := map[string]bool{}, map[string]bool{}, 0
	for _, it := range Catalog() {
		if !word.MatchString(it.ID) || ids[it.ID] || it.Name == "" || it.Licence == "" || it.Says == "" || !slices.Contains([]string{"runner", "tool", "language"}, it.Kind) {
			t.Errorf("%+v", it)
		}
		ids[it.ID] = true
		if it.Kind == "runner" {
			runners++
		}
		for _, arch := range Processors {
			f := it.Files[arch]
			u, err := url.Parse(f.URL)
			if err != nil || u.Scheme != "https" || !strings.Contains(f.URL, it.Version) || !sum.MatchString(f.SHA256) || sums[f.SHA256] {
				t.Errorf("%s for %s: %+v", it.ID, arch, f)
			}
			sums[f.SHA256] = true
			// These words go into a script that runs as root.
			if strings.ContainsAny(f.URL+it.Version+it.Take+it.Says, "'\"`$;&|<>\\\n") {
				t.Errorf("%s could change the script", it.ID)
			}
		}
	}
	if runners != 7 || len(ids) < 16 {
		t.Errorf("%d runners among %d", runners, len(ids))
	}
}

func TestAChoiceTakesWhatItNames(t *testing.T) {
	names := func(c Choice) string {
		var out []string
		for _, it := range c.Items() {
			if it.Kind != "tool" {
				out = append(out, it.ID)
			}
		}
		return strings.Join(out, " ")
	}
	for want, c := range map[string]Choice{
		"github gitlab gitea forgejo buildkite azure woodpecker":         {},
		"github gitlab gitea forgejo buildkite azure woodpecker go node": {Languages: true},
		"gitlab forgejo": {Only: []string{"forgejo", "gitlab"}},
	} {
		if got := names(c); got != want {
			t.Errorf("%+v takes %q", c, got)
		}
	}
	if _, err := (Choice{Only: []string{"jenkins"}}).Script(); err == nil || !strings.Contains(err.Error(), "woodpecker") {
		t.Errorf("an unknown runner: %v", err)
	}
}

func TestTheScriptChecksWhatItDownloads(t *testing.T) {
	script, err := Choice{Only: []string{"gitlab"}, Languages: true}.Script()
	if err != nil || strings.Contains(script, "@") && regexp.MustCompile(`@[A-Z]+@`).MatchString(script) {
		t.Fatalf("something is not filled in: %v", err)
	}
	for _, it := range (Choice{Only: []string{"gitlab"}, Languages: true}).Items() {
		for _, arch := range Processors {
			if !strings.Contains(script, it.Files[arch].URL+" \\\n      "+it.Files[arch].SHA256+"\n") {
				t.Errorf("%s for %s is not there with its checksum", it.ID, arch)
			}
		}
	}
	if strings.Contains(script, "Runner.Listener") || !strings.Contains(script, `languages="yes"`) {
		t.Error("the choice is not kept")
	}
	fetched, checked := strings.Index(script, "curl -fsSL"), strings.Index(script, "| sha256sum -c -")
	if fetched < 0 || checked < fetched || strings.Index(script, "tar -xzf") < checked || strings.Index(script, "install -m 0755") < checked {
		t.Error("something is unpacked before it is checked")
	}
	// Ubuntu's own updates hold apt's lock for some time after each start, of a clone too.
	if off := strings.Index(script, "systemctl mask --now apt-daily.timer apt-daily-upgrade.timer apt-daily.service"); off < 0 || off > strings.Index(script, "apt-get update") {
		t.Error("Ubuntu's own updates are not turned off before apt is used")
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		c := exec.Command(bash, "-n")
		c.Stdin = strings.NewReader(script)
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
	}
}
