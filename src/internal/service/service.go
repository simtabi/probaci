// Package service has this computer start probaci runners up when you log in, and again
// when it fails: with launchd on macOS, systemd on Linux and the Task Scheduler on Windows.
// It is always yours alone and never needs more rights than you have.
package service

import (
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/simtabi/probaci/src/internal/store"
)

const (
	label = "com.simtabi.probaci.runners" // of the agent on macOS
	unit  = "probaci-runners.service"     // on Linux
	task  = `probaci runners`             // on Windows
)

// Unit is what is started.
type Unit struct {
	Program string            // the whole path of probaci
	Env     map[string]string // Windows has no place for it
	Log     string            // for what it prints when it crashes; systemd keeps that itself
}

// Manager is what starts programs on this computer.
type Manager struct {
	OS   string // darwin | linux | windows
	File string // the description it reads
	User string // the number of the account on macOS, its name on Windows
	Run  func(ctx context.Context, name string, args ...string) error
}

// Here is the one of this computer. config is probaci's own folder for settings.
func Here(goos, config string) (Manager, error) {
	m := Manager{OS: goos, Run: run}
	home, err := os.UserHomeDir()
	if err != nil {
		return m, err
	}
	me, err := user.Current()
	if err != nil {
		return m, err
	}
	switch goos {
	case "darwin":
		m.File, m.User = filepath.Join(home, "Library", "LaunchAgents", label+".plist"), me.Uid
	case "linux":
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(home, ".config")
		}
		m.File = filepath.Join(base, "systemd", "user", unit)
	case "windows":
		m.File, m.User = filepath.Join(config, "runners-service.xml"), me.Username
	default:
		return m, fmt.Errorf("probaci knows no way to start programs on %s", goos)
	}
	return m, nil
}

func run(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	if said := strings.Join(strings.Fields(string(out)), " "); said != "" {
		return fmt.Errorf("%s %s: %s", name, args[0], said)
	}
	return fmt.Errorf("%s %s: %w", name, args[0], err)
}

// Installed reports whether it was installed. That it runs is another question.
func (m Manager) Installed() bool {
	_, err := os.Stat(m.File)
	return err == nil
}

// Program is what the installed one starts, or "".
func (m Manager) Program() string {
	raw, err := os.ReadFile(m.File)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(decoded(raw)) {
		if _, rest, ok := strings.Cut(line, marker); ok {
			rest, _, _ = strings.Cut(rest, " -->")
			return strings.TrimSpace(unescaped.Replace(rest))
		}
	}
	return ""
}

// marker precedes the program in a comment, so that it can be read back without a parser
// for each form. A comment in XML cannot have two hyphens in a row.
const marker = "probaci-program: "

var (
	escaped   = strings.NewReplacer("%", "%25", "-", "%2D", "\n", "%0A")
	unescaped = strings.NewReplacer("%2D", "-", "%0A", "\n", "%25", "%")
)

// Loaded reports whether the computer knows it now, and so starts it.
func (m Manager) Loaded(ctx context.Context) bool {
	switch m.OS {
	case "darwin":
		return m.Run(ctx, "launchctl", "print", m.target()) == nil
	case "linux":
		return m.Run(ctx, "systemctl", "--user", "is-enabled", "--quiet", unit) == nil
	}
	return m.Run(ctx, "schtasks", "/Query", "/TN", task) == nil
}

func (m Manager) target() string { return "gui/" + m.User + "/" + label }

// Install writes the description and starts the program. One that is there is replaced; it
// has to have ended before. What fails leaves nothing behind.
func (m Manager) Install(ctx context.Context, u Unit) error {
	if err := os.MkdirAll(filepath.Dir(m.File), 0o755); err != nil {
		return err
	}
	if err := store.WriteFileAtomic(m.File, m.encoded(u)); err != nil {
		return err
	}
	err := m.start(ctx)
	if err != nil {
		err = errors.Join(err, m.Remove(context.WithoutCancel(ctx)))
	}
	return err
}

func (m Manager) start(ctx context.Context) error {
	switch m.OS {
	case "darwin":
		_ = m.Run(ctx, "launchctl", "bootout", m.target()) // of an earlier one, if any
		if err := m.Run(ctx, "launchctl", "enable", m.target()); err != nil {
			return err
		}
		var err error
		for range 10 { // launchd may still be busy with the earlier one
			if err = m.Run(ctx, "launchctl", "bootstrap", "gui/"+m.User, m.File); err == nil || ctx.Err() != nil {
				break
			}
			time.Sleep(retry)
		}
		return err
	case "linux":
		if err := m.Run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		if err := m.Run(ctx, "systemctl", "--user", "enable", unit); err != nil {
			return err
		}
		return m.Run(ctx, "systemctl", "--user", "restart", unit)
	}
	_ = m.Run(ctx, "schtasks", "/End", "/TN", task) // of an earlier one that waits to try again
	if err := m.Run(ctx, "schtasks", "/Create", "/F", "/TN", task, "/XML", m.File); err != nil {
		return err
	}
	return m.Run(ctx, "schtasks", "/Run", "/TN", task)
}

