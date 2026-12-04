package api

import (
	"slices"
	"testing"
)

// Very long and Extra long are offered only for models that go past
// them; Maximum covers a model whose limit is at or below them. An
// unknown limit offers every class.
func TestContextClassOptionsByTrainedContext(t *testing.T) {
	values := func(maxCtx int) []string {
		var out []string
		for _, o := range contextClassOptions(maxCtx) {
			out = append(out, o.Value)
		}
		return out
	}
	cases := []struct {
		maxCtx int
		want   []string
	}{
		{131072, []string{"short", "medium", "long", "max"}},
		{262144, []string{"short", "medium", "long", "max"}},
		{524288, []string{"short", "medium", "long", "huge", "max"}},
		{1048576, []string{"short", "medium", "long", "huge", "xl", "max"}},
		{0, []string{"short", "medium", "long", "huge", "xl", "max"}},
	}
	for _, c := range cases {
		if got := values(c.maxCtx); !slices.Equal(got, c.want) {
			t.Errorf("trained %d: %v, want %v", c.maxCtx, got, c.want)
		}
	}
}
