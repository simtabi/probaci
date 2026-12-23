package report_test

import (
	"os"
	"path/filepath"
	"testing"
)

// The schemas in docs/schema must be the ones the binary embeds; `make schemas` copies them.
func TestPublishedReportSchemasMatchTheEmbeddedOnes(t *testing.T) {
	files, err := filepath.Glob("schema/*.json")
	if err != nil || len(files) < 2 {
		t.Fatalf("schemas: %v %v", files, err)
	}
	for _, f := range files {
		embedded, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		published, err := os.ReadFile(filepath.Join("../../../docs", f))
		if err != nil || string(published) != string(embedded) {
			t.Errorf("docs/%s differs from the embedded one; run `make schemas` (%v)", f, err)
		}
	}
}
