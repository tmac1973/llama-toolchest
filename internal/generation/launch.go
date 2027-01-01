package generation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// LaunchOptions adjusts a launch for special runs.
type LaunchOptions struct {
	// MaxVRAMMiB, when positive, is sd-server's --max-vram instead of the
	// instance's reservation: a measured test run uses the room the card
	// can give the instance. ace-server takes no memory limit.
	MaxVRAMMiB int
	// GPUs is the monitor's list. A ROCm launch selects its card by unique
	// id (ROCR_VISIBLE_DEVICES) when the list has one, and
	// HIP_VISIBLE_DEVICES is 0 for that one card. A Vulkan launch finds
	// its card in Vulkan's list by PCI address (see vulkanEnv).
	GPUs []monitor.GPUInfo
	// VulkanDevices lists the devices that a Vulkan program started with
	// env sees; nil means monitor.VulkanDevices. Tests set it.
	VulkanDevices func(env []string) ([]monitor.VulkanDevice, error)
	// Rig is the run of a per-job kind (PerJob), which cannot start
	// without one. The other kinds do not use it.
	Rig *RigRun
	// OnExit, when set, is called once when the program has ended, after
	// the engine notes have it. A program that does not start does not
	// call it.
	OnExit func(process.ExitInfo)
}

// RigRun is one run of skintokens-cli: the GLB file it reads, the one it
// writes, and the seed.
type RigRun struct {
	Input, Output string
	Seed          int
}

// sdMaxVRAM is sd-server's --max-vram for an instance: the test run's room,
// else the instance's budget, else its reservation; empty for none. A
// video set's limit leaves videoScratchMiB of it free (see
// videoMaxVRAMMiB).
func sdMaxVRAM(kind BackendKind, inst Instance, opts LaunchOptions) string {
	limit := 0
	switch {
	case opts.MaxVRAMMiB > 0:
		limit = opts.MaxVRAMMiB
	case inst.BudgetMiB > 0:
		limit = inst.BudgetMiB
	case inst.ReservedMiB > 0:
		limit = inst.ReservedMiB
	default:
		return ""
	}
	if kind == KindVideo {
		limit = videoMaxVRAMMiB(limit)
	}
	return maxVRAMGiB(limit)
}

// videoScratchMiB is the part of a video instance's limit that sd-server's
// --max-vram leaves free. ggml takes the scratch memory of single
// operations from a separate pool that --max-vram does not count, and when
// that allocation fails, sd-server aborts: sd.cpp's fallback to a tiled
// decode runs only when the planned graph does not fit. HunyuanVideo 1.5
// at 1280x720 on sd.cpp master-1132 filled a 30.8 GiB --max-vram in the
// decode, then failed to get 1.4 GiB of scratch with 0.7 GiB left on the
// card, and aborted at 31.2 GiB (R9700, 2026-11-26). On master-1006 the
// same decode failed in the planned graph and fell back to tiles.
const videoScratchMiB = 2048

// videoMaxVRAMMiB is the --max-vram, in MiB, for a video instance held to
// limit: videoScratchMiB less, but never below half of limit.
func videoMaxVRAMMiB(limit int) int {
	return max(limit-videoScratchMiB, limit/2)
}

// deviceEnvVar is the variable that limits a backend process to one GPU,
// by build profile backend.
var deviceEnvVar = map[string]string{
	"rocm":   "HIP_VISIBLE_DEVICES",
	"cuda":   "CUDA_VISIBLE_DEVICES",
	"vulkan": monitor.VulkanDevicesEnv,
}

// sdSlotFlags maps a model set slot to sd-server's flag for it.
var sdSlotFlags = map[string]string{
	"diffusion_model": "--diffusion-model",
	"model":           "--model",
	"llm":             "--llm",
	"llm_vision":      "--llm_vision",
	"clip_l":          "--clip_l",
	"t5xxl":           "--t5xxl",
	"tokenizer":       "--tokenizer",
	"vae":             "--vae",
	"tae":             "--tae",
	// Video sets.
	"high_noise_diffusion_model": "--high-noise-diffusion-model",
	"embeddings_connectors":      "--embeddings-connectors",
	"audio_vae":                  "--audio-vae",
	"clip_vision":                "--clip_vision",
	"audio_encoder":              "--audio-encoder",
}

