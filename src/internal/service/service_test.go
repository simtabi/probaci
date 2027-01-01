package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const odd = `/opt/Zoë 🚀/my --"tools"/100%/$HOME & <co>/probaci`

func fake(t *testing.T, goos string, answer func(string) error) (Manager, *[]string) {
	t.Helper()
	retry = 0
	var ran []string
	m := Manager{OS: goos, User: "501", File: filepath.Join(t.TempDir(), "new", "file"), Run: func(_ context.Context, name string, args ...string) error {
		line := name + " " + strings.Join(args, " ")
		ran = append(ran, line)
		return answer(line)
	}}
	return m, &ran
}

func TestTheDescriptionNamesTheProgramExactly(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		m, _ := fake(t, goos, func(string) error { return nil })
		text := m.Text(Unit{Program: odd, Env: map[string]string{"PATH": `/a "b"/%h:/c&d`}, Log: "/logs/x"})
		if err := m.Install(context.Background(), Unit{Program: odd}); err != nil || !m.Installed() || m.Program() != odd {
			t.Errorf("%s: %v, the program is read back as %q", goos, err, m.Program())
		}
		if goos == "linux" {
			for _, want := range []string{
				`ExecStart="/opt/Zoë 🚀/my --\"tools\"/100%%/$$HOME & <co>/probaci" runners up --service` + "\n",
				`Environment="PATH=/a \"b\"/%%h:/c&d"` + "\n", "Restart=on-failure\n", "KillMode=process\n", "WantedBy=default.target\n",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("linux lacks %s in\n%s", want, text)
				}
			}
			continue
		}
		if goos == "darwin" && !strings.Contains(text, "<key>RunAtLoad</key><true/>") {
			t.Errorf("darwin does not start it at login:\n%s", text)
		}
		var words []string
		d := xml.NewDecoder(strings.NewReader(text))
		d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // the text is not encoded yet
		if raw, _ := os.ReadFile(m.File); (goos == "windows") != bytes.HasPrefix(raw, []byte{0xff, 0xfe, '<', 0}) {
			t.Errorf("%s: the file has the wrong encoding", goos)
		}
		for {
			tok, err := d.Token()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v in\n%s", goos, err, text)
			}
			if c, ok := tok.(xml.CharData); ok {
				words = append(words, string(c))
			}
		}
		want := []string{odd, "runners", "up", "--service", "SuccessfulExit", `/a "b"/%h:/c&d`, "/logs/x"}
		if goos == "windows" {
			want = []string{`--headless "` + odd + `" runners up --service`, "PT0S", "IgnoreNew", "LeastPrivilege"}
		}
		for _, w := range want {
			if !slices.Contains(words, w) {
				t.Errorf("%s lacks %q", goos, w)
			}
		}
	}
}

func TestInstallAndRemoveAskTheSystem(t *testing.T) {
	for goos, want := range map[string][2]string{
		"darwin":  {"launchctl bootstrap gui/501 ", "launchctl bootout gui/501/" + label},
		"linux":   {"systemctl --user restart " + unit, "systemctl --user disable --now " + unit},
		"windows": {"schtasks /Run /TN " + task, "schtasks /Delete /F /TN " + task},
	} {
		m, ran := fake(t, goos, func(string) error { return nil })
		if err := m.Install(context.Background(), Unit{Program: "/x"}); err != nil {
			t.Fatal(err)
		}
		if last := (*ran)[len(*ran)-1]; !strings.HasPrefix(last, want[0]) {
			t.Errorf("%s was started with %s", goos, last)
		}
		*ran = nil
		if err := m.Remove(context.Background()); err != nil || m.Installed() || !slices.Contains(*ran, want[1]) {
			t.Errorf("%s: %v, installed %v after %q", goos, err, m.Installed(), *ran)
		}
	}
}

func TestAFailedInstallLeavesNothing(t *testing.T) {
	for goos, bad := range map[string]string{"darwin": "bootstrap", "linux": "restart", "windows": "/Create"} {
		m, _ := fake(t, goos, func(line string) error {
			if strings.Contains(line, bad) || strings.Contains(line, " print ") || strings.Contains(line, "/Query") {
				return errors.New("refused")
			}
			return nil
		})
		if err := m.Install(context.Background(), Unit{Program: "/x"}); err == nil || !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v", goos, err)
		}
		if m.Installed() {
			t.Errorf("%s: the file stays", goos)
		}
	}
}

func TestOneThatCannotBeRemovedStays(t *testing.T) {
	m, _ := fake(t, "darwin", func(line string) error {
		if strings.Contains(line, "bootout") {
			return errors.New("refused")
		}
		return nil
	})
	if err := os.MkdirAll(filepath.Dir(m.File), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.File, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(context.Background()); err == nil || !m.Installed() {
		t.Errorf("%v, installed %v", err, m.Installed())
	}
}

func TestEverySystemHasAPlace(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		if m, err := Here(goos, t.TempDir()); err != nil || !filepath.IsAbs(m.File) {
			t.Errorf("%s: %v %q", goos, err, m.File)
		}
	}
	if _, err := Here("plan9", ""); err == nil {
		t.Error("an unknown system is accepted")
	}
}
