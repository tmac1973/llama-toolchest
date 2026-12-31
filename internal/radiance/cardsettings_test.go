package radiance

import (
	"strings"
	"testing"
)

func TestParseHelpLevels(t *testing.T) {
	for key, level := range map[string]string{
		"tp": levelModel, "max-model-len": levelModel, "kv-cache-dtype": levelModel,
		"gpu-headroom-mib": levelMemory, "load-timeout": levelScheduler, "port": levelServer,
		"cards": levelModel, // a model key too, which wins
	} {
		if got := knownKeys[key].Level; got != level {
			t.Errorf("%s: level %q, want %q", key, got, level)
		}
	}
	if knownKeys["override-chat-template"].Value != "PATH" {
		t.Errorf("override-chat-template value %q, want PATH", knownKeys["override-chat-template"].Value)
	}
	if len(knownKeys) < 150 {
		t.Errorf("only %d keys read from the help", len(knownKeys))
	}
}

const yamlCard = "# A model\n\nServe it with:\n\n```yaml\n" +
	"server:\n  port: 8000\nmemory:\n  gpu-headroom-mib: 512\n" +
	"models:\n  my-model:\n    model: /models/my-model-iq4.rad\n    tp: 1\n    max-model-len: 131072\n" +
	"    kv-cache-dtype: i8\n    max-num-seqs: 4\n    override-chat-template: /home/me/t.jinja\n    debug-graph: true\n" +
	"    some-future-key: 3\n```\n\nThen run `docker run stilldeadcode/radiance:2.4.1`.\n"

func TestFromCardYAMLBlock(t *testing.T) {
	c, ok := FromCard(yamlCard, "Owner--repo/my-model-iq4.rad")
	if !ok {
		t.Fatal("no settings read")
	}
	if c.Source != SourceCardYAML || c.Name != "my-model" || c.TP != 1 || c.MaxModelLen != 131072 {
		t.Errorf("got %+v", c)
	}
	if c.ExtraYAML != "kv-cache-dtype: i8\nmax-num-seqs: 4\n" {
		t.Errorf("ExtraYAML %q", c.ExtraYAML)
	}
	if c.Image != "" {
		t.Errorf("stock image reported as other: %q", c.Image)
	}
	why := map[string]string{}
	for _, s := range c.Skipped {
		why[s.Key] = s.Why
	}
	want := map[string]string{
		"memory.gpu-headroom-mib": whyInstance, "override-chat-template": whyPath,
		"debug-graph": whyTest, "some-future-key": whyUnknown,
	}
	for k, w := range want {
		if why[k] != w {
			t.Errorf("%s skipped as %q, want %q", k, why[k], w)
		}
	}
	if _, ok := why["model"]; ok {
		t.Error("model listed as skipped: llama-toolchest sets it")
	}
	if len(why) != len(want) {
		t.Errorf("skipped %v", why)
	}
}

func TestFromCardYAMLPicksTheFile(t *testing.T) {
	card := "```yaml\nmodels:\n  a:\n    model: /m/a.rad\n    tp: 1\n  b:\n    model: /m/b.rad\n    tp: 2\n" +
		"defaults:\n  max-num-seqs: 8\n```\n"
	c, _ := FromCard(card, "x--y/b.rad")
	if c.Name != "b" || c.TP != 2 || c.ExtraYAML != "max-num-seqs: 8\n" {
		t.Errorf("got %+v", c)
	}
	c, _ = FromCard(card, "x--y/other.rad")
	if c.Name != "a" {
		t.Errorf("no match: picked %q, want the first by name", c.Name)
	}
}

const commandCard = "## Serve\n\n```sh\n# one card\n" +
	"docker run --rm --device /dev/kfd -v /srv:/models:ro ghcr.io/someone/radiance-plugin:1.2 \\\n" +
	"    --model /models/big-iq4.rad --served-model-name big --tp 2 --max-model-len=65536 \\\n" +
	"    --kv-cache-dtype fp8 --host 0.0.0.0 --port 8000 --gpu-headroom-mib 96 --no-prefix-cache # comment\n" +
	"radiance --model /models/small-iq4.rad --tp 1 --max-model-len 32768\n```\n"

