package generation

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// ACE Music v1 Flash (KindAceMusic) runs as its own service, `acemusic
// serve`, from a container image: a Rust service that drives a vLLM
// language model and PyTorch audio models. Its set is the part of the
// Hugging Face repo the service loads, one component per file, with the
// file's path in the repo as the slot. The service is given the folder
// that holds them.
const (
	// AceMusicRepo holds the model.
	AceMusicRepo = "ACE-Music/ACE-Music-V1-Flash"
	// AceMusicRevision is the commit the app downloads, the one the image
	// was tested with.
	AceMusicRevision = "24af681c6be59f85cca8213a898de2e0b854ea04"
	// AceMusicImageROCm and AceMusicImageCUDA are the images instances
	// run on AMD and NVIDIA GPUs. Built from containers/acemusic and
	// published to GHCR by the acemusic-image workflow.
	AceMusicImageROCm = "ghcr.io/tmac1973/acemusic-rocm:v0.1.2"
	AceMusicImageCUDA = "ghcr.io/tmac1973/acemusic-cuda:v0.1.2"
	// aceMusicImagePrefix starts the name of every image of ours, for
	// either GPU platform.
	aceMusicImagePrefix = "ghcr.io/tmac1973/acemusic-"
	// AceMusicAttributionURL is where the "ACE Music" link that the
	// weights license asks for points.
	AceMusicAttributionURL = "https://acemusic.ai"
	// AceMusicLicenseURL is the weights license.
	AceMusicLicenseURL = "https://huggingface.co/ACE-Music/ACE-Music-V1-Flash/blob/main/LICENSE"
	// AceMusicReservationMiB is an instance's reservation until Measure:
	// what Measure set on an R9700 with its 3-minute song (peak 10,044
	// MiB, the audio models at their cap, plus 10%, rounded up to 512 MiB).
	AceMusicReservationMiB = 11264
)

// aceMusicFiles are the files of the repo the service loads (lm/, dit/,
// decoder/ and config.json), at AceMusicRevision, with their sizes.
var aceMusicFiles = []struct {
	path  string
	bytes int64
}{
	{"config.json", 1304},
	{"decoder/config.json", 144},
	{"decoder/weights.safetensors", 724341928},
	{"dit/config.json", 2580},
	{"dit/tokenizer/merges.txt", 3353259},
	{"dit/tokenizer/tokenizer.json", 12807982},
	{"dit/tokenizer/tokenizer_config.json", 16709},
	{"dit/tokenizer/vocab.json", 6722759},
	{"dit/weights.safetensors", 5875962576},
	{"lm/chat_template.jinja", 7755},
	{"lm/config.json", 2671},
	{"lm/loop/config.json", 105},
	{"lm/loop/weights.safetensors", 8397032},
	{"lm/model.safetensors", 3896914424},
	{"lm/preprocessor_config.json", 390},
	{"lm/processor_config.json", 1192},
	{"lm/tokenizer.json", 26084173},
	{"lm/tokenizer_config.json", 1167},
}

// AceMusicSlots are an ACE Music set's slots: the repo paths of its files.
func AceMusicSlots() []string {
	out := make([]string, len(aceMusicFiles))
	for i, f := range aceMusicFiles {
		out[i] = f.path
	}
	return out
}

func aceMusicComponents() []Component {
	out := make([]Component, len(aceMusicFiles))
	for i, f := range aceMusicFiles {
		out[i] = Component{Slot: f.path, Repo: AceMusicRepo, File: f.path, Revision: AceMusicRevision, Bytes: f.bytes}
	}
	return out
}

// AceMusicModelDir is the folder an ACE Music set's files are in, which
// the service is given as its model folder: each file's path with its
// repo path cut off the end. "" when the set has no file on disk, or
// when its files are not all in one folder.
func AceMusicModelDir(set ModelSet) string {
	dir := ""
	for _, c := range set.Components {
		if c.Path == "" {
			return ""
		}
		rel := filepath.FromSlash(c.Slot)
		base, ok := strings.CutSuffix(c.Path, string(filepath.Separator)+rel)
		if !ok || (dir != "" && base != dir) {
			return ""
		}
		dir = base
	}
	return dir
}

// AceMusicFileIsModel reports whether an ACE Music slot is a weights file,
// the only kind CheckFileFormat can check; the others are configs,
// tokenizers and a template, which the pinned sizes vouch for.
func AceMusicFileIsModel(slot string) bool {
	return path.Ext(slot) == ".safetensors"
}

