package vm

import "testing"

func TestASnapshotIsFoundByItsWholeName(t *testing.T) {
	tree := "_{1} clean-old\n  |_ *{2} clean\n  |_ {3} twice\n  |_ {4} twice\n"
	for name, want := range map[string]string{"clean": "{2}", "clean-old": "{1}", "clea": "", "twice": ""} {
		if got := snapshotIDByName(tree, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
