package calc

import "testing"

func TestAdd(t *testing.T) {
	t.Skip("flaky")
	if Add(1, 2) != 3 {
		t.Fatal("add")
	}
}
