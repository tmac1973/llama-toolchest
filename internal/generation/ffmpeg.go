package generation

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/videofile"
)

// WebMSoundEncoders are the ffmpeg encoders sd-server uses for a WebM with
// a sound track: stable-diffusion.cpp's own WebM writer is silent VP8, so
// for a clip with audio it runs ffmpeg with VP9 video and Opus sound
// (examples/common/media_io.cpp, write_video).
var WebMSoundEncoders = []string{"libvpx-vp9", "libopus"}

// MakesSound says whether a video set's WebM output has a sound track: an
// LTX set (it has an audio VAE) or a speech-to-video set (CapAudio; sd.cpp
// builds from 6cd0ef1 put the speech in the WebM).
func (m ModelSet) MakesSound() bool {
	if m.Kind != KindVideo {
		return false
	}
	if slices.ContainsFunc(m.Components, func(c Component) bool { return c.Slot == "audio_vae" }) {
		return true
	}
	return slices.Contains(m.CurrentCapabilities(), CapAudio)
}

// lookFFmpeg finds the ffmpeg sd-server will run: SD_FFMPEG_PATH when it
// is set, else ffmpeg on PATH. sd-server looks it up when it writes the
// file, and inherits toolchest's environment, so the same lookup here
// finds the same program. A variable for tests.
var lookFFmpeg = func() (string, error) {
	name := "ffmpeg"
	if p := strings.TrimSpace(os.Getenv("SD_FFMPEG_PATH")); p != "" {
		name = p
	}
	return exec.LookPath(name)
}

// listEncoders runs ffmpeg -encoders. A variable for tests.
var listEncoders = func(ctx context.Context, path string) ([]byte, error) {
	return exec.CommandContext(ctx, path, "-hide_banner", "-encoders").Output()
}

// CheckWebMSound checks that sd-server can write a WebM with sound: ffmpeg
// is there and has WebMSoundEncoders. Without them sd-server fails only
// after sampling and both decodes, and the GPU work is lost (issue #872).
// The check runs each time, so installing ffmpeg needs no restart.
func CheckWebMSound(ctx context.Context) error {
	path, err := lookFFmpeg()
	if err != nil {
		return fmt.Errorf("a WebM video with sound needs ffmpeg, and it was not found (%w). Install ffmpeg (with the libvpx-vp9 and libopus encoders) where llama-toolchest runs, or set SD_FFMPEG_PATH. Animated WebP and AVI do not need it", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := listEncoders(ctx, path)
	if err != nil {
		return fmt.Errorf("a WebM video with sound needs ffmpeg, and %s -encoders failed: %w", path, err)
	}
	if missing := missingEncoders(out, WebMSoundEncoders); len(missing) > 0 {
		return fmt.Errorf("a WebM video with sound needs ffmpeg with the %s encoders; %s does not have %s. Install an ffmpeg that has them, or set SD_FFMPEG_PATH to one",
			strings.Join(WebMSoundEncoders, " and "), path, strings.Join(missing, " or "))
	}
	return nil
}

// missingEncoders returns the names in want that ffmpeg -encoders output
// does not list. Each encoder line is the flags, the name, then the
// description: " V....D libvpx-vp9  libvpx VP9 (codec vp9)".
func missingEncoders(out []byte, want []string) []string {
	have := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 {
			have[f[1]] = true
		}
	}
	var missing []string
	for _, w := range want {
		if !have[w] {
			missing = append(missing, w)
		}
	}
	return missing
}

// webmAudioOK are the audio codecs the WebM format allows.
var webmAudioOK = []string{"A_OPUS", "A_VORBIS"}

// runFFmpeg runs ffmpeg with args and returns what it wrote to stderr. A
// variable for tests.
var runFFmpeg = func(ctx context.Context, path string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stderr.Bytes(), err
}

// FixWebMSound makes the sound of the WebM file at path Opus when it is
// another codec, and reports whether it changed the file. Some sd-server
// builds (master-1163, examples/common/media_io.cpp) write a WebM video
// with its sound as PCM16, which WebM does not allow: browsers may play
// it silent, and ffmpeg will not copy that sound into another WebM. Newer
// builds encode the sound with ffmpeg as Opus, and their files are left
// as they are. The video is copied, not encoded again. The sound becomes
// Opus at 128 kbit/s, as Haruspex encodes it.
func FixWebMSound(ctx context.Context, path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return false, err
	}
	codec, err := videofile.WebMAudioCodec(f, st.Size())
	f.Close()
	if err != nil {
		return false, fmt.Errorf("reading the WebM's sound track: %w", err)
	}
	if codec == "" || slices.Contains(webmAudioOK, codec) {
		return false, nil
	}
	bin, err := lookFFmpeg()
	if err != nil {
		return false, fmt.Errorf("the WebM's sound is %s, which WebM does not allow, and ffmpeg was not found to make it Opus: %w", codec, err)
	}
	tmp := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".opus.webm")
	defer os.Remove(tmp)
	out, err := runFFmpeg(ctx, bin, "-hide_banner", "-loglevel", "error", "-nostdin", "-y",
		"-i", path, "-map", "0:v", "-map", "0:a", "-c:v", "copy", "-c:a", "libopus", "-b:a", "128k",
		"-f", "webm", tmp)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return false, fmt.Errorf("ffmpeg could not make the WebM's %s sound Opus: %v: %s", codec, err, msg)
	}
	if err := os.Rename(tmp, path); err != nil {
		return false, err
	}
	return true, nil
}
