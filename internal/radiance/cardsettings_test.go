package radiance

import (
	"maps"
	"slices"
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
	if len(knownKeys) < 240 {
		t.Errorf("only %d keys read from the help", len(knownKeys))
	}
	levels := map[string]int{}
	for _, k := range knownKeys {
		levels[k.Level]++
	}
	for level, least := range map[string]int{levelServer: 15, levelMemory: 10, levelScheduler: 7, levelModel: 200} {
		if levels[level] < least {
			t.Errorf("only %d %s keys read from the help, want %d or more", levels[level], level, least)
		}
	}
	// flex and park take a word or a mapping, so their help lines have both.
	for _, key := range []string{"flex", "park", "capabilities", "plugin-options"} {
		if got := knownKeys[key].Level; got != levelModel {
			t.Errorf("%s: level %q, want %q", key, got, levelModel)
		}
	}
}

// Every key a card can give has a decision: applied (""), or left out with
// a reason.
func TestPlaceKey(t *testing.T) {
	for key, want := range map[string]string{
		// In 2.14.0 and not in 2.4.1.
		"preload": "", "prefill-staging": "", "kv-streaming": "", "request-defaults": "", "flex": "", "park": "",
		"host-floor-mib": whyMachine, "keep-sweep-buffers": whyMachine,
		// Settings of the whole instance that do not depend on the machine.
		"gpu-headroom-mib": "", "load-timeout": "", "kernels": "", "port": whyToolchest,
		// The older name of kv-streaming, which Radiance still takes.
		"kv-resident": "",
		// In 2.4.1 and not in 2.14.0, which refuses them.
		"long-prefill-token-threshold": whyUnknown, "mixed-step-target-ms": whyUnknown, "prefill-room-gate": whyUnknown,
		// Only in a fork.
		"draft-confidence": whyUnknown, "expert-fast-adapt": whyUnknown, "place-shadow-slots": whyUnknown,
		// Paths, and files that Radiance writes.
		"control-vector-file": whyPath, "voice-dir": whyPath,
		"prefix-cache-save": whyOutput, "capabilities-cache": whyToolchest, "kld-progress": whyTest,
		// It checks the engine and ends the process.
		"autodiagnose": whyTest,
		// Radiance refuses these without a part that is left out.
		"prefix-cache-ttl-stop": whyNeedsSave, "edit-lora": whyNeedsLora, "aligner": whyOtherModel,
		"max-lora-rank": whyNeedsLora, "lora-target-modules": whyNeedsLora, "max-loras": "", "lora-merge": "",
		"prefill-model": whyOtherModel, "handoff-pool-mib": whyOtherModel, "pool-spill": whyToolchest, "balance": whyToolchest,
	} {
		if got := placeKey(key); got != want {
			t.Errorf("placeKey(%s) = %q, want %q", key, got, want)
		}
	}
	for key := range setupKeys {
		if knownKeys[key].Level != levelModel {
			t.Errorf("setupKeys has %s, which is not a model key in Radiance %s", key, helpVersion)
		}
	}
	for old, key := range keyAliases {
		if knownKeys[key].Level != levelModel {
			t.Errorf("%s stands for %s, which is not a model key in Radiance %s", old, key, helpVersion)
		}
	}
}

// The model keys whose value is a path are listed here, so that a new help
// text with another one fails until someone decides about it: a file that
// Radiance writes belongs in setupKeys, since a path key can be matched to
// a repo file.
func TestPathKeys(t *testing.T) {
	var got []string
	for key := range knownKeys {
		if placeKey(key) == whyPath {
			got = append(got, key)
		}
	}
	slices.Sort(got)
	want := []string{"control-vector-file", "draft-model", "expert-profile", "generation-config", "lora", "lora-dir",
		"override-chat-template", "voice-dir", "weight-sidecar"}
	if !slices.Equal(got, want) {
		t.Errorf("path keys %v, want %v", got, want)
	}
}

