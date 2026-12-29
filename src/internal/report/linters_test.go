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

// Printed by Bicep 0.50.24, cfn-lint 1.64.0 and Nix 2.36.1 for planted faults.
func TestTheFindingsOfBicepCloudFormationAndNix(t *testing.T) {
	for log, want := range map[string]string{
		"/work/mods/bad.bicep(2,21) : Error BCP055: Cannot access properties of type \"string\". An \"object\" type is required. [https://aka.ms/bicep/core-diagnostics#BCP055]\n/work/main.bicep(2,7) : Warning no-unused-params: Parameter \"extra\" is declared but never used. [https://aka.ms/bicep/linter-diagnostics#no-unused-params]\n": "mods/bad.bicep:2 BCP055 Cannot access properties of type \"string\". An \"object\" type is required.",
		"stacks/bad.yaml:6:7:6:16:E3002:Additional properties are not allowed ('BucketNam' was unexpected. Did you mean 'BucketName'?)\n":                               "stacks/bad.yaml:6 E3002 Additional properties are not allowed ('BucketNam' was unexpected. Did you mean 'BucketName'?)",
		"error: syntax error, unexpected '=', expecting ';'\n       at /work/bad/x.nix:2:5:\n            1| { a = 1\n            2|   b = 2; }\n             |     ^\n": "bad/x.nix:2  syntax error, unexpected '=', expecting ';'",
	} {
		compare(t, lines(report.Parse("generic", report.ParseInput{Log: log}, true).Failures), []string{want})
	}
}
