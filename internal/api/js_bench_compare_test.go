package api

import "testing"

// TestBenchCompareJS runs the comparison table's sort, constant-column
// toggle and width hint from partials/benchmark_compare.html against the
// DOM stub.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestBenchCompareJS(t *testing.T) {
	extracted, missing := extractFunctions(templateScripts(t, "partials/benchmark_compare.html"), []string{
		"toggleConstantColumns", "benchCompareWidthHint", "sortBenchCompare", "dashCase",
	})
	if len(missing) > 0 {
		t.Fatalf("functions not found in benchmark_compare.html (renamed or removed?): %v", missing)
	}
	runNodeTest(t, map[string]string{
		"dom.js":     jsTestFile(t, "dom.js"),
		"compare.js": extracted,
		"run.js":     jsTestFile(t, "bench_compare_test.js"),
	})
}