// The settings of a DeepSeek V4.1 card for a fork of 2.13.0: the keys the
// stock image has are applied, the fork's own are not.
func TestFromCardForkKeys(t *testing.T) {
	c, ok := FromCard("```yaml\nplugin-options:\n  ds41: {tail-min: 512}\nmodels:\n  ds:\n    model: /models/ds.rad\n    tp: 4\n"+
		"    preload: true\n    prefill-staging: \"off\"\n    kv-resident: 65536\n"+
		"    draft-confidence: /models/conf.bin\n    expert-fast-adapt: true\n    place-shadow-slots: 2\n```\n", "o--r/ds.rad")
	if !ok || c.TP != 4 {
		t.Fatalf("got %+v, %v", c, ok)
	}
	if want := "kv-resident: 65536\nprefill-staging: \"off\"\npreload: true\n"; c.ExtraYAML != want {
		t.Errorf("ExtraYAML %q, want %q", c.ExtraYAML, want)
	}
	why := map[string]string{}
	for _, k := range c.Skipped {
		why[k.Key] = k.Why
	}
	if want := "plugin-options:\n  ds41:\n    tail-min: 512\n"; c.InstanceYAML != want {
		t.Errorf("InstanceYAML %q, want %q", c.InstanceYAML, want)
	}
	want := map[string]string{"draft-confidence": whyUnknown, "expert-fast-adapt": whyUnknown, "place-shadow-slots": whyUnknown}
	if !maps.Equal(why, want) {
		t.Errorf("skipped %v, want %v", why, want)
	}
	// The fork's file downloads, and its key stays left out with the path
	// of the copy.
	extra := c.ExtraYAML
	c.UseRepoFiles("o--r/ds.rad", []string{"ds.rad", "conf.bin"}, "/rad/o--r")
	if !slices.Equal(c.Files, []string{"conf.bin"}) || c.ExtraYAML != extra {
		t.Errorf("Files %v, ExtraYAML %q, want conf.bin and the ExtraYAML unchanged", c.Files, c.ExtraYAML)
	}
	if !slices.Contains(c.Skipped, SkippedKey{"draft-confidence", "/rad/o--r/conf.bin", whyUnknown}) || len(c.Skipped) != len(want) {
		t.Errorf("skipped %+v, want draft-confidence with the copy's path", c.Skipped)
	}
}