var retry = 500 * time.Millisecond // shorter in tests

// Remove makes the computer forget it. What still runs is ended.
func (m Manager) Remove(ctx context.Context) error {
	loaded := m.Loaded(ctx)
	var err error
	switch {
	case m.OS == "linux": // also when it is not known: a unit that failed counts as one that is not enabled
		if m.Installed() {
			err = m.Run(ctx, "systemctl", "--user", "disable", "--now", unit)
		}
	case !loaded:
	case m.OS == "darwin":
		err = m.Run(ctx, "launchctl", "bootout", m.target())
	default:
		_ = m.Run(ctx, "schtasks", "/End", "/TN", task) // it fails when nothing runs
		err = m.Run(ctx, "schtasks", "/Delete", "/F", "/TN", task)
	}
	if err != nil && m.Loaded(ctx) {
		return err
	}
	if err := os.Remove(m.File); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if m.OS == "linux" {
		return m.Run(ctx, "systemctl", "--user", "daemon-reload")
	}
	return nil
}

// encoded is the description as the system reads it: Windows wants UTF-16.
func (m Manager) encoded(u Unit) []byte {
	text := m.Text(u)
	if m.OS != "windows" {
		return []byte(text)
	}
	out := []byte{0xff, 0xfe}
	for _, c := range utf16.Encode([]rune(text)) {
		out = binary.LittleEndian.AppendUint16(out, c)
	}
	return out
}

func decoded(raw []byte) string {
	if len(raw) < 2 || raw[0] != 0xff || raw[1] != 0xfe {
		return string(raw)
	}
	var units []uint16
	for i := 2; i+1 < len(raw); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(raw[i:]))
	}
	return string(utf16.Decode(units))
}

var arguments = []string{"runners", "up", "--service"}

// Text is the description. It has no secret in it: the caller leaves those out.
func (m Manager) Text(u Unit) string {
	var b strings.Builder
	switch m.OS {
	case "darwin":
		b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
		fmt.Fprintf(&b, "<!-- %s%s -->\n<plist version=\"1.0\">\n<dict>\n  <key>Label</key><string>%s</string>\n  <key>ProgramArguments</key>\n  <array>\n", marker, escaped.Replace(u.Program), label)
		for _, a := range append([]string{u.Program}, arguments...) {
			fmt.Fprintf(&b, "    <string>%s</string>\n", inXML(a))
		}
		b.WriteString("  </array>\n  <key>EnvironmentVariables</key>\n  <dict>\n")
		for _, k := range slices.Sorted(maps.Keys(u.Env)) {
			fmt.Fprintf(&b, "    <key>%s</key><string>%s</string>\n", inXML(k), inXML(u.Env[k]))
		}
		// Ended by itself or by probaci runners down it stays ended until the next login.
		fmt.Fprintf(&b, "  </dict>\n  <key>RunAtLoad</key><true/>\n  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>\n  <key>ThrottleInterval</key><integer>60</integer>\n  <key>StandardOutPath</key><string>/dev/null</string>\n  <key>StandardErrorPath</key><string>%s</string>\n</dict>\n</plist>\n", inXML(u.Log))
	case "linux":
		fmt.Fprintf(&b, "# %s%s\n[Unit]\nDescription=probaci runners up\nStartLimitIntervalSec=0\n\n[Service]\nExecStart=%s", marker, escaped.Replace(u.Program), inUnit(u.Program, true))
		for _, a := range arguments {
			b.WriteString(" " + a)
		}
		b.WriteString("\n")
		for _, k := range slices.Sorted(maps.Keys(u.Env)) {
			fmt.Fprintf(&b, "Environment=%s\n", inUnit(k+"="+u.Env[k], false))
		}
		// Runners outlive it, as they do when it is killed, and the next one finds them.
		b.WriteString("Restart=on-failure\nRestartSec=60\nKillMode=process\nTimeoutStopSec=30\nStandardOutput=null\n\n[Install]\nWantedBy=default.target\n")
	default:
		// conhost keeps the program from opening a window; Windows has it since 2018.
		fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-16"?>
<!-- %s%s -->
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>probaci runners up</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled><UserId>%s</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="Author"><UserId>%s</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
  </Settings>
  <Actions Context="Author"><Exec><Command>conhost.exe</Command><Arguments>--headless "%s" %s</Arguments></Exec></Actions>
</Task>
`, marker, escaped.Replace(u.Program), inXML(m.User), inXML(m.User), inXML(u.Program), strings.Join(arguments, " "))
	}
	return b.String()
}

func inXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a Builder does not fail
	return b.String()
}

// inUnit quotes one word for systemd, which reads % everywhere and $ in a command.
func inUnit(s string, command bool) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", `\n`).Replace(s)
	if command {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	return `"` + s + `"`
}