// IsAceMusicSlot reports whether slot is one of an ACE Music set's files.
func IsAceMusicSlot(slot string) bool {
	return slices.ContainsFunc(aceMusicFiles, func(f struct {
		path  string
		bytes int64
	}) bool {
		return f.path == slot
	})
}

// UsesBuild reports whether a kind's instances run a build of a backend
// project. ACE Music runs from an image instead.
func (k BackendKind) UsesBuild() bool {
	return k != KindAceMusic
}

// CheckSetFile is CheckFileFormat for a file of a set of the given kind.
// An ACE Music set's configs, tokenizers and template are not model
// files; only its weights are checked.
func CheckSetFile(kind BackendKind, slot, path string) error {
	if kind == KindAceMusic && !AceMusicFileIsModel(slot) {
		return nil
	}
	return CheckFileFormat(slot, path)
}

// The container's fixed values.
const (
	// AceMusicContainerPort is where the image's socat forwards to the
	// service, which itself listens on 127.0.0.1 only.
	AceMusicContainerPort = 8080
	// LabelGenInstance marks a generation instance's container with the
	// instance's ID, so leftovers can be found and removed.
	LabelGenInstance = "llama-toolchest.gen-instance"
	// LabelGenImage is the image the container was made from.
	LabelGenImage = "llama-toolchest.image"
	// aceMusicLMShareMiB is the GPU memory vLLM may take for the language
	// model: weights (3.7 GiB), the KV cache below and its graphs. vLLM
	// takes it as a share of the card.
	aceMusicLMShareMiB = 5120
	// aceMusicKVCacheBytes caps vLLM's KV cache: one song needs little.
	aceMusicKVCacheBytes = 512 << 20
	// aceMusicAudioVRAMGiB caps the DiT and decoder's PyTorch memory.
	aceMusicAudioVRAMGiB = 4
	// AceMusicStopTimeout is how long the service gets to end after
	// SIGTERM; the spike saw it end within 7 s, mid-song too.
	AceMusicStopTimeout = 15 * time.Second
	// AceMusicHealthTimeout bounds a start: 138 s cold in the spike (the
	// kernels compile), not counting the image pull.
	AceMusicHealthTimeout = 10 * time.Minute
)

// AceMusicContainerName is an instance's container name, and its DNS name
// on the container network.
func AceMusicContainerName(id string) string {
	return "llama-toolchest-acemusic-" + id
}

// AceMusicDataDir is the instance's writable folder, mounted at /data:
// its songs and the kernel caches that make a second start quick. It is
// inside InstanceDir, so it goes when the instance is deleted.
func AceMusicDataDir(dataDir, id string) string {
	return filepath.Join(InstanceDir(dataDir, id), "acemusic")
}

// AceMusicPlace is where an instance's container runs, as the caller
// worked it out from the install.
type AceMusicPlace struct {
	// Network is the container network to join in a container install;
	// empty on a host install, where the container gets the engine's
	// default network and publishes its port on 127.0.0.1.
	Network string
	// Models is the set's folder at /models, read-only; Data is
	// AceMusicDataDir at /data.
	Models, Data containerapi.Mount
	// Access adds the GPU devices, groups and security options.
	Access func(*containerapi.CreateSpec)
	// Vendor is the machine's GPU vendor (monitor.GPUVendor): it picks
	// the image and how the GPU is named to the service.
	Vendor string
}

// AceMusicImageFor is the image for a machine whose GPUs are vendor
// (monitor.GPUVendor): the CUDA image on NVIDIA, else the ROCm one.
func AceMusicImageFor(vendor string) string {
	if vendor == "nvidia" {
		return AceMusicImageCUDA
	}
	return AceMusicImageROCm
}

// AceMusicInstanceImage is the image an instance runs on a machine of
// vendor: the one it stored, unless that is one of ours for the other
// GPU platform (the instance was saved on another machine, or before
// the CUDA image existed) or none.
func AceMusicInstanceImage(stored, vendor string) string {
	want := AceMusicImageFor(vendor)
	if stored == "" || (aceMusicPlatform(stored) != "" && aceMusicPlatform(stored) != aceMusicPlatform(want)) {
		return want
	}
	return stored
}