// The settings that only the card's image knows, and the reasons the user
// reads for the keys that are not used.
func TestForkSettings(t *testing.T) {
	const (
		own  = "see `ghcr.io/x/radiance-lab:1`\n"
		yaml = "```yaml\nmemory:\n  gpu-headroom-mib: 512\n  new-size: 1\n  new-dir: /tier\nscheduler:\n  mixed-step: 4\n" +
			"models:\n  m:\n    model: /models/m.rad\n    tp: 1\n    kv-cache-dtype: i8\n" +
			"    place-shadow-slots: 4\n    new-list: [a, b]\n    draft-confidence: /models/conf.bin\n    gone: /models/gone.bin\n    kld-ref: x\n```\n"
	)
	for name, tc := range map[string]struct {
		card               string
		keys               []string
		yaml, instanceYAML string
		why                map[string]string
	}{
		"blocks": {
			card: own + yaml,
			keys: []string{"draft-confidence", "memory.new-size", "new-list", "place-shadow-slots", "scheduler.mixed-step"},
			yaml: "draft-confidence: /rad/o--r/conf.bin\nkv-cache-dtype: i8\nnew-list:\n  - a\n  - b\nplace-shadow-slots: 4\n",

			instanceYAML: "memory:\n  gpu-headroom-mib: 512\n  new-size: 1\nscheduler:\n  mixed-step: 4\n",
			why: map[string]string{"draft-confidence": whyForkKey, "memory.new-size": whyForkKey, "new-list": whyForkKey, "place-shadow-slots": whyForkKey,
				"scheduler.mixed-step": whyForkKey, "memory.new-dir": whyPath, "gone": whyPath, "kld-ref": whyTest},
		},
		"no image": {
			card: yaml, yaml: "kv-cache-dtype: i8\n", instanceYAML: "memory:\n  gpu-headroom-mib: 512\n",
			why: map[string]string{"draft-confidence": whyUnknown, "memory.new-size": whyUnknown, "new-list": whyUnknown, "place-shadow-slots": whyUnknown,
				"scheduler.mixed-step": whyUnknown, "memory.new-dir": whyUnknown, "gone": whyUnknown, "kld-ref": whyTest},
		},
		"a command": {
			card: "```sh\ndocker run --rm --pull always -it --cpuset-cpus=0-7 --userns $(id -u) --new-engine-flag 1 x/radiance-lab:1 \\\n" +
				"  --model /models/m.rad --tp 1 --place-shadow-slots 4 --gpu-headroom-mib 96\n```\n",
			keys: []string{"place-shadow-slots"}, yaml: "place-shadow-slots: 4\n", instanceYAML: "memory:\n  gpu-headroom-mib: 96\n",
			why: map[string]string{"place-shadow-slots": whyForkKey},
		},
		"a command with a local image": {
			card: "```sh\npodman run radiance:dev --model /models/m.rad --tp 1 --place-shadow-slots 4\n```\n",
			keys: []string{"place-shadow-slots"}, yaml: "place-shadow-slots: 4\n", why: map[string]string{"place-shadow-slots": whyForkKey},
		},
		"nothing of its own": {
			card: own + "```yaml\nscheduler: {load-timeout: 900s}\nmodels:\n  m: {model: m.rad, tp: 1, kv-cache-dtype: i8}\n```\n",
			yaml: "kv-cache-dtype: i8\n", instanceYAML: "scheduler:\n  load-timeout: 900s\n", why: map[string]string{},
		},
	} {
		c, ok := FromCard(tc.card, "o--r/m.rad")
		if !ok {
			t.Errorf("%s: no settings read", name)
			continue
		}
		c.ReadCard(tc.card)
		c.UseRepoFiles("o--r/m.rad", []string{"m.rad", "conf.bin"}, "/rad/o--r")
		if !slices.Equal(c.ForkKeys(), tc.keys) || c.ForkYAML() != tc.yaml || c.ForkInstanceYAML() != tc.instanceYAML {
			t.Errorf("%s: keys %q\n%s\nand\n%s\nwant %q\n%s\nand\n%s", name, c.ForkKeys(), c.ForkYAML(), c.ForkInstanceYAML(), tc.keys, tc.yaml, tc.instanceYAML)
		}
		for _, k := range tc.keys {
			if strings.Contains(c.ExtraYAML+c.InstanceYAML, k+":") {
				t.Errorf("%s: %s is in the settings for the stock image", name, k)
			}
		}
		why := map[string]string{}
		for _, k := range c.NotUsed() {
			why[k.Key] = k.Why
		}
		if !maps.Equal(why, tc.why) {
			t.Errorf("%s: not used %v, want %v", name, why, tc.why)
		}
	}

	// A card that has only such keys is usable, but not without its image.
	c, _ := FromCard("```yaml\nmodels:\n  m: {model: m.rad, place-shadow-slots: 4}\n```\n", "o--r/m.rad")
	if !c.Empty() {
		t.Error("a card without an image: its unknown keys count as settings")
	}
	if c.ReadCard(own); c.Empty() {
		t.Error("the settings of the card's image count as nothing")
	}
}

