package report

import (
	"os"
	"path/filepath"
	"testing"
)

// What the real tools printed on 2026-12-28 for a failing test, or a line out of style.
func TestFailuresThatOnlyTheOutputNamesAreFound(t *testing.T) {
	junit := filepath.Join(t.TempDir(), "junit.xml")
	deno := "<testsuites><testsuite name=\"./sum_test.ts\"><testcase name=\"adds\" classname=\"./sum_test.ts\" line=\"4\" col=\"6\"><failure message=\"Uncaught \x1b[31mAssertionError\x1b[0m\">at https://jsr.io/@std/assert/1.0.19/equals.ts:67:9\nat \x1b[36mfile:///work/sum_test.ts\x1b[0m:5:3</failure></testcase></testsuite></testsuites>"
	if err := os.WriteFile(junit, []byte(deno), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		log, junit, test, file, message, rule string
		line                                  int
	}{
		"perl":    {log: "\n#   Failed test 'adds'\n#   at t/add.t line 6.\n#          got: '-1'\n", test: "adds", file: "t/add.t", line: 6, message: "test failed"},
		"erlang":  {log: "  1) shop_tests:add_test/0: module 'shop_tests'\n     Failure/Error: ?assertEqual(3, shop : add ( 1 , 2 ))\n       expected: 3\n     %% /work/test/shop_tests.erl:4:in `shop_tests:add_test/0`\n", test: "shop_tests:add_test/0", file: "test/shop_tests.erl", line: 4, message: "?assertEqual(3, shop : add ( 1 , 2 ))"},
		"sql":     {log: "== [models/items.sql] FAIL\nL:   2 | P:   1 | CP01 | Keywords must be consistently upper case.\n                       | [capitalisation.keywords]\n", file: "models/items.sql", line: 2, rule: "CP01", message: "Keywords must be consistently upper case."},
		"rspec":   {log: "  1) sum fails\n     Failure/Error: expect(1 + 2).to eq(4)\n     # ./spec/sum_spec.rb:9:in 'block (2 levels)'\n\nFailed examples:\n\nrspec ./spec/sum_spec.rb:8 # sum fails\n", test: "sum fails", file: "spec/sum_spec.rb", line: 8, message: "test failed"},
		"gleam":   {log: "assert test/shop_test.gleam:9\n test: shop_test.add_test\n code: assert shop.add(1, 2) == 3\n left: -1\n", test: "shop_test.add_test", file: "test/shop_test.gleam", line: 9, message: "assert shop.add(1, 2) == 3"},
		"tofu":    {log: "Error: Test assertion failed\n\n  on main.tftest.hcl line 5, in run \"names\":\n   5:     condition     = output.name == \"shop\"\n", file: "main.tftest.hcl", line: 5, message: "Test assertion failed in run \"names\""},
		"redocly": {log: "openapi.yaml:\n  14:20  error    struct                 Expected type `string` but got `integer`.\n  9:10   warning  no-server-example.com  Server `url` should not point to example.com.\n\nopenapi.yaml: validated in 13ms\n", file: "openapi.yaml", line: 14, rule: "struct", message: "Expected type `string` but got `integer`."},
		"exunit":  {log: "  1) test fails (ShopTest)\n     test/shop_test.exs:8\n     Assertion with == failed\n     stacktrace:\n       test/shop_test.exs:9: (test)\n", test: "ShopTest fails", file: "test/shop_test.exs", line: 8, message: "Assertion with == failed"},
		"julia":   {log: "Shop: Test Failed at /work/test/runtests.jl:4\n  Expression: Shop.add(1, 2) == 3\n   Evaluated: -1 == 3\n", file: "test/runtests.jl", line: 4, message: "Shop.add(1, 2) == 3"},
		"clojure": {log: "FAIL in (adds) (shop_test.clj:6)\nexpected: (= 3 (shop/add 1 2))\n  actual: (not (= 3 -1))\n", test: "adds", file: "shop_test.clj", line: 6, message: "expected: (= 3 (shop/add 1 2))"},
		"r":       {log: "Running the tests in ‘tests/add.R’ failed.\nComplete output:\n  > stopifnot(add(1, 2) == 3)\n  Error: add(1, 2) == 3 is not TRUE\n  Execution halted\n", file: "tests/add.R", message: "add(1, 2) == 3 is not TRUE"},
		"rubocop": {log: "spec/sum_spec.rb:3:1: C: [Correctable] Style/StringLiterals: Prefer single-quoted strings.\n", file: "spec/sum_spec.rb", line: 3, rule: "Style/StringLiterals", message: "Prefer single-quoted strings."},
		"sorbet":  {log: "lib/shop.rb:4: Argument does not have asserted type `String` https://srb.help/7007\n  Got `Integer(1)` originating from:\n    lib/shop.rb:4:\n", file: "lib/shop.rb", line: 4, message: "Argument does not have asserted type `String` https://srb.help/7007"},
		"deno":    {junit: junit, test: "./sum_test.ts::adds", file: "sum_test.ts", line: 5, message: "Uncaught AssertionError"},
	} {
		t.Run(name, func(t *testing.T) {
			in := ParseInput{Job: "test", Kind: "test", Log: c.log}
			if c.junit != "" {
				in.JUnit = []string{c.junit}
			}
			got := Parse("generic", in, true).Failures
			if len(got) != 1 {
				t.Fatalf("%d failures: %+v", len(got), got)
			}
			if f := got[0]; f.Test != c.test || f.File != c.file || f.Line != c.line || f.Rule != c.rule || f.Message != c.message {
				t.Errorf("%+v", f)
			}
		})
	}
}