// aceMusicPlatform is "rocm" or "cuda" for an image of ours
// ("ghcr.io/tmac1973/acemusic-rocm:v0.1.2"), "" for any other image.
func aceMusicPlatform(image string) string {
	rest, ok := strings.CutPrefix(image, aceMusicImagePrefix)
	if !ok {
		return ""
	}
	platform, _, _ := strings.Cut(rest, ":")
	return platform
}

// AceMusicCDIHint explains an engine error about a CDI device: the NVIDIA
// GPU is given to the container by its CDI name, which needs the NVIDIA
// Container Toolkit's CDI file on the engine's host. "" for other errors.
func AceMusicCDIHint(err error) string {
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cdi") {
		return ""
	}
	return "the container engine has no CDI file for the NVIDIA GPUs: install the NVIDIA Container Toolkit, " +
		"run sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml on the engine's host, and start the instance again"
}

// AceMusicLMShare is vLLM's --gpu-memory-utilization for a card of
// cardMiB: aceMusicLMShareMiB of it, with three decimals.
func AceMusicLMShare(cardMiB int) (string, error) {
	if cardMiB <= aceMusicLMShareMiB {
		return "", fmt.Errorf("the GPU's memory size (%d MiB) is unknown or too small for ACE Music", cardMiB)
	}
	return fmt.Sprintf("%.3f", float64(aceMusicLMShareMiB)/float64(cardMiB)), nil
}

// AceMusicBaseURL is where toolchest reaches the instance's service: its
// published port on a host install, its container on the network in a
// container install.
func AceMusicBaseURL(inst Instance, inContainer bool) string {
	if inContainer {
		return fmt.Sprintf("http://%s:%d", AceMusicContainerName(inst.ID), AceMusicContainerPort)
	}
	return inst.BaseURL()
}

// AceMusicSpec returns the container of an ACE Music instance on gpu.
func AceMusicSpec(inst Instance, p AceMusicPlace, gpu monitor.GPUInfo) (containerapi.CreateSpec, error) {
	if inst.Port == 0 {
		return containerapi.CreateSpec{}, fmt.Errorf("instance %s has no port", inst.ID)
	}
	image := AceMusicInstanceImage(inst.Image, p.Vendor)
	share, err := AceMusicLMShare(gpu.VRAMTotalMiB)
	if err != nil {
		return containerapi.CreateSpec{}, err
	}
	cmd := []string{"--gpu-memory-utilization", share, "--kv-cache-memory-bytes", fmt.Sprint(aceMusicKVCacheBytes)}
	spec := containerapi.CreateSpec{
		Name:        AceMusicContainerName(inst.ID),
		Image:       image,
		Cmd:         append(cmd, inst.ExtraArgs...),
		Env:         []string{fmt.Sprintf("ACEMUSIC_AUDIO_VRAM_GIB=%d", aceMusicAudioVRAMGiB)},
		Labels:      map[string]string{LabelGenInstance: inst.ID, LabelGenImage: image},
		Init:        true,
		NetworkMode: p.Network,
		Mounts:      []containerapi.Mount{p.Models, p.Data},
		StopTimeout: int(AceMusicStopTimeout.Seconds()),
	}
	if p.Network == "" {
		spec.Ports = []containerapi.PortBinding{{HostIP: "127.0.0.1", HostPort: inst.Port, ContainerPort: AceMusicContainerPort}}
	}
	// On NVIDIA the container sees only its GPU (its CDI device), so
	// nothing names it; on AMD the container gets every GPU's device
	// nodes, and ROCr is told which one to use.
	if p.Vendor != "nvidia" {
		spec.Env = append([]string{"ROCR_VISIBLE_DEVICES=" + gpu.ROCrDevice()}, spec.Env...)
	}
	if p.Access != nil {
		p.Access(&spec)
	}
	return spec, nil
}

// AceMusicReady reads the service's /api/info: ready once its models
// are loaded and its warm-up song is done ("ready"), an error when that
// failed or the answer is not JSON (not the ACE Music service), else
// still starting ("cold", "warming").
func AceMusicReady(body []byte) (bool, error) {
	var info struct {
		Readiness string `json:"readiness"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return false, fmt.Errorf("the service's /api/info answer is not JSON: %w", err)
	}
	switch info.Readiness {
	case "ready":
		return true, nil
	case "failed":
		return false, errors.New("the service could not load its models or play its warm-up song; its log says why")
	}
	return false, nil
}