// BuildBackend returns the profile backend ("rocm", "cuda", "vulkan") a
// build was made with.
func BuildBackend(b builder.BuildResult) (string, error) {
	prof, ok := builder.FindProfile(b.Profile)
	if !ok {
		return "", fmt.Errorf("build %s has unknown profile %q", b.ID, b.Profile)
	}
	return prof.Backend, nil
}

// CheckGPUVendor reports whether a build can run on the machine's GPUs:
// a rocm build needs AMD GPUs, a cuda build NVIDIA ones; a vulkan build
// runs on either. monitorVendor is monitor.GPUVendor()'s answer.
func CheckGPUVendor(backend, monitorVendor string) error {
	need := map[string]string{"rocm": "rocm", "cuda": "nvidia"}[backend]
	if need == "" || monitorVendor == "" || monitorVendor == need {
		return nil
	}
	gpus := map[string]string{"rocm": "AMD", "nvidia": "NVIDIA", "metal": "Apple"}
	return fmt.Errorf("a %s build needs %s GPUs, but this machine's GPUs are %s", backend, gpus[need], gpus[monitorVendor])
}

// InstanceDir is where an instance keeps its own files.
func InstanceDir(dataDir, id string) string {
	return filepath.Join(dataDir, "gen-instances", id)
}

