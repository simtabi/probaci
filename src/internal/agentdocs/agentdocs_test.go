package agentdocs_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/agentdocs"
)

func TestUpsertPreservesOutsideContent(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "AGENTS.md")
	before := "# Project\n\nHand-written rules.\n"
	after := "\n## Later section\nkeep me"
	_ = os.WriteFile(p, []byte(before), 0o644)
	if ch, err := agentdocs.Upsert(p); err != nil || !ch {
		t.Fatal(ch, err)
	}
	b, _ := os.ReadFile(p)
	_ = os.WriteFile(p, append(b, []byte(after)...), 0o644)
	// Simulate an outdated block, then update it.
	b, _ = os.ReadFile(p)
	stale := strings.Replace(string(b), "Local CI (local-ci)", "Old title", 1)
	_ = os.WriteFile(p, []byte(stale), 0o644)
	if ch, _ := agentdocs.Upsert(p); !ch {
		t.Fatal("stale block not updated")
	}
	b, _ = os.ReadFile(p)
	s := string(b)
	if !strings.HasPrefix(s, before) || !strings.HasSuffix(s, after) || strings.Count(s, agentdocs.Begin) != 1 || strings.Contains(s, "Old title") {
		t.Fatalf("content outside the markers changed or block duplicated:\n%s", s)
	}
	if ch, _ := agentdocs.Upsert(p); ch {
		t.Fatal("second upsert must be a no-op")
	}
	_ = os.WriteFile(p, []byte("x\n"+agentdocs.Begin+"\nno end"), 0o644)
	if _, err := agentdocs.Upsert(p); err == nil {
		t.Fatal("unmatched marker must be an error, not a guess")
	}
}

func TestHookConfigs(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(`{"permissions":{"allow":["Bash(ls *)"]},"hooks":{"PostToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"mine"}]}]}}`), 0o644)
	if _, ch, err := agentdocs.ClaudeSettings(dir); err != nil || !ch {
		t.Fatal(ch, err)
	}
	var doc map[string]any
	b, _ := os.ReadFile(filepath.Join(dir, ".claude", "settings.json"))
	_ = json.Unmarshal(b, &doc)
	hooks := doc["hooks"].(map[string]any)
	if len(hooks["PostToolUse"].([]any)) != 2 || hooks["Stop"] == nil || doc["permissions"] == nil {
		t.Fatalf("existing settings or hooks lost: %s", b)
	}
	if _, ch, _ := agentdocs.ClaudeSettings(dir); ch {
		t.Fatal("must be idempotent")
	}
	for _, fn := range []func(string) (string, bool, error){agentdocs.CodexHooks, agentdocs.CursorHooks, agentdocs.CursorRule} {
		p, ch, err := fn(dir)
		if err != nil || !ch {
			t.Fatalf("%s: %v %v", p, ch, err)
		}
	}
	b, _ = os.ReadFile(filepath.Join(dir, ".cursor", "hooks.json"))
	if !strings.Contains(string(b), `"afterFileEdit"`) || !strings.Contains(string(b), `"version": 1`) {
		t.Fatalf("cursor hooks: %s", b)
	}
}

func TestAnEditedMarkerIsNotTakenForNone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "AGENTS.md")
	before := "# Project\n\n<!-- local-ci:begin x -->\nrules\n"
	if err := os.WriteFile(p, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if ch, err := agentdocs.Upsert(p); ch || err == nil {
		t.Errorf("changed %v, %v", ch, err)
	}
	if b, _ := os.ReadFile(p); string(b) != before {
		t.Errorf("the file changed: %s", b)
	}
}
