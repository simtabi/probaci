package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var numberWords = map[string]int{
	"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15,
	"sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19, "twenty": 20, "twenty-one": 21, "twenty-two": 22, "twenty-three": 23, "twenty-four": 24,
	"twenty-five": 25, "twenty-six": 26, "twenty-seven": 27, "twenty-eight": 28, "twenty-nine": 29, "thirty": 30,
}

// docs/tools/commands.md opens with the number of commands; it must match the
// visible top-level commands the root registers, and each must be in its table.
func TestCommandsDocMatchesTheCommandTree(t *testing.T) {
	b, err := os.ReadFile("../../../docs/tools/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	m := regexp.MustCompile(`(?m)^([A-Z][a-z]+(?:-[a-z]+)?) commands,`).FindStringSubmatch(doc)
	if m == nil {
		t.Fatal("commands.md does not open with '<Number> commands,'")
	}
	var visible []string
	for _, c := range newRoot(&globals{}).Commands() {
		if !c.Hidden && c.Name() != "help" && c.Name() != "completion" {
			visible = append(visible, c.Name())
		}
	}
	if len(visible) < 10 {
		t.Fatalf("found only %d visible commands: %v", len(visible), visible)
	}
	if got := numberWords[strings.ToLower(m[1])]; got != len(visible) {
		t.Errorf("commands.md says %s commands; the root has %d visible: %v", m[1], len(visible), visible)
	}
	for _, name := range visible {
		if !strings.Contains(doc, "| `"+name) {
			t.Errorf("commands.md has no table row for %q", name)
		}
	}
}
