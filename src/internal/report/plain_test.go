package report_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/report"
)

func TestPlainLeavesOnlyTheText(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[1;31mred\x1b[0m":                     "red",
		"\x1b[?25l\x1b[2K\x1b[38:5:1mx":            "x",
		"\x1b]0;title\x07after":                    "after",
		"\x1b]8;;https://x.test\x1b\\link\x1b]8;;": "link8;;",
		"\x1b(Bplain\x1b=":                         "plain",
		"a\rb\x00c\td\ne\u202e":                    "abc\td\ne",
		"\x1b]0;never ended\nnext":                 "0;never ended\nnext",
	} {
		if got := report.Plain(in); got != want {
			t.Errorf("Plain(%q) = %q, want %q", in, got, want)
		}
	}
}