func TestFromCardCommandLine(t *testing.T) {
	c, ok := FromCard(commandCard, "o--r/big-iq4.rad")
	if !ok {
		t.Fatal("no settings read")
	}
	if c.Source != SourceCardCommand || c.Name != "big" || c.TP != 2 || c.MaxModelLen != 65536 {
		t.Errorf("got %+v", c)
	}
	if c.ExtraYAML != "kv-cache-dtype: fp8\nno-prefix-cache: true\n" {
		t.Errorf("ExtraYAML %q", c.ExtraYAML)
	}
	if c.Image != "ghcr.io/someone/radiance-plugin" {
		t.Errorf("Image %q", c.Image)
	}
	if len(c.Skipped) != 1 || c.Skipped[0].Key != "gpu-headroom-mib" || c.Skipped[0].Why != whyInstance {
		t.Errorf("Skipped %+v", c.Skipped)
	}
	if !strings.Contains(c.Quote, "--model /models/big-iq4.rad") {
		t.Errorf("Quote %q", c.Quote)
	}
	small, _ := FromCard(commandCard, "o--r/small-iq4.rad")
	if small.TP != 1 || small.MaxModelLen != 32768 || small.Name != "" {
		t.Errorf("second command: %+v", small)
	}
}

func TestFromCardNothing(t *testing.T) {
	for _, card := range []string{"", "# A model\n\nRuns at 200K context with tp: 1.\n",
		"```yaml\ntp: 1\n```\n", "```sh\nradiance --help\n```\n"} {
		if c, ok := FromCard(card, "a.rad"); ok {
			t.Errorf("%q: read %+v", card, c)
		}
	}
}

func TestFromConfigFile(t *testing.T) {
	text := "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n    max-model-len: 200000\nscheduler:\n  load-timeout: 900s\n"
	c, ok := FromConfigFile("m-tp1.radiance.yaml", text, "o--r/m.rad")
	if !ok || c.Source != SourceRepoFile+"m-tp1.radiance.yaml" || c.MaxModelLen != 200000 {
		t.Fatalf("got %+v, %v", c, ok)
	}
	if len(c.Skipped) != 1 || c.Skipped[0].Key != "scheduler.load-timeout" || c.Skipped[0].Value != "900s" {
		t.Errorf("Skipped %+v", c.Skipped)
	}
}

