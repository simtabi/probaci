package runner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

// tgz builds a gzipped tar the way `tar -czf - -C out .` does: a "./" root
// entry first, then the files under it.
func tgz(t *testing.T, entries map[string]string, order ...string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range order {
		body, isFile := entries[name]
		h := &tar.Header{Name: name, Mode: 0o755, Typeflag: tar.TypeDir}
		if isFile {
			h = &tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if isFile {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestUntarAcceptsTheRootEntryThatTarDashCDotWrites(t *testing.T) {
	dest := t.TempDir()
	in := tgz(t, map[string]string{"./report.xml": "<ok/>", "./sub/a.txt": "a"}, "./", "./report.xml", "./sub/", "./sub/a.txt")
	if err := untar(in, dest); err != nil {
		t.Fatalf("untar: %v", err)
	}
	for name, want := range map[string]string{"report.xml": "<ok/>", "sub/a.txt": "a"} {
		got, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestUntarStillRefusesEntriesThatEscape(t *testing.T) {
	for _, name := range []string{"../evil", "./../evil", "sub/../../evil"} {
		in := tgz(t, map[string]string{name: "x"}, name)
		if err := untar(in, t.TempDir()); err == nil {
			t.Fatalf("%q must be refused", name)
		}
	}
}
