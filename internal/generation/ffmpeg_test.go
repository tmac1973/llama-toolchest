package generation

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/videofile"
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

// copyClip copies a videofile test clip to dir as name.
func copyClip(t *testing.T, clip, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "videofile", "testdata", clip))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFixWebMSoundLeavesGoodFiles(t *testing.T) {
	old := runFFmpeg
	t.Cleanup(func() { runFFmpeg = old })
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("ffmpeg ran")
		return nil, nil
	}
	dir := t.TempDir()
	for _, clip := range []string{"vp8-key-opus.webm", "vp8-key-64x48-9f.webm"} {
		changed, err := FixWebMSound(context.Background(), copyClip(t, clip, dir, clip))
		if changed || err != nil {
			t.Errorf("%s: changed %v, %v", clip, changed, err)
		}
	}
}

func TestFixWebMSoundFailure(t *testing.T) {
	stubFFmpeg(t, "/usr/bin/ffmpeg", nil, "", nil)
	old := runFFmpeg
	t.Cleanup(func() { runFFmpeg = old })
	runFFmpeg = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Unknown encoder 'libopus'\n"), errors.New("exit status 1")
	}
	p := copyClip(t, "vp8-key-pcm.mkv", t.TempDir(), "clip.webm")
	before, _ := os.ReadFile(p)
	changed, err := FixWebMSound(context.Background(), p)
	if changed || err == nil || !strings.Contains(err.Error(), "Unknown encoder") {
		t.Fatalf("changed %v, %v", changed, err)
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Error("the file changed")
	}
}

// TestFixWebMSoundFFmpeg runs the real ffmpeg, when it is installed with
// libopus, on a VP8 clip with PCM16 sound.
func TestFixWebMSoundFFmpeg(t *testing.T) {
	if err := CheckWebMSound(context.Background()); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	p := copyClip(t, "vp8-key-pcm.mkv", dir, "clip.webm")
	changed, err := FixWebMSound(context.Background(), p)
	if !changed || err != nil {
		t.Fatalf("changed %v, %v", changed, err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if codec, err := videofile.WebMAudioCodec(bytes.NewReader(b), int64(len(b))); codec != "A_OPUS" || err != nil {
		t.Errorf("sound is %q, %v; want A_OPUS", codec, err)
	}
	info, err := videofile.Probe(bytes.NewReader(b), int64(len(b)))
	if err != nil && !errors.Is(err, videofile.ErrCodec) {
		t.Fatal(err)
	}
	if err == nil && info.Frames != 9 {
		t.Errorf("%d frames, want 9", info.Frames)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
