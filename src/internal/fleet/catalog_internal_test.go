package fleet

import (
	"github.com/simtabi/probaci/src/internal/testutil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheCatalogIsComplete(t *testing.T) {
	sum := regexp.MustCompile(`^[0-9a-f]{64}$`)
	word := regexp.MustCompile(`^[a-z]+$`)
	ids, sums, runners, targets := map[string]bool{}, map[string]string{}, 0, map[string]bool{}
	for _, s := range Systems {
		for p := range s.From {
			targets[s.Guest+"-"+p] = true
		}
	}
	for _, it := range Catalog() {
		if !word.MatchString(it.ID) || ids[it.ID] || it.Name == "" || it.Licence == "" || it.Says == "" || !slices.Contains([]string{"runner", "tool", "language"}, it.Kind) {
			t.Errorf("%+v", it)
		}
		ids[it.ID] = true
		if it.Kind == "runner" {
			runners++
		}
		if len(it.Files) == 0 {
			t.Errorf("%s has no files", it.ID)
		}
		for arch, f := range it.Files {
			if !targets[arch] {
				t.Errorf("%s is for %s, which no image is", it.ID, arch)
			}
			u, err := url.Parse(f.URL)
			if err != nil || u.Scheme != "https" || !strings.Contains(f.URL, it.Version) || !sum.MatchString(f.SHA256) || sums[f.SHA256] != "" && sums[f.SHA256] != f.URL {
				t.Errorf("%s for %s: %+v", it.ID, arch, f)
			}
			sums[f.SHA256] = f.URL
			// These words go into a script that runs as root.
			if strings.ContainsAny(f.URL+it.Version+it.Take+it.Says, "'\"`$;&|<>\\\n") {
				t.Errorf("%s could change the script", it.ID)
			}
		}
	}
	if runners != 8 || len(ids) < 16 {
		t.Errorf("%d runners among %d", runners, len(ids))
	}
}

func TestEachSystemGetsTheRunnersThereAre(t *testing.T) {
	for want, on := range map[string]string{
		"github gitlab gitea forgejo buildkite azure woodpecker circleci": "linux-arm64 linux-x64",
		"github gitlab gitea buildkite azure woodpecker circleci":         "macos-arm64",
		"github gitlab gitea buildkite azure woodpecker":                  "windows-x64",
		"github gitlab gitea buildkite azure":                             "windows-arm64",
	} {
		for _, target := range strings.Fields(on) {
			guest, processor, _ := strings.Cut(target, "-")
			got, tools := []string{}, 0
			for _, it := range (Choice{}).Items(guest, processor) {
				if it.Kind == "runner" {
					got = append(got, it.ID)
				} else {
					tools++
				}
			}
			if strings.Join(got, " ") != want || tools < 7 {
				t.Errorf("%s gets %v and %d tools", target, got, tools)
			}
		}
	}
	lacks := map[string]string{}
	for _, it := range Catalog() {
		if it.Kind == "runner" && it.Lacks() != "" {
			lacks[it.ID] = it.Lacks()
		}
	}
	if len(lacks) != 3 || lacks["circleci"] != "Windows" || lacks["forgejo"] != "Windows or macOS" || lacks["woodpecker"] != "Windows on arm64" {
		t.Errorf("%v", lacks)
	}
}

// The same script serves four systems, so each has to have its way through it.
func TestTheLinuxScriptKnowsBothPackageManagers(t *testing.T) {
	script, err := (Choice{}).Script("linux")
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"\nwith_apt() {", "\nwith_dnf() {", "\nwith_pacman() {", "pacman -Q", "iptables-nft docker-ce-cli", "\n\"with_$manager\"\n", "dpkg-query -W", "rpm -q --qf", "https://download.docker.com/linux/$system/docker-ce.repo"} {
		if !strings.Contains(script, part) {
			t.Errorf("the script has no %q", part)
		}
	}
	// What suites ask for: a database in a file, what builds a PHP extension, and PHP's own.
	for _, part := range []string{
		"python3-venv sqlite3 autoconf automake file sudo", "unzip xz zip tar findutils gcc gcc-c++ make autoconf automake file sqlite sudo",
		"findutils base-devel sqlite sudo", "php-curl php-mbstring php-xml php-zip php-sqlite3 php-bcmath php-intl",
		"php-mbstring php-xml php-pecl-zip php-pdo php-bcmath php-intl", "php composer php-sqlite",
	} {
		if !strings.Contains(script, part) {
			t.Errorf("the script has no %q", part)
		}
	}
	from := map[string]string{}
	for _, name := range []string{"ubuntu", "centos"} {
		for processor, id := range system(name).From {
			if other := from[id]; other != "" {
				t.Errorf("%s for %s is installed from %s, as %s is", name, processor, id, other)
			}
			from[id] = name
		}
		if GuestOf(name) != "linux" || system(name).From["arm64"] == "" || system(name).From["x64"] == "" {
			t.Errorf("%s: %+v", name, system(name))
		}
	}
}

