package generation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const encodersOut = `Encoders:
 V..... = Video
 ------
 V....D libvpx               libvpx VP8 (codec vp8)
 V....D libvpx-vp9           libvpx VP9 (codec vp9)
 A....D libopus              libopus Opus (codec opus)
 A....D pcm_s16le            PCM signed 16-bit little-endian
`

func stubFFmpeg(t *testing.T, path string, lookErr error, out string, runErr error) {
	t.Helper()
	oldLook, oldList := lookFFmpeg, listEncoders
	t.Cleanup(func() { lookFFmpeg, listEncoders = oldLook, oldList })
	lookFFmpeg = func() (string, error) { return path, lookErr }
	listEncoders = func(context.Context, string) ([]byte, error) { return []byte(out), runErr }
}

func TestCheckWebMSound(t *testing.T) {
	cases := []struct {
		name    string
		lookErr error
		out     string
		runErr  error
		want    string // "" for no error, else a part of the message
	}{
		{name: "both encoders", out: encodersOut},
		{name: "not installed", lookErr: errors.New(`exec: "ffmpeg": executable file not found in $PATH`), want: "was not found"},
		{name: "no opus", out: strings.ReplaceAll(encodersOut, "libopus", "libvorbis"), want: "does not have libopus"},
		{name: "neither", out: "Encoders:\n V....D mjpeg  Motion JPEG\n", want: "does not have libvpx-vp9 or libopus"},
		{name: "run fails", runErr: errors.New("exit status 1"), want: "-encoders failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubFFmpeg(t, "/usr/bin/ffmpeg", c.lookErr, c.out, c.runErr)
			err := CheckWebMSound(context.Background())
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("got %v, want no error", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("got %v, want an error with %q", err, c.want)
			case c.want != "" && !strings.Contains(err.Error(), "ffmpeg"):
				t.Fatalf("error %q does not name ffmpeg", err)
			}
		})
	}
}

func TestMakesSound(t *testing.T) {
	cases := []struct {
		name string
		set  ModelSet
		want bool
	}{
		{"ltx (audio vae)", ModelSet{Kind: KindVideo, Components: []Component{{Slot: "diffusion_model"}, {Slot: "audio_vae"}}}, true},
		{"s2v (audio input)", ModelSet{Kind: KindVideo, Capabilities: []string{CapStartImage, CapAudio}}, true},
		{"wan t2v", ModelSet{Kind: KindVideo, Components: []Component{{Slot: "diffusion_model"}, {Slot: "vae"}}, Capabilities: []string{CapText}}, false},
		{"image set", ModelSet{Kind: KindSD, Components: []Component{{Slot: "audio_vae"}}}, false},
	}
	for _, c := range cases {
		if got := c.set.MakesSound(); got != c.want {
			t.Errorf("%s: MakesSound = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCatalogLTXSetsMakeSound(t *testing.T) {
	for _, id := range []string{"ltx23-distilled", "ltx25-distilled"} {
		i := slices.IndexFunc(Catalog(), func(e CatalogEntry) bool { return e.ID == id })
		if i < 0 {
			t.Fatalf("no catalog entry %s", id)
		}
		e := Catalog()[i]
		set := ModelSet{Kind: e.Kind, Components: e.Components, Capabilities: e.Capabilities}
		if !set.MakesSound() {
			t.Errorf("%s: MakesSound = false", id)
		}
	}
}
