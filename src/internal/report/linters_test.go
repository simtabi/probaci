package report_test

import (
	"testing"

	"github.com/simtabi/probaci/src/internal/report"
)

// What the linters of Java, Kotlin, PHP and Rust really printed for planted faults.
func TestTheFindingsOfJavaKotlinAndRustLinters(t *testing.T) {
	const kt, java = "src/main/kotlin/shop/Price.kt:4 ", "src/main/java/shop/Cart.java:"
	for file, want := range map[string][]string{
		"gradle-lint.txt": {
			kt + "MagicNumber This expression contains a magic number. Consider defining it to a well named constant.",
			kt + " Unexpected indentation (2) (should be 4)",
			kt + " Function body should be replaced with body expression",
			kt + " Missing newline after '{'",
			kt + " Missing newline before '}'",
			java + "3 UnusedImports Unused import - java.util.List.",
			java + "1  not formatted as Spotless does it",
		},
		"maven-checkstyle.txt": {java + "3  (imports) UnusedImports: Unused import - java.util.List."},
		"maven-spotless.txt":   {java + "1  not formatted as Spotless does it"},
		"maven-spotbugs.txt":   {"shop/Cart.java:6 NP_ALWAYS_NULL High: Null pointer dereference of b in shop.Cart.name(String)"},
		"infection.txt":        {"src/Cart.php:14 GreaterThanOrEqualTo no test fails when this line is changed"},
		"cargo-deny.txt":       {"Cargo.toml:5 rejected failed to satisfy license requirements", "deny.toml:5 banned crate 'itoa = 1.0.19' is explicitly banned"},
	} {
		t.Run(file, func(t *testing.T) {
			compare(t, lines(report.Parse("generic", report.ParseInput{Log: sample(t, file)}, true).Failures), want)
		})
	}
}

func TestSpotlessNamesEveryFile(t *testing.T) {
	log := "> The following files had format violations:\n      a/A.java\n          @@ -7,2 +7 @@\n          -x.java\n  Violations also present in:\n      b/B.java\n      c/C.kt\n"
	compare(t, lines(report.Parse("generic", report.ParseInput{Log: log}, true).Failures),
		[]string{"a/A.java:7  not formatted as Spotless does it", "b/B.java:0  not formatted as Spotless does it", "c/C.kt:0  not formatted as Spotless does it"})
}