func TestAChoiceTakesWhatItNames(t *testing.T) {
	names := func(c Choice) string {
		var out []string
		for _, it := range c.Items("linux", "arm64") {
			if it.Kind != "tool" {
				out = append(out, it.ID)
			}
		}
		return strings.Join(out, " ")
	}
	for want, c := range map[string]Choice{
		"github gitlab gitea forgejo buildkite azure woodpecker circleci":         {},
		"github gitlab gitea forgejo buildkite azure woodpecker circleci go node": {Languages: true},
		"gitlab forgejo": {Only: []string{"forgejo", "gitlab"}},
	} {
		if got := names(c); got != want {
			t.Errorf("%+v takes %q", c, got)
		}
	}
	if err := (Choice{Only: []string{"jenkins"}}).check("linux", "x64"); err == nil || !strings.Contains(err.Error(), "woodpecker") {
		t.Errorf("an unknown runner: %v", err)
	}
}

func TestTheScriptChecksWhatItDownloads(t *testing.T) {
	script, err := Choice{Only: []string{"gitlab"}, Languages: true}.Script("linux")
	if err != nil || strings.Contains(script, "@") && regexp.MustCompile(`@[A-Z]+@`).MatchString(script) {
		t.Fatalf("something is not filled in: %v", err)
	}
	for _, it := range (Choice{Only: []string{"gitlab"}, Languages: true}).Items("linux", "arm64") {
		for _, arch := range Processors {
			if !strings.Contains(script, it.Files["linux-"+arch].URL+" \\\n      "+it.Files["linux-"+arch].SHA256+"\n") {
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

// One lost name lookup must not throw away an image that took ten minutes: curl's --retry
// alone leaves that out.
func TestEveryDownloadIsTriedAgain(t *testing.T) {
	for _, guest := range []string{"linux", "macos", "windows"} {
		script, err := Choice{Languages: true}.Script(guest)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for line := range strings.Lines(script) {
			if !strings.Contains(line, " -fsSL ") {
				continue
			}
			if n++; !strings.Contains(line, " --retry 5 --retry-all-errors ") {
				t.Errorf("%s: %s", guest, line)
			}
		}
		if n == 0 {
			t.Errorf("no download was found for %s", guest)
		}
	}
}

// The other two systems get what they download with its checksum too, and check it first.
func TestTheOtherScriptsCheckWhatTheyDownload(t *testing.T) {
	for guest, want := range map[string]struct {
		next, fetch, check string
		unpack             []string
	}{
		"macos":   {" \\\n      ", "curl -fsSL", "| shasum -a 256 -c -", []string{"tar -xzf", `install -m 0755 "$file"`}},
		"windows": {" `\n      ", "run curl.exe -fsSL", "Get-FileHash -Algorithm SHA256", []string{"tar.exe -xf", "Copy-Item -Force $file", "Start-Process $file"}},
	} {
		script, err := Choice{Languages: true}.Script(guest)
		if err != nil || regexp.MustCompile(`@[A-Z]+@`).MatchString(script) {
			t.Fatalf("%s: something is not filled in: %v", guest, err)
		}
		n := 0
		for _, processor := range Processors {
			for _, it := range (Choice{Languages: true}).Items(guest, processor) {
				n++
				f := it.Files[guest+"-"+processor]
				if !strings.Contains(script, f.URL+want.next+f.SHA256+"\n") {
					t.Errorf("%s for %s is not in the script for %s with its checksum", it.ID, processor, guest)
				}
			}
		}
		if n < 15 {
			t.Errorf("only %d things for %s", n, guest)
		}
		fetched, checked := strings.Index(script, want.fetch), strings.Index(script, want.check)
		if fetched < 0 || checked < fetched {
			t.Errorf("%s does not check what it downloads", guest)
		}
		for _, u := range want.unpack {
			if strings.Index(script, u) < checked {
				t.Errorf("%s: %q comes before the check, or not at all", guest, u)
			}
		}
		if strings.IndexFunc(script, func(r rune) bool { return r > 126 }) >= 0 {
			t.Errorf("the script for %s is not ASCII", guest)
		}
	}
	script, _ := Choice{}.Script("macos")
	if bash, err := exec.LookPath("bash"); err == nil {
		c := exec.Command(bash, "-n")
		c.Stdin = strings.NewReader(script)
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
	}
	// The password of the VM's account is gone before anything is downloaded.
	if gone := strings.Index(script, `rm -f "$HOME/probaci-password"`); gone < 0 || gone > strings.Index(script, "curl ") {
		t.Error("the password stays in the VM")
	}
	if _, err := (Choice{}).Script("plan9"); err == nil {
		t.Error("there is a script for another system")
	}
}

// macOS 27 says it looks for updates whatever is set, so the script has to go by the
// settings that fetch and install them, and stop when macOS keeps one of them on.
func TestTheMacOSScriptTurnsUpdatesOff(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Log("there is no bash here")
		return
	}
	script, _ := Choice{}.Script("macos")
	_, part, begins := strings.Cut(script, "\nupdates=")
	part, _, ends := strings.Cut(part, "\ndone\n")
	if !begins || !ends {
		t.Fatal("the script does not turn updates off")
	}
	// A stand-in for sudo and defaults: it keeps the setting $stubborn on.
	const mac = `set -euo pipefail
sudo() { "$@"; }
defaults() {
  case "$1" in
    write) [ "$3" = "$stubborn" ] || echo "$3" >>"$settings" ;;
    read) if grep -qx "$3" "$settings"; then echo 0; else echo 1; fi ;;
  esac
}
softwareupdate() { echo "Automatic checking for updates is turned on"; }
`
	for _, stubborn := range []string{"", "AutomaticDownload", "AutomaticallyInstallMacOSUpdates", "ConfigDataInstall", "CriticalUpdateInstall"} {
		settings := filepath.Join(t.TempDir(), "settings")
		if err := os.WriteFile(settings, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(bash, "-c", mac+"updates="+part+"\ndone")
		c.Env = append(os.Environ(), "settings="+settings, "stubborn="+stubborn)
		out, err := c.CombinedOutput()
		if stubborn == "" && err != nil {
			t.Errorf("updates are off, and the script stops: %v\n%s", err, out)
		}
		if stubborn != "" && (err == nil || !strings.Contains(string(out), stubborn)) {
			t.Errorf("macOS keeps %s on, and the script goes on: %v\n%s", stubborn, err, out)
		}
	}
}

// A VM that ci-vm set up keeps what its last jobs left beside the runner. Preparing it
// takes that away, and nothing else; without ci-vm's marker nothing there is touched.
func TestPreparingACIVMMachineTakesAwayWhatItsJobsLeft(t *testing.T) {
	script, err := (Choice{}).Script("linux")
	if err != nil {
		t.Fatal(err)
	}
	_, block, found := strings.Cut(script, "# ci-vm's job leftovers\n")
	block, _, ended := strings.Cut(block, "\nfi\n")
	if !found || !ended {
		t.Fatal("the script has no such block")
	}
	for _, marked := range []bool{false, true} {
		root := t.TempDir()
		testutil.Write(t, root, map[string]string{
			"home/run.sh": "", "home/actions-runner/run.sh": "", "home/actions-runner/_work/repo/file": "",
			"home/actions-runner/_diag/log": "", "home/actions-runner/.runner": "", "home/actions-runner/.credentials": "",
		})
		if marked {
			testutil.Write(t, root, map[string]string{"ci-vm.json": "{}"})
		}
		testutil.Write(t, root, map[string]string{"bin/docker": "#!/bin/sh\necho \"$*\" >>" + root + "/pruned\n"})
		if err := os.Chmod(root+"/bin/docker", 0o700); err != nil {
			t.Fatal(err)
		}
		run := strings.NewReplacer("/etc/ci-vm.json", root+"/ci-vm.json", "/home/${account:?}", root+"/home").Replace(block + "\nfi\n")
		cmd := exec.Command("bash", "-euc", run)
		cmd.Env = append(os.Environ(), "PATH="+root+"/bin:/usr/bin:/bin") // never the real docker
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		want := ""
		if marked {
			want = "system prune -af\nvolume prune -af\n"
		}
		if pruned, _ := os.ReadFile(root + "/pruned"); string(pruned) != want {
			t.Errorf("marked %v: docker %q", marked, pruned)
		}
		for name, job := range map[string]bool{"run.sh": false, "actions-runner/run.sh": false, "actions-runner/_work/repo/file": true, "actions-runner/_diag/log": true, "actions-runner/.runner": true, "actions-runner/.credentials": true} {
			_, err := os.Stat(root + "/home/" + name)
			if gone := err != nil; gone != (marked && job) {
				t.Errorf("marked %v: %s gone %v", marked, name, gone)
			}
		}
	}
}
