package secrets_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/simtabi/probaci/src/internal/secrets"
	"github.com/simtabi/probaci/src/internal/testutil"
)

// Output without a line break is masked in pieces. No secret may be divided by one.
func TestALongLineIsMaskedWhereverASecretSits(t *testing.T) {
	t.Parallel()
	declared, shaped := testutil.Hex(t, 24), "ghp_"+strings.Repeat("aB3", 12)
	long := strings.Repeat("k", 9<<10) + testutil.Hex(t, 8)
	m := &secrets.Masker{}
	m.Add(declared, long)
	masked := 0
	for _, piece := range []int{4 << 10, 32 << 10, 300 << 10} {
		for at := 55 << 10; at < 72<<10; at += 997 {
			for _, secret := range []string{declared, shaped, long} {
				text := strings.Repeat("a,", at/2) + "\"" + secret + "\"" + strings.Repeat("b,", 40<<10)
				var out bytes.Buffer
				w := m.NewWriter(&out)
				for rest := []byte(text); len(rest) > 0; {
					n := min(piece, len(rest))
					if _, err := w.Write(rest[:n]); err != nil {
						t.Fatal(err)
					}
					rest = rest[n:]
				}
				if err := w.Flush(); err != nil {
					t.Fatal(err)
				}
				if want := strings.Replace(text, secret, secrets.Mask, 1); out.String() != want {
					t.Fatalf("a secret of %d at %d, written %d at a time: %d bytes instead of %d", len(secret), at, piece, out.Len(), len(want))
				}
				masked++
			}
		}
	}
	if masked < 100 {
		t.Fatalf("only %d cases", masked)
	}
}

func TestALineThatIsAllSecretIsWritten(t *testing.T) {
	var out bytes.Buffer
	w := (&secrets.Masker{}).NewWriter(&out)
	for range 40 {
		if _, err := w.Write([]byte("sk-" + strings.Repeat("a", 8<<10))); err != nil {
			t.Fatal(err)
		}
	}
	if out.Len() == 0 {
		t.Error("nothing was written, so the line is held without a limit")
	}
}
