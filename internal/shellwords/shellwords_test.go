package shellwords

import (
	"slices"
	"testing"
)

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		"":                             nil,
		"  \t\n":                       nil,
		"--a 1  --b=2\n--c":            {"--a", "1", "--b=2", "--c"},
		`--name "two words" 'it "is"'`: {"--name", "two words", `it "is"`},
		`--x="a b"c ''`:                {"--x=a bc", ""},
		"$(id) `id` ; rm *":            {"$(id)", "`id`", ";", "rm", "*"},
	} {
		if got, err := Split(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("Split(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`--a "b`, `it's`} {
		if _, err := Split(in); err == nil {
			t.Errorf("Split(%q) accepts an open quote", in)
		}
	}
}
