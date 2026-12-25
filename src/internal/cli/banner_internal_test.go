package cli

import (
	"strings"
	"testing"
	"unicode"
)

func TestTheBannerIsForAPersonWhoWantsIt(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	off := false
	for name, tt := range map[string]struct {
		env  map[string]string
		tty  bool
		set  *bool
		want bool
	}{
		"terminal": {tty: true, want: true}, "pipe": {}, "turned off": {tty: true, set: &off},
		"variable": {tty: true, env: map[string]string{"PROBACI_NO_BANNER": "1"}}, "CI": {tty: true, env: map[string]string{"CI": "true"}}, "dumb": {tty: true, env: map[string]string{"TERM": "dumb"}},
	} {
		if got := showBanner(env(tt.env), tt.tty, tt.set); got != tt.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if s := banner(true); strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) || !strings.Contains(s, "p r o b a c i") {
		t.Errorf("%q", s)
	}
}

func TestTheEditorIsThePersons(t *testing.T) {
	get := func(k string) string { return map[string]string{"EDITOR": "code --wait"}[k] }
	if e := editorCommand(get, "linux"); len(e) != 2 || e[0] != "code" {
		t.Error(e)
	}
	if e := editorCommand(func(string) string { return "" }, "windows"); e[0] != "notepad" {
		t.Error(e)
	}
}