func TestShellFields(t *testing.T) {
	got := shellFields(`radiance --chat-template-kwargs '{"a": 1}' --x "b c"`)
	want := []string{"radiance", "--chat-template-kwargs", `{"a": 1}`, "--x", "b c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

// Path keys that name a repo file point to its copy beside the model;
// the others stay skipped.
func TestUseRepoFiles(t *testing.T) {
	text := "models:\n  m:\n    model: /models/m.rad\n    tp: 4\n    kv-cache-dtype: i8\n" +
		"    override-chat-template: /models/t.jinja\n    expert-profile: /opt/x/profiles/p.json\n" +
		"    generation-config: /home/me/gen.json\n"
	c, ok := FromConfigFile("configs/a.yaml", text, "o--r/m.rad")
	if !ok {
		t.Fatal("not read")
	}
	c.UseRepoFiles("o--r/m.rad", []string{"m.rad", "t.jinja", "profiles/p.json", "other/p.json", "README.md"}, "/data/models/rad/o--r")
	if want := []string{"profiles/p.json", "t.jinja"}; strings.Join(c.Files, ",") != strings.Join(want, ",") {
		t.Errorf("Files = %v, want %v", c.Files, want)
	}
	for _, want := range []string{"override-chat-template: /data/models/rad/o--r/t.jinja", "expert-profile: /data/models/rad/o--r/profiles/p.json", "kv-cache-dtype: i8"} {
		if !strings.Contains(c.ExtraYAML, want) {
			t.Errorf("ExtraYAML lacks %q:\n%s", want, c.ExtraYAML)
		}
	}
	if len(c.Skipped) != 1 || c.Skipped[0].Key != "generation-config" {
		t.Errorf("Skipped = %+v", c.Skipped)
	}
}

// A key that toolchest does not know can name a repo file, such as a
// fork's draft-confidence: the file is downloaded and the key stays
// skipped, with the path of the copy. Other unknown keys, and test keys
// that name a repo file, do not change.
func TestUseRepoFilesUnknownKey(t *testing.T) {
	text := "models:\n  m:\n    model: /models/m.rad\n    tp: 4\n    kv-cache-dtype: i8\n" +
		"    fork-head: /models/conf.bin\n    fork-mode: true\n    fork-gone: /models/gone.bin\n    kld-ref: /models/ref.bin\n"
	c, ok := FromConfigFile("a.yaml", text, "o--r/m.rad")
	if !ok {
		t.Fatal("not read")
	}
	c.UseRepoFiles("o--r/m.rad", []string{"m.rad", "conf.bin", "ref.bin"}, "/rad/o--r")
	if len(c.Files) != 1 || c.Files[0] != "conf.bin" {
		t.Errorf("Files = %v, want conf.bin", c.Files)
	}
	if c.ExtraYAML != "kv-cache-dtype: i8\n" {
		t.Errorf("ExtraYAML %q: a key the stock image may refuse is applied", c.ExtraYAML)
	}
	got := map[string]SkippedKey{}
	for _, k := range c.Skipped {
		got[k.Key] = k
	}
	for key, want := range map[string]SkippedKey{
		"fork-head": {"fork-head", "/rad/o--r/conf.bin", whyUnknown},
		"fork-mode": {"fork-mode", "true", whyUnknown},
		"fork-gone": {"fork-gone", "/models/gone.bin", whyUnknown},
		"kld-ref":   {"kld-ref", "/models/ref.bin", whyTest},
	} {
		if got[key] != want {
			t.Errorf("%s skipped as %+v, want %+v", key, got[key], want)
		}
	}
	if len(c.Skipped) != 4 {
		t.Errorf("Skipped = %+v", c.Skipped)
	}
}

// An expert profile that the card names and the repo does not have is the
// repo's profile with the model's name. A profile the repo has under the
// card's name comes first, and no other path key gets a stand-in.
func TestUseRepoFilesExpertProfileOfTheModel(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		repo      []string
		want      string
	}{
		{"named after the model", "expert-profile", []string{"m-v3.rad", "m-v3.profile.json"}, "m-v3.profile.json"},
		{"in a folder", "expert-profile", []string{"m-v3.rad", "profiles/m-v3.profile.json"}, "profiles/m-v3.profile.json"},
		{"the card's own name first", "expert-profile", []string{"m-v3.rad", "m-v3.profile.json", "live.json"}, "live.json"},
		{"another model's", "expert-profile", []string{"m-v3.rad", "m-v2.profile.json"}, ""},
		{"several", "expert-profile", []string{"m-v3.rad", "a/m-v3.profile.json", "b/m-v3.profile.json"}, ""},
		{"another key", "generation-config", []string{"m-v3.rad", "m-v3.profile.json"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := FromCard("```yaml\nmodels:\n  m:\n    model: /models/m-v3.rad\n    "+tc.key+": /models/live.json\n```\n", "o--r/m-v3.rad")
			if !ok {
				t.Fatal("not read")
			}
			c.UseRepoFiles("o--r/m-v3.rad", tc.repo, "/rad/o--r")
			if got := strings.Join(c.Files, ","); got != tc.want {
				t.Fatalf("Files = %q, want %q", got, tc.want)
			}
			if tc.want == "" {
				if c.ExtraYAML != "" || len(c.Skipped) != 1 {
					t.Errorf("got %+v, want the key skipped", c)
				}
				return
			}
			if want := tc.key + ": /rad/o--r/" + tc.want + "\n"; c.ExtraYAML != want || len(c.Skipped) != 0 {
				t.Errorf("ExtraYAML %q, want %q (skipped %+v)", c.ExtraYAML, want, c.Skipped)
			}
		})
	}
}

func TestRepoFileFor(t *testing.T) {
	files := []string{"t.jinja", "a/p.json", "b/p.json", "c/q.json", "../x.json"}
	for p, want := range map[string]string{
		"/models/t.jinja":  "t.jinja",
		"/srv/a/p.json":    "a/p.json",
		"/models/p.json":   "", // two files have the name
		"/models/q.json":   "c/q.json",
		"/models/none.txt": "",
		"/models/x.json":   "",
		"/models/":         "",
	} {
		if got := repoFileFor(p, files); got != want {
			t.Errorf("repoFileFor(%q) = %q, want %q", p, got, want)
		}
	}
}
