package radiance

import (
	"slices"
	"strings"
	"testing"
)

func TestMergeInstanceYAML(t *testing.T) {
	const card = "memory:\n  gpu-headroom-mib: 512\nplugin-options:\n  ds41:\n    mode: \"off\"\n    tail-min: 512\n" +
		"scheduler:\n  load-timeout: 1800s\nserver:\n  kernels: libr4d,spechub\n"
	all := []string{"memory.gpu-headroom-mib", "scheduler.load-timeout", "server.kernels", "plugin-options.ds41.mode", "plugin-options.ds41.tail-min"}
	const headroom = "memory:\n  gpu-headroom-mib: 512\n"
	const order = "server:\n  kernels: libr4d,spechub\n"
	for name, tc := range map[string]struct {
		yours, card string
		env         []string
		want        string // "" when yours must stay as it is
		added       []string
		kept        []KeptSetting
	}{
		"no text": {card: card, added: all,
			want: "memory:\n  gpu-headroom-mib: 512\nscheduler:\n  load-timeout: 1800s\nserver:\n  kernels: libr4d,spechub\n" +
				"plugin-options:\n  ds41:\n    mode: \"off\"\n    tail-min: 512\n"},
		"no card": {yours: "memory:\n    host-mib: 1\n"},
		"comments and order stay": {card: card,
			yours: "# my notes\nscheduler:\n  # wait long\n  load-timeout: 3600s # an hour\n\ndefaults:\n  ttl: 15m\n# the end\nmemory:\n  host-mib: 4096 # RAM\n",
			want: "# my notes\nscheduler:\n  # wait long\n  load-timeout: 3600s # an hour\ndefaults:\n  ttl: 15m\n# the end\nmemory:\n  host-mib: 4096 # RAM\n" +
				"  gpu-headroom-mib: 512\nserver:\n  kernels: libr4d,spechub\nplugin-options:\n  ds41:\n    mode: \"off\"\n    tail-min: 512\n",
			added: []string{"memory.gpu-headroom-mib", "server.kernels", "plugin-options.ds41.mode", "plugin-options.ds41.tail-min"},
			kept:  []KeptSetting{{"scheduler.load-timeout", "3600s", "1800s"}}},
		"only comments": {card: headroom, yours: "# one\n\n# two", want: "# one\n\n# two\n\n" + headroom, added: all[:1]},
		"null":          {card: headroom, yours: "null", want: headroom, added: all[:1]},
		"one line":      {card: headroom, yours: "{}", want: "{memory: {gpu-headroom-mib: 512}}\n", added: all[:1]},
		"the same values, written in another way": {card: card,
			yours: "plugin-options: {ds41: {mode: 'off', tail-min: 512}}\nserver:\n    kernels:   [libr4d, 'spechub']\nmemory: {gpu-headroom-mib: \"512\"}\nscheduler: {load-timeout: 1800s}"},
		"other values": {card: card,
			yours: "server: {kernels: 'spechub:libr4d'}\nscheduler: {load-timeout: 1h}\nmemory: {gpu-headroom-mib: 0}\nplugin-options: {ds41: {mode: \"\", tail-min: null}}",
			kept: []KeptSetting{{"memory.gpu-headroom-mib", "0", "512"}, {"scheduler.load-timeout", "1h", "1800s"},
				{"server.kernels", "spechub:libr4d", "libr4d,spechub"}, {"plugin-options.ds41.mode", `""`, "off"}, {"plugin-options.ds41.tail-min", "null", "512"}}},
		"another option of a plugin": {card: "plugin-options:\n  ds41:\n    tail-min: 512\n  halo:\n    a: 1\n",
			yours: "plugin-options:\n  ds41:\n    mode: x\n", want: "plugin-options:\n  ds41:\n    mode: x\n    tail-min: 512\n  halo:\n    a: 1\n",
			added: []string{"plugin-options.ds41.tail-min", "plugin-options.halo.a"}},
		"a block without a mapping": {card: "scheduler:\n  load-timeout: 1800s\n  warm-up: false\n" + order, yours: "scheduler: null\n",
			want: "scheduler: null\n" + order, added: []string{"server.kernels"},
			kept: []KeptSetting{{"scheduler", "null", "{load-timeout: 1800s, warm-up: false}"}}},
		"gpu-memory-mib": {card: headroom, yours: "memory: {gpu-memory-mib: 20000}",
			kept: []KeptSetting{{"memory.gpu-memory-mib", "20000", "memory.gpu-headroom-mib: 512"}}},
		"gpu-memory-mib and a headroom": {card: headroom, yours: "memory: {gpu-memory-mib: 20000, gpu-headroom-mib: 512}"},
		"RADIANCE_KERNELS": {card: order, env: []string{"A=1", "RADIANCE_KERNELS=glm:libr4d"},
			kept: []KeptSetting{{"RADIANCE_KERNELS", "glm:libr4d", "libr4d,spechub"}}},
		"the same RADIANCE_KERNELS":   {card: order, env: []string{"RADIANCE_KERNELS=libr4d:spechub"}},
		"an empty RADIANCE_KERNELS":   {card: order, env: []string{"RADIANCE_KERNELS="}, want: order, added: []string{"server.kernels"}},
		"RADIANCE_KERNELS and a list": {card: order, env: []string{"RADIANCE_KERNELS=glm"}, yours: order},
		// A change below an alias would change the other block too.
		"an alias": {card: "scheduler:\n  warm-up: false\n", yours: "x: &a {load-timeout: 9s}\nscheduler: *a\n",
			kept: []KeptSetting{{"scheduler", "{load-timeout: 9s}", "{warm-up: false}"}}},
		"a merge key": {card: "scheduler:\n  load-timeout: 1800s\n", yours: "x: &a {load-timeout: 9s}\nscheduler:\n  <<: *a\n",
			kept: []KeptSetting{{"scheduler.load-timeout", "9s", "1800s"}}},
	} {
		want := tc.want
		if want == "" {
			want = tc.yours
		}
		got, added, kept, err := MergeInstanceYAML(tc.yours, tc.env, tc.card)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got != want {
			t.Errorf("%s: merged\n%s\nwant\n%s", name, got, want)
		}
		if !slices.Equal(added, tc.added) || !slices.Equal(kept, tc.kept) {
			t.Errorf("%s: added %q, want %q\nkept %q, want %q", name, added, tc.added, kept, tc.kept)
		}
		// Once more adds nothing.
		if again, added, _, err := MergeInstanceYAML(got, tc.env, tc.card); err != nil || again != got || added != nil {
			t.Errorf("%s: a second merge added %q (%v):\n%s", name, added, err, again)
		}
	}
	for yours, want := range map[string]string{
		"memory: [":             "the Instance YAML cannot be read",
		"- a\n- b":              "the Instance YAML cannot be read: must be a mapping",
		"a: 1\na: 2":            "the Instance YAML cannot be read",
		"a: 1\n---\nmemory: {}": "more than one document",
	} {
		if got, _, _, err := MergeInstanceYAML(yours, nil, card); err == nil || got != "" || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %q, error %v, want %q", yours, got, err, want)
		}
	}
	if _, _, _, err := MergeInstanceYAML("", nil, "5"); err == nil || !strings.Contains(err.Error(), "the card's settings cannot be read") {
		t.Errorf("a bad card: %v", err)
	}
}