// LaunchSpec returns how to run an instance: its program, arguments,
// environment and health URL. host is the address it listens on (the same
// one the router uses); a per-job kind has none, and no health URL. For an
// ace, a trellis or a skintokens instance it also (re)creates the directory
// of links to the set's files that the program reads, and for a trellis one
// it empties the server's temporary folder, so it must not be called for an
// instance that runs.
func LaunchSpec(inst Instance, set ModelSet, build builder.BuildResult, host, dataDir string, opts LaunchOptions) (process.SupervisorConfig, error) {
	var cfg process.SupervisorConfig
	if set.Kind == KindAceMusic {
		return cfg, errors.New("ACE Music runs as a container; use AceMusicSpec")
	}
	if set.Kind.PerJob() && opts.Rig == nil {
		return cfg, ErrRigNoStart
	}
	if !set.Complete {
		return cfg, fmt.Errorf("model set %s is not fully downloaded", set.ID)
	}
	if inst.Port == 0 && !set.Kind.PerJob() {
		return cfg, fmt.Errorf("instance %s has no port", inst.ID)
	}
	backend, err := BuildBackend(build)
	if err != nil {
		return cfg, err
	}
	// Metal has one GPU, so it needs no device selector.
	envVar, ok := deviceEnvVar[backend]
	if !ok && backend != "metal" {
		return cfg, fmt.Errorf("build %s uses the %s profile; generation backends need rocm, cuda, vulkan or metal", build.ID, backend)
	}
	port := strconv.Itoa(inst.Port)
	base := inst.BaseURL()
	if host == "" {
		host = "0.0.0.0"
	}

	p := argPaths{Host: host, Port: port}
	switch set.Kind {
	case KindSD, KindVideo:
		if err := CheckRecipeForBuild(set, build); err != nil {
			return cfg, err
		}
		if p.LoraDir, err = LoraDir(set); err != nil {
			return cfg, fmt.Errorf("model set %s: %w", set.ID, err)
		}
		p.MaxVRAM = sdMaxVRAM(set.Kind, inst, opts)
		// Kept and continued videos run a DGL script on the instance
		// (RenderContinue), which loads the set's files by path and reads
		// and writes in the instance's work folders. Builds without DGL
		// cannot run it; their instances start as before.
		if SetCanContinue(set) && BuildHasDGL(build) {
			if _, _, err := DGLWorkDirs(dataDir, inst.ID); err != nil {
				return cfg, err
			}
			p.ModelDirs = modelDirs(set, ContinueSlots)
		}
		cfg.Name, cfg.HealthURL = "sd-server:"+inst.ID, base+"/v1/models"
	case KindUpscale:
		p.UpscalerDir = filepath.Join(InstanceDir(dataDir, inst.ID), "upscalers")
		if err := linkModelFiles(p.UpscalerDir, set); err != nil {
			return cfg, err
		}
		// Builds with DGL upscale through a DGL script (UpscaleUsesDGL),
		// which loads the ESRGAN file from under a --model-dir.
		if UpscaleUsesDGL(build) {
			if _, _, err := DGLWorkDirs(dataDir, inst.ID); err != nil {
				return cfg, err
			}
			p.ModelDirs = modelDirs(set, []string{UpscalerSlot})
		}
		cfg.Name, cfg.HealthURL = "sd-server:"+inst.ID, base+"/v1/models"
	case KindAce:
		p.ModelsDir = filepath.Join(InstanceDir(dataDir, inst.ID), "models")
		if err := linkModelFiles(p.ModelsDir, set); err != nil {
			return cfg, err
		}
		cfg.Name, cfg.HealthURL = "ace-server:"+inst.ID, base+"/health"
	case KindTrellis:
		p.ModelsDir = filepath.Join(InstanceDir(dataDir, inst.ID), "models")
		if err := linkModelFiles(p.ModelsDir, set); err != nil {
			return cfg, err
		}
		cfg.Name, cfg.HealthURL = "trellis-server:"+inst.ID, base+"/health"
	case KindSkinTokens:
		p.ModelsDir = filepath.Join(InstanceDir(dataDir, inst.ID), "models")
		if err := linkModelFiles(p.ModelsDir, set); err != nil {
			return cfg, err
		}
		p.RigInput, p.RigOutput, p.RigSeed = opts.Rig.Input, opts.Rig.Output, strconv.Itoa(opts.Rig.Seed)
		// The program has nothing to save when it has to stop.
		cfg.Name, cfg.OneShot, cfg.StopTimeout = "skintokens-cli:"+inst.ID, true, skinTokensStopTimeout
	case KindAudioCpp:
		ac, err := AudioCppConfig(set, backend, host, inst.Port)
		if err != nil {
			return cfg, err
		}
		if p.AudioCppConfig, err = writeAudioCppConfig(InstanceDir(dataDir, inst.ID), ac); err != nil {
			return cfg, err
		}
		cfg.Name, cfg.HealthURL = "audiocpp_server:"+inst.ID, base+"/health"
	case KindVUpscale:
		if !BuildHasDGL(build) {
			return cfg, fmt.Errorf("video upscaler sets need stable-diffusion.cpp %s or newer (DGL); build %s is older. Build a newer stable-diffusion.cpp on the Builds page, or pick a newer build for this instance", VUpscaleMinBuild, build.ID)
		}
		if _, _, err := DGLWorkDirs(dataDir, inst.ID); err != nil {
			return cfg, err
		}
		// --max-vram only from master-1129 (see VUpscaleTakesMaxVRAM).
		if VUpscaleTakesMaxVRAM(build) {
			p.MaxVRAM = sdMaxVRAM(set.Kind, inst, opts)
		}
		p.ModelDirs = vupscaleModelDirs(set)
		cfg.Name, cfg.HealthURL = "sd-server:"+inst.ID, base+"/v1/models"
	}
	args, _, err := buildArgs(set, InstanceRunArgs(set, inst), inst.ExtraArgs, p)
	if err != nil {
		return cfg, err
	}
	if set.Kind == KindSD || set.Kind == KindVideo {
		args = adaptArgsForBuild(set.ID, build, args)
	}

	env := process.BuildEnv(filepath.Dir(build.BinaryPath), sdServerEnv(set.Kind, backend))
	// The device selector must not follow BuildEnv's "inherited wins"
	// rule: a stray HIP_VISIBLE_DEVICES around toolchest would put the
	// backend on the wrong GPU.
	if backend == "vulkan" {
		env = vulkanEnv(env, set.Kind, inst, opts)
	} else if envVar != "" {
		value := strconv.Itoa(models.BackendDeviceIndex(backend, inst.GPU))
		if backend == "rocm" {
			id := ""
			for _, g := range opts.GPUs {
				if g.Index == inst.GPU {
					id = g.UniqueID
					break
				}
			}
			if sel, ok := models.ROCmDeviceList([]string{id}); ok {
				// ROCr has filtered the process to this one card.
				value = "0"
				env = builder.SetEnv(env, "ROCR_VISIBLE_DEVICES", sel)
			}
		}
		env = builder.SetEnv(env, envVar, value)
	}
	if set.Kind == KindTrellis {
		// Not through BuildEnv either: with a TMPDIR around toolchest, all
		// trellis instances would share that folder (see trellisTempDir).
		tmp, err := trellisTempDir(dataDir, inst.ID)
		if err != nil {
			return cfg, err
		}
		env = builder.SetEnv(env, "TMPDIR", tmp)
	}

	cfg.BinaryPath = build.BinaryPath
	cfg.Args = args
	cfg.Env = env
	cfg.WorkDir = InstanceDir(dataDir, inst.ID)
	if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// sdServerEnv returns the variables toolchest adds to sd-server's
// environment. A variable that is already set around toolchest wins.
//
// GGML_CUDA_REUSE_BUFFERS=0 turns off ggml's device buffer cache. From
// sd.cpp master-1116 on (its ggml 1.0.0 sync), sd.cpp turns the cache on
// while a model runs: freed GPU buffers of up to 4 GiB in total stay on the
// card for reuse. The cache is outside --max-vram, and ggml empties it only
// when the card itself is almost full, so the instance can use more than
// its reservation. Measure stopped the Wan2.2 I2V A14B Lightning set in its
// decode for this (R9700, 2026-11-22). The variable is the same for HIP
// builds, and older builds ignore it. Vulkan's cache is 1 GiB and stays on.
func sdServerEnv(kind BackendKind, backend string) []string {
	if kind == KindAce || kind == KindAudioCpp || kind == KindTrellis || kind == KindSkinTokens || (backend != "rocm" && backend != "cuda") {
		return nil
	}
	return []string{"GGML_CUDA_REUSE_BUFFERS=0"}
}

// argPaths are the values buildArgs puts in the flags toolchest adds: the
// real ones for a launch, or markers such as "<port>" for a preview (see
// DetailsForSet).
type argPaths struct {
	Host, Port string
	// MaxVRAM is --max-vram's value for sd and video sets; empty for none.
	MaxVRAM string
	// LoraDir is the folder of the set's LoRA files; empty for none.
	LoraDir string
	// UpscalerDir and ModelsDir are the instance's folders of links to its
	// set's files: UpscalerDir for an upscaler set, ModelsDir for an ace,
	// a trellis or a skintokens set.
	UpscalerDir, ModelsDir string
	// RigInput, RigOutput and RigSeed are the run of a skintokens set.
	RigInput, RigOutput, RigSeed string
	// AudioCppConfig is the audiocpp_server config file of an audiocpp
	// instance, which names its model, host and port.
	AudioCppConfig string
	// ModelDirs are the --model-dir folders of a video upscaler set, of
	// an upscaler set on a build with DGL, or of a video set that can keep
	// and continue videos (SetCanContinue) on a build with DGL.
	ModelDirs []string
}

// buildArgs returns a set's backend arguments: the flags toolchest adds,
// the set's file flags, setArgs (its RunArgs as the instance runs them,
// see InstanceRunArgs) and extra (an instance's own flags).
// fixed lists the flags toolchest added and their values, in order; file
// flags are not in it. It has no side effects, so the Details dialog can
// show the command without making an instance's folders.
func buildArgs(set ModelSet, setArgs, extra []string, p argPaths) (args []string, fixed [][2]string, err error) {
	add := func(flag, value string) {
		args = append(args, flag, value)
		fixed = append(fixed, [2]string{flag, value})
	}
	switch set.Kind {
	case KindSD, KindVideo:
		add("--listen-ip", p.Host)
		add("--listen-port", p.Port)
		for _, c := range set.Components {
			if _, lora := LoraSlots[c.Slot]; lora {
				continue
			}
			flag := sdSlotFlags[c.Slot]
			if flag == "" {
				return nil, nil, fmt.Errorf("model set %s: sd-server has no flag for slot %q", set.ID, c.Slot)
			}
			args = append(args, flag, c.Path)
		}
		if p.LoraDir != "" {
			add("--lora-model-dir", p.LoraDir)
		}
		for _, d := range p.ModelDirs {
			add("--model-dir", d)
		}
		if err := CheckLoraArgs(set, append(slices.Clone(setArgs), extra...)); err != nil {
			return nil, nil, err
		}
		args = append(args, setArgs...)
		args = append(args, extra...)
		if p.MaxVRAM != "" {
			add("--max-vram", p.MaxVRAM)
		}
	case KindUpscale:
		// sd-server starts without a diffusion model and offers every
		// ESRGAN file in --hires-upscalers-dir on /sdcpp/v1/upscale. It
		// loads the upscaler for each request, so it takes no --max-vram.
		// Builds with DGL get the file's folder as --model-dir instead,
		// for the DGL script that replaced that route (UpscaleUsesDGL).
		add("--listen-ip", p.Host)
		add("--listen-port", p.Port)
		if len(p.ModelDirs) > 0 {
			for _, d := range p.ModelDirs {
				add("--model-dir", d)
			}
		} else {
			add("--hires-upscalers-dir", p.UpscalerDir)
		}
		args = append(args, setArgs...)
		args = append(args, extra...)
	case KindVUpscale:
		// sd-server starts with no model. Each job sends a DGL script
		// that loads the set's two files by path (Phase 04); DGL loads
		// models only from under a --model-dir, so the folders of the
		// files are given. No --dgl-dir: toolchest never saves scripts on
		// the server.
		//
		// --max-vram only on builds that run DGL inside it
		// (VUpscaleTakesMaxVRAM). Older ones run with no limit, and the
		// reservation is the measured peak plus a margin, as for the
		// ESRGAN upscaler.
		add("--listen-ip", p.Host)
		add("--listen-port", p.Port)
		for _, d := range p.ModelDirs {
			add("--model-dir", d)
		}
		args = append(args, setArgs...)
		args = append(args, extra...)
		if p.MaxVRAM != "" {
			add("--max-vram", p.MaxVRAM)
		}
	case KindAudioCpp:
		// audiocpp_server reads its model from a config file that
		// toolchest writes; its own web UI would skip toolchest's fixes
		// (whole-second lengths, loudness), so it stays off.
		add("--config", p.AudioCppConfig)
		fixed = append(fixed, [2]string{"--no-ui", ""})
		args = append(args, "--no-ui")
		args = append(args, extra...)
	case KindTrellis:
		// The device variable leaves the server one GPU, so that GPU is
		// 0. Without --require-gpu, a GPU that does not work means a run
		// on the CPU, with no error.
		add("--host", p.Host)
		add("--port", p.Port)
		add("--models", p.ModelsDir)
		add("--gpu", "0")
		fixed = append(fixed, [2]string{"--require-gpu", ""})
		args = append(args, "--require-gpu")
		args = append(args, extra...)
	case KindSkinTokens:
		args = append(args, "rig", p.ModelsDir, p.RigInput, p.RigOutput)
		// The device variable leaves the program one GPU, and auto takes
		// the first GPU it sees.
		add("--device", "auto")
		add("--beams", strconv.Itoa(SkinTokensBeams))
		add("--seed", p.RigSeed)
	case KindAce:
		// No --keep-loaded: loading one part at a time peaked at about
		// 7.2 GB of VRAM and idled at 0.3 GB on the R9700, against about
		// 20 GB held with --keep-loaded, for the same speed.
		add("--host", p.Host)
		add("--port", p.Port)
		add("--models", p.ModelsDir)
		add("--max-batch", "1")
		args = append(args, extra...)
	default:
		return nil, nil, fmt.Errorf("model set %s has unknown kind %q", set.ID, set.Kind)
	}
	return args, fixed, nil
}

// maxVRAMGiB renders a reservation for sd-server's --max-vram: GiB, rounded
// down to one decimal place, so sd.cpp plans inside the reservation.
func maxVRAMGiB(mib int) string {
	tenths := mib * 10 / 1024
	return fmt.Sprintf("%d.%d", tenths/10, tenths%10)
}

// linkModelFiles fills dir with links to a set's files, and nothing else:
// ace-server loads whatever GGUF files its --models directory holds, and
// sd-server offers every file in its --hires-upscalers-dir.
func linkModelFiles(dir string, set ModelSet) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, c := range set.Components {
		if c.Path == "" {
			return fmt.Errorf("model set %s: %s file missing", set.ID, c.Slot)
		}
		if err := os.Symlink(c.Path, filepath.Join(dir, filepath.Base(c.Path))); err != nil {
			return fmt.Errorf("linking %s: %w", c.Slot, err)
		}
	}
	return nil
}