// The flags in front of a container's image are docker's or podman's.
func TestAfterImage(t *testing.T) {
	for line, want := range map[string]string{
		"radiance --model a --tp 2":                                       "radiance --model a --tp 2",
		"docker run x/r:1 --tp 2":                                         "--tp 2",
		"sudo podman run --rm --device /dev/kfd -it x/r:1 --tp 2":         "--tp 2",
		"docker run -d -p 80:80 -p81:81 --name=a x/r:1 --tp 2":            "--tp 2",
		"docker run -itv /a:/b x/r:1 --tp 2":                              "--tp 2",
		"A=1 docker container run --privileged $IMAGE --tp 2":             "--tp 2",
		`docker run --user "$(id -u):$(id -g)" "$image" --tp 2`:           "--tp 2",
		"docker run --group-add $(getent group a | cut -d: -f3) i --tp 2": "--tp 2",
		"docker pull x/r:1 && /usr/bin/docker run --pull always x/r:1 a":  "a",
		"docker run --rm -- x/r:1 --tp 2":                                 "--tp 2",
		"docker run --rm":                                                 "docker run --rm",
	} {
		if got := strings.Join(afterImage(shellFields(line)), " "); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

// A key that needs another part of the publisher's setup is not applied,
// so nothing downloads for it, although the repo has a file with the name
// it holds: that can be a second model.
func TestUseRepoFilesNotForSetupKeys(t *testing.T) {
	text := "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n"
	repo := []string{"m.rad"}
	for _, key := range slices.Sorted(maps.Keys(setupKeys)) {
		text += "    " + key + ": /models/" + key + ".rad\n"
		repo = append(repo, key+".rad")
	}
	c, ok := FromConfigFile("a.yaml", text, "o--r/m.rad")
	if !ok {
		t.Fatal("not read")
	}
	before := slices.Clone(c.Skipped)
	c.UseRepoFiles("o--r/m.rad", repo, "/rad/o--r")
	if len(c.Files) != 0 || c.ExtraYAML != "" {
		t.Errorf("Files %v, ExtraYAML %q, want none", c.Files, c.ExtraYAML)
	}
	if len(before) != len(setupKeys) || !slices.Equal(c.Skipped, before) {
		t.Errorf("skipped %+v, want %+v", c.Skipped, before)
	}
}

// A file that Radiance writes is never a file of the repo, although the
// repo has one with its name. An input file is.
func TestUseRepoFilesNotForOutputs(t *testing.T) {
	const keys = "    prefix-cache-save: /models/cache.bin\n    kld-progress: /models/progress.json\n" +
		"    capabilities-cache: /models/caps.json\n    voice-dir: /models/voices\n    control-vector-file: /models/v.gguf\n"
	repo := []string{"m.rad", "cache.bin", "progress.json", "caps.json", "voices/a.wav", "v.gguf"}
	c, ok := FromConfigFile("a.yaml", "server:\n  capabilities-cache: /models/caps.json\nmodels:\n  m:\n    model: /models/m.rad\n"+keys, "o--r/m.rad")
	if !ok || c.ExtraYAML != "" {
		t.Fatalf("got %+v, %v: a path of the publisher's machine is applied", c, ok)
	}
	c.UseRepoFiles("o--r/m.rad", repo, "/rad/o--r")
	if len(c.Files) != 1 || c.Files[0] != "v.gguf" || c.ExtraYAML != "control-vector-file: /rad/o--r/v.gguf\n" {
		t.Errorf("Files %v, ExtraYAML %q, want only the control vector", c.Files, c.ExtraYAML)
	}
	var left []string
	for _, k := range c.Skipped {
		left = append(left, k.Key)
	}
	if want := []string{"kld-progress", "prefix-cache-save", "voice-dir"}; !slices.Equal(left, want) {
		t.Errorf("skipped %v, want %v", left, want)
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
	if c.InstanceYAML != "memory:\n  gpu-headroom-mib: 512\n" {
		t.Errorf("InstanceYAML %q", c.InstanceYAML)
	}
	why := map[string]string{}
	for _, s := range c.Skipped {
		why[s.Key] = s.Why
	}
	want := map[string]string{
		"override-chat-template": whyPath,
		"debug-graph":            whyTest, "some-future-key": whyUnknown,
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
	if c.InstanceYAML != "memory:\n  gpu-headroom-mib: 96\n" || len(c.Skipped) != 0 {
		t.Errorf("InstanceYAML %q, Skipped %+v", c.InstanceYAML, c.Skipped)
	}
	if !strings.Contains(c.Quote, "--model /models/big-iq4.rad") {
		t.Errorf("Quote %q", c.Quote)
	}
	small, _ := FromCard(commandCard, "o--r/small-iq4.rad")
	if small.TP != 1 || small.MaxModelLen != 32768 || small.Name != "" {
		t.Errorf("second command: %+v", small)
	}
}

// The settings of the whole instance come from the blocks of a config, or
// from a command line's flags and RADIANCE_KERNELS. What depends on the
// author's machine, and what Radiance does not know, is left out.
func TestFromCardInstanceSettings(t *testing.T) {
	yamlText := func(blocks string) string {
		return "```yaml\n" + blocks + "models:\n  m:\n    model: /models/m.rad\n    tp: 1\n```\n"
	}
	command := func(text string) string { return "```sh\n" + text + "\n```\n" }
	const kernels = "server:\n  kernels: libr4d,spechub\n"
	for name, tc := range map[string]struct {
		card, want string
		keys       []string
		skipped    map[string]string
	}{
		"all four blocks": {
			card: yamlText("server:\n  port: 9000\n  kernels: [spechub, libr4d]\n  api-key: x\n" +
				"memory:\n  gpu-headroom-mib: 512\n  host-mib: 65536\n  disk-tier: /mnt/x\n  new-size: 1\n" +
				"scheduler:\n  load-timeout: 1800s\n  warm-up: false\n  mixed-step: 4\n" +
				"plugin-options:\n  ds41: {tail-min: 512, mode: \"off\", profile: /home/me/p.json, dirs: [a, ~/b]}\n  other: ./x\n"),
			want: "memory:\n  gpu-headroom-mib: 512\nplugin-options:\n  ds41:\n    mode: \"off\"\n    tail-min: 512\n" +
				"scheduler:\n  load-timeout: 1800s\n  warm-up: false\nserver:\n  kernels: spechub,libr4d\n",
			keys: []string{"memory.gpu-headroom-mib", "scheduler.load-timeout", "scheduler.warm-up", "server.kernels",
				"plugin-options.ds41.mode", "plugin-options.ds41.tail-min"},
			skipped: map[string]string{"memory.host-mib": whyMachine, "memory.disk-tier": whyMachine, "memory.new-size": whyUnknown,
				"scheduler.mixed-step": whyUnknown, "plugin-options.ds41.profile": whyPath, "plugin-options.ds41.dirs": whyPath},
		},
		"flags": {
			card: command("radiance --model m.rad --tp 1 --kernels libr4d:spechub --gpu-headroom-mib 512 --load-timeout 900s --host-mib 4096 --port 9000"),
			want: "memory:\n  gpu-headroom-mib: 512\nscheduler:\n  load-timeout: 900s\n" + kernels,
			keys: []string{"memory.gpu-headroom-mib", "scheduler.load-timeout", "server.kernels"}, skipped: map[string]string{"host-mib": whyMachine},
		},
		"variable in front": {card: command("RADIANCE_KERNELS=libr4d:spechub radiance --model m.rad --tp 1"), want: kernels, keys: []string{"server.kernels"}},
		"variable of a container": {card: command("podman run -e 'RADIANCE_KERNELS=libr4d, spechub' x/radiance:1 --model m.rad --tp 1"),
			want: kernels, keys: []string{"server.kernels"}},
		"--env": {card: command("docker run --env=RADIANCE_KERNELS=libr4d,spechub x/radiance:1 \\\n  --model m.rad --tp 1"), want: kernels, keys: []string{"server.kernels"}},
		"the flag wins": {card: command("RADIANCE_KERNELS=libref radiance --model m.rad --tp 1 --kernels libr4d,spechub"),
			want: kernels, keys: []string{"server.kernels"}},
		"no names":     {card: yamlText("server:\n  kernels: \"\"\nmemory: 5\nscheduler:\n")},
		"no such list": {card: yamlText("server:\n  kernels: [1, 2]\n")},
	} {
		c, ok := FromCard(tc.card, "o--r/m.rad")
		if !ok {
			t.Errorf("%s: no settings read", name)
			continue
		}
		if c.InstanceYAML != tc.want || !slices.Equal(c.InstanceKeys(), tc.keys) || c.ExtraYAML != "" {
			t.Errorf("%s: InstanceYAML\n%s\nwant\n%s\nkeys %q, ExtraYAML %q", name, c.InstanceYAML, tc.want, c.InstanceKeys(), c.ExtraYAML)
		}
		skipped := map[string]string{}
		for _, k := range c.Skipped {
			skipped[k.Key] = k.Why
		}
		if !maps.Equal(skipped, tc.skipped) {
			t.Errorf("%s: skipped %v, want %v", name, skipped, tc.skipped)
		}
	}
	if (CardSettings{InstanceYAML: kernels}).Empty() {
		t.Error("settings for the instance alone are empty")
	}

	// A repo file is never taken for a setting of the instance.
	c, _ := FromCard(yamlText("plugin-options:\n  ds41: {profile: /home/me/p.json}\nscheduler:\n  new-file: /home/me/p.json\n"), "o--r/m.rad")
	c.UseRepoFiles("o--r/m.rad", []string{"m.rad", "p.json"}, "/rad/o--r")
	if len(c.Files) != 0 || c.ExtraYAML != "" || len(c.Skipped) != 2 {
		t.Errorf("Files %v, ExtraYAML %q, Skipped %+v", c.Files, c.ExtraYAML, c.Skipped)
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
	if c.InstanceYAML != "scheduler:\n  load-timeout: 900s\n" || len(c.Skipped) != 0 {
		t.Errorf("InstanceYAML %q, Skipped %+v", c.InstanceYAML, c.Skipped)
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

// lora holds NAME=PATH, once or in a list. The path becomes the copy's and
// the name stays, since Radiance refuses the whole config for a value with
// no name. A list is applied whole or not at all. edit-lora is applied
// when it names an adapter that is.
func TestUseRepoFilesLora(t *testing.T) {
	repo := []string{"m.rad", "turbo.safetensors", "loras/style.safetensors", "a/two.safetensors", "b/two.safetensors"}
	const turbo, style = "turbo=/rad/o--r/turbo.safetensors", "style=/rad/o--r/loras/style.safetensors"
	for _, tc := range []struct {
		name, keys string
		// extra is the ExtraYAML, files the Files and skipped the keys left
		// out, joined with commas.
		extra, files, skipped string
	}{
		{"one", "lora: turbo=/models/turbo.safetensors", "lora: " + turbo + "\n", "turbo.safetensors", ""},
		{"a list", "lora: [turbo=/models/turbo.safetensors, style=/srv/style.safetensors]",
			"lora:\n    - " + turbo + "\n    - " + style + "\n", "loras/style.safetensors,turbo.safetensors", ""},
		{"a list of one", "lora: [turbo=/models/turbo.safetensors]", "lora: " + turbo + "\n", "turbo.safetensors", ""},
		{"an = in the path", "lora: turbo=/models/v=2/turbo.safetensors", "lora: " + turbo + "\n", "turbo.safetensors", ""},

		{"no name", "lora: /models/turbo.safetensors", "", "", "lora"},
		{"an empty name", "lora: =/models/turbo.safetensors", "", "", "lora"},
		{"no path", "lora: turbo=", "", "", "lora"},
		{"not in the repo", "lora: turbo=/models/gone.safetensors", "", "", "lora"},
		{"two files with the name", "lora: two=/models/two.safetensors", "", "", "lora"},
		{"a list with one not in the repo", "lora: [turbo=/models/turbo.safetensors, x=/models/gone.safetensors]", "", "", "lora"},
		{"a list with one with no name", "lora: [turbo=/models/turbo.safetensors, /models/style.safetensors]", "", "", "lora"},
		{"a list with a name twice", "lora: [x=/models/turbo.safetensors, x=/models/style.safetensors]", "", "", "lora"},
		{"a list with a number", "lora: [turbo=/models/turbo.safetensors, 3]", "", "", "lora"},
		{"an empty list", "lora: []", "", "", "lora"},
		{"a mapping", "lora: {turbo: /models/turbo.safetensors}", "", "", "lora"},

		{"edit-lora", "lora: turbo=/models/turbo.safetensors\n    edit-lora: turbo",
			"edit-lora: turbo\nlora: " + turbo + "\n", "turbo.safetensors", ""},
		{"edit-lora with a scale", "lora: turbo=/models/turbo.safetensors\n    edit-lora: turbo:0.8",
			"edit-lora: turbo:0.8\nlora: " + turbo + "\n", "turbo.safetensors", ""},
		{"edit-lora with a colon in the name", "lora: a:b=/models/turbo.safetensors\n    edit-lora: a:b",
			"edit-lora: a:b\nlora: a:b=/rad/o--r/turbo.safetensors\n", "turbo.safetensors", ""},
		{"edit-lora of another adapter", "lora: turbo=/models/turbo.safetensors\n    edit-lora: style",
			"lora: " + turbo + "\n", "turbo.safetensors", "edit-lora"},
		{"edit-lora of an adapter left out", "lora: turbo=/models/gone.safetensors\n    edit-lora: turbo", "", "", "edit-lora,lora"},
		{"edit-lora alone", "edit-lora: turbo", "", "", "edit-lora"},

		{"size keys", "lora: turbo=/models/turbo.safetensors\n    max-lora-rank: 8\n    lora-target-modules: q_proj,k_proj",
			"lora: " + turbo + "\nlora-target-modules: q_proj,k_proj\nmax-lora-rank: 8\n", "turbo.safetensors", ""},
		{"size keys of an adapter left out", "lora: turbo=/models/gone.safetensors\n    max-lora-rank: 8\n    lora-target-modules: q_proj",
			"", "", "lora,lora-target-modules,max-lora-rank"},
		{"size keys with max-loras", "lora: turbo=/models/gone.safetensors\n    max-lora-rank: 8\n    max-loras: 2",
			"max-lora-rank: 8\nmax-loras: 2\n", "", "lora"},
		{"size keys with both", "lora: turbo=/models/turbo.safetensors\n    max-lora-rank: 8\n    max-loras: 2",
			"lora: " + turbo + "\nmax-lora-rank: 8\nmax-loras: 2\n", "turbo.safetensors", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := FromConfigFile("a.yaml", "models:\n  m:\n    model: /models/m.rad\n    "+tc.keys+"\n", "o--r/m.rad")
			if !ok {
				t.Fatal("not read")
			}
			before := slices.Clone(c.Skipped)
			c.UseRepoFiles("o--r/m.rad", repo, "/rad/o--r")
			if c.ExtraYAML != tc.extra {
				t.Errorf("ExtraYAML %q, want %q", c.ExtraYAML, tc.extra)
			}
			if got := strings.Join(c.Files, ","); got != tc.files {
				t.Errorf("Files %q, want %q", got, tc.files)
			}
			var left []string
			for _, k := range c.Skipped {
				left = append(left, k.Key)
				if !slices.Contains(before, k) {
					t.Errorf("skipped %+v, want it as before: %+v", k, before)
				}
			}
			if got := strings.Join(left, ","); got != tc.skipped {
				t.Errorf("skipped %q, want %q", got, tc.skipped)
			}
		})
	}
}

// Radiance refuses the keys that size adapter slots when there is no slot.
// They stay out until UseRepoFiles applies lora, which does not run when the
// repo's file list cannot be read, but for a max-loras of 1 or more.
func TestLoraSizeKeys(t *testing.T) {
	const sizes = "max-lora-rank: 8\n    lora-target-modules: q_proj"
	for keys, applied := range map[string]bool{
		sizes: false,
		sizes + "\n    lora: turbo=/models/turbo.safetensors": false,
		sizes + "\n    lora-dir: /models/loras":               false,
		sizes + "\n    max-loras: 0":                          false,
		sizes + "\n    max-loras: 1":                          true,
		sizes + "\n    max-loras: \"2\"":                      true,
	} {
		c, ok := FromConfigFile("a.yaml", "models:\n  m:\n    model: /models/m.rad\n    "+keys+"\n", "o--r/m.rad")
		if !ok {
			t.Fatal("not read")
		}
		for _, want := range []SkippedKey{{"max-lora-rank", "8", whyNeedsLora}, {"lora-target-modules", "q_proj", whyNeedsLora}} {
			if inYAML := strings.Contains(c.ExtraYAML, want.Key+": "+want.Value+"\n"); inYAML != applied {
				t.Errorf("%q: %s in the ExtraYAML is %v, want %v: %q", keys, want.Key, inYAML, applied, c.ExtraYAML)
			}
			if skipped := slices.Contains(c.Skipped, want); skipped == applied {
				t.Errorf("%q: %s skipped is %v, want %v: %+v", keys, want.Key, skipped, !applied, c.Skipped)
			}
		}
	}
}

// A command line gives --lora once for each adapter: all of them count,
// not only the last.
func TestUseRepoFilesLoraFlags(t *testing.T) {
	const card = "```sh\nradiance --model /models/m.rad --tp 1 --lora a=/models/a.safetensors --lora=b=/models/b.safetensors --edit-lora b:0.5\n```\n"
	for _, tc := range []struct {
		repo                  []string
		extra, files, skipped string
	}{
		{[]string{"a.safetensors", "b.safetensors"},
			"edit-lora: b:0.5\nlora:\n    - a=/rad/o--r/a.safetensors\n    - b=/rad/o--r/b.safetensors\n", "a.safetensors,b.safetensors", ""},
		{[]string{"b.safetensors"}, "", "", "edit-lora,lora"},
	} {
		c, ok := FromCard(card, "o--r/m.rad")
		if !ok {
			t.Fatal("not read")
		}
		c.UseRepoFiles("o--r/m.rad", tc.repo, "/rad/o--r")
		var left []string
		for _, k := range c.Skipped {
			left = append(left, k.Key)
		}
		if c.ExtraYAML != tc.extra || strings.Join(c.Files, ",") != tc.files || strings.Join(left, ",") != tc.skipped {
			t.Errorf("repo %v: ExtraYAML %q, Files %v, skipped %v, want %q, %q, %q",
				tc.repo, c.ExtraYAML, c.Files, left, tc.extra, tc.files, tc.skipped)
		}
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

// The memory that a source is made for is read from a config file and from a
// command, and not applied.
func TestCardSettingsMemory(t *testing.T) {
	const config = "memory: {host-mib: 105472, gpu-memory-mib: 32256}\nmodels:\n  m: {model: /models/m.rad, tp: 4}\n"
	file, ok := FromConfigFile("tp4.yaml", config, "o--r/m.rad")
	if !ok || file.HostMiB != 105472 || file.GPUMiB != 32256 || file.InstanceYAML != "" {
		t.Errorf("config file: %+v", file)
	}
	cmd, ok := FromCard("```sh\nradiance --model /models/m.rad --tp 4 --host-mib 4096 --gpu-memory-mib 15000\n```\n", "o--r/m.rad")
	if !ok || cmd.HostMiB != 4096 || cmd.GPUMiB != 15000 || cmd.InstanceYAML != "" {
		t.Errorf("command: %+v", cmd)
	}
	if !file.ForFile("o--r/m.rad") || file.ForFile("o--r/big-m.rad") || file.ForFile("") {
		t.Error("the config is for m.rad only")
	}
}

func TestSameSettings(t *testing.T) {
	read := func(memory, keys string) CardSettings {
		c, ok := FromConfigFile("x.yaml", "memory: {"+memory+"}\nmodels:\n  m: {model: m.rad, tp: 2"+keys+"}\n", "m.rad")
		if !ok {
			t.Fatal("not read")
		}
		return c
	}
	base := read("", ", temp: 1")
	for _, tc := range []struct {
		memory, keys string
		want         bool
	}{
		{"", ", temp: 1", true},
		{"host-mib: 9000", ", temp: 1", true}, // not applied
		{"gpu-headroom-mib: 300", ", temp: 1", false},
		{"", ", temp: 1, max-model-len: 65536", false},
		{"", ", temp: 0.5", false},
		{"", ", temp: 1, place-shadow-slots: 4", false}, // a key of a fork
	} {
		if got := base.SameSettings(read(tc.memory, tc.keys)); got != tc.want {
			t.Errorf("%s%s: %v", tc.memory, tc.keys, got)
		}
	}
}
