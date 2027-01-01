package radiance

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The image of real model cards. testdata/card_images.json has, for each
// card, the lines that name an image or look like it, at a revision of the
// repo. These are all the cards of a survey of 525 that name an image of
// their own, and some that must give none.
func TestCardImageOfRealCards(t *testing.T) {
	raw, err := os.ReadFile("testdata/card_images.json")
	if err != nil {
		t.Fatal(err)
	}
	var cards []struct {
		Repo, Text, Image string
		Local             bool
	}
	if err := json.Unmarshal(raw, &cards); err != nil {
		t.Fatal(err)
	}
	var public, local, none int
	for _, c := range cards {
		switch {
		case c.Image == "":
			none++
		case c.Local:
			local++
		default:
			public++
		}
		if ref, isLocal := CardImage(c.Text); ref != c.Image || isLocal != c.Local {
			t.Errorf("%s: got %q, local %v, want %q, %v", c.Repo, ref, isLocal, c.Image, c.Local)
		}
	}
	if public != 19 || local != 12 || none != 5 {
		t.Errorf("%d public, %d local and %d without an image, want 19, 12 and 5", public, local, none)
	}
}

func TestCardImage(t *testing.T) {
	const digest = "@sha256:d6271c8935f69d95fac8a3d15a3087d7880fc9c75740492ee23438087c17be4e"
	block := func(lines ...string) string { return "```sh\n" + strings.Join(lines, "\n") + "\n```\n" }
	for name, tc := range map[string]struct {
		card, want string
		local      bool
	}{
		"nothing":                       {card: "# A model\n"},
		"no tag":                        {card: block("docker run ghcr.io/x/radiance --tp 2")},
		"stock":                         {card: block("docker run stilldeadcode/radiance:2.14.0 --tp 2")},
		"stock on docker.io":            {card: block("podman run docker.io/stilldeadcode/radiance:2.14.0 --tp 2")},
		"stock by digest":               {card: block("podman run docker.io/stilldeadcode/radiance" + digest)},
		"built from":                    {card: block("FROM ghcr.io/x/radiance:1", "RUN make")},
		"a web page":                    {card: "See https://quay.io/repository/wvdschel/radiance?tab=tags and quay.io/repository/wvdschel/radiance."},
		"a link with a port":            {card: "Open http://radiance.lan:8000/v1 or http://127.0.0.1:8000/radiance:1"},
		"a branch":                      {card: "Build `someone/radiance:my-branch`."},
		"a path of a branch":            {card: "Build ghcr.io/someone/radiance:feature/svg."},
		"a placeholder":                 {card: block("docker run radiance:<tag> --tp 1")},
		"a mounted folder":              {card: block("docker run -v data/radiance:/models stilldeadcode/radiance:2.14.0")},
		"another engine":                {card: block("docker run vllm/vllm-openai:v0.20 --model x/y", "image: ghcr.io/open-webui/open-webui:main")},
		"stock, another in the text":    {card: block("docker run stilldeadcode/radiance:2.14.0") + "Compared with ghcr.io/x/radiance:1."},
		"stock without a tag":           {card: block("docker run stilldeadcode/radiance --tp 2") + "Compared with ghcr.io/x/radiance:1."},
		"stock in a variable":           {card: block("IMAGE=stilldeadcode/radiance"+digest) + "Compared with ghcr.io/x/radiance:1."},
		"stock only in the text":        {card: "`ghcr.io/x/radiance:1` is `stilldeadcode/radiance:2.14.0` with a plugin.", want: "ghcr.io/x/radiance:1"},
		"a name like the stock one":     {card: block("docker run stilldeadcode/radiance-beta:1 --tp 2"), want: "stilldeadcode/radiance-beta:1"},
		"a command":                     {card: block("docker run --rm \\", "  someone/radiance:1 --tp 2"), want: "someone/radiance:1"},
		"a command in the text":         {card: "Run `docker pull someone/radiance:1`.", want: "someone/radiance:1"},
		"with its registry":             {card: "Needs the image `ghcr.io/x/radiance-lab:latest`.", want: "ghcr.io/x/radiance-lab:latest"},
		"at the end of a sentence":      {card: "Needs ghcr.io/x/radiance-lab:1.2.", want: "ghcr.io/x/radiance-lab:1.2"},
		"a registry with a port":        {card: block("docker run registry.lan:5000/radiance:2"), want: "registry.lan:5000/radiance:2"},
		"a digest":                      {card: block("docker run quay.io/x/radiance" + digest), want: "quay.io/x/radiance" + digest},
		"a tag and a digest":            {card: block("docker run quay.io/x/radiance:1" + digest), want: "quay.io/x/radiance" + digest},
		"compose":                       {card: "```yaml\nservices:\n  r:\n    image: \"someone/radiance:1\"\n```\n", want: "someone/radiance:1"},
		"a list":                        {card: "- **Image:** `someone/radiance:1`\n", want: "someone/radiance:1"},
		"a variable":                    {card: block("IMAGE=someone/radiance:1", `docker run "$IMAGE" --tp 2`), want: "someone/radiance:1"},
		"the name alone":                {card: block("someone/radiance:1"), want: "someone/radiance:1"},
		"without radiance in the name":  {card: block("docker run ghcr.io/x/serving:1 radiance --tp 2"), want: "ghcr.io/x/serving:1"},
		"serves, not converts":          {card: block("docker run --entrypoint rad-convert x/radiance:old a.rad", "docker run x/radiance:new --tp 2"), want: "x/radiance:new"},
		"only converts":                 {card: block("docker run --entrypoint rad-convert x/radiance:old a.rad"), want: "x/radiance:old"},
		"its own name first":            {card: block("docker run ghcr.io/x/serving:1 radiance --tp 2", "docker run x/radiance:2 --tp 2"), want: "x/radiance:2"},
		"public before local":           {card: block("docker run radiance:dev --tp 2", "docker run x/radiance:2 --tp 2"), want: "x/radiance:2"},
		"local without a registry":      {card: block("docker run radiance:tree --tp 2"), want: "radiance:tree", local: true},
		"local on localhost":            {card: "Made with `localhost/radiance-wsl:2.13`.", want: "localhost/radiance-wsl:2.13", local: true},
		"local on a port of localhost":  {card: block("docker run localhost:5000/radiance:2"), want: "localhost:5000/radiance:2", local: true},
		"lines that end as Windows has": {card: "```sh\r\ndocker run --rm \\\r\n  someone/radiance:1 --tp 2\r\n```\r\n", want: "someone/radiance:1"},
	} {
		if ref, local := CardImage(tc.card); ref != tc.want || local != tc.local {
			t.Errorf("%s: got %q, local %v, want %q, %v", name, ref, local, tc.want, tc.local)
		}
	}
}

// ReadCard sets the image and the plugin set without any settings.
func TestReadCard(t *testing.T) {
	var c CardSettings
	c.ReadCard("Needs Radiance-KTQ and `ghcr.io/x/radiance:1`.")
	if c.Image != "ghcr.io/x/radiance:1" || c.ImageLocal || c.Plugins != KTQName || !c.Empty() {
		t.Errorf("got %+v", c)
	}
	c.ReadCard("docker run localhost/radiance:1")
	if !c.ImageLocal || c.Plugins != "" {
		t.Errorf("got %+v", c)
	}
}
