package strata

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
)

// LabelPrepare marks the throwaway container of a prepare with the
// instance's ID.
const LabelPrepare = "llama-toolchest.strata-prepare"

// prepareTimeout bounds one run of Strata's setup. A variable, so that a test
// can shorten it.
var prepareTimeout = 60 * time.Minute

// prepareLogLines is how much of the output an error shows at most, and
// tailLogLines how much when no line says what is wrong.
const (
	prepareLogLines = 40
	tailLogLines    = 20
)

// readOnlyText is in the output when Strata wants to write into a finished
// prepared folder: its image needs other files.
const readOnlyText = "Read-only file system"

// totalMemoryScript stands in front of nvidia-smi in a prepare. Strata plans
// for the free memory of each card, and the old server can still have most of
// it. The new one gets the whole cards, so the total is the right number.
const totalMemoryScript = `#!/bin/bash
exec /usr/bin/nvidia-smi "${@//memory.free/memory.total}"
`

// PrepareOptions are what Prepare gets from its caller. Only GPUs is needed.
type PrepareOptions struct {
	// GPUs are the readings of the instance's GPUs, in its order.
	GPUs []monitor.GPUInfo
	// OnLine gets each line of Strata's output.
	OnLine func(line string)
	// Claim gets the name of each prepared folder before Prepare looks at it
	// or makes it. The caller must keep it from RemovePrepared until the end
	// of the save.
	Claim func(name string)
	// RAMLocked says that a Strata instance runs. It has much of the RAM
	// locked.
	RAMLocked bool
	// NeedSpace is asked before Prepare makes a new prepared folder. An
	// error ends the prepare.
	NeedSpace func() error
}

// errNeedsFiles is the result of a run with a finished prepared folder that
// does not have all the files that the image needs.
var errNeedsFiles = errors.New("this image needs other prepared files")

// Prepare makes a new folder for an instance beside its own, for Commit, and
// returns the name of the prepared folder that goes with it (Model.Prepared).
// It runs Strata's setup in a throwaway container without network. The image
// must be there already. The instance can go on running.
//
// It uses the first finished prepared folder that has what the image needs,
// and makes a new one when there is none. Two prepares of the same model
// (PreparedKey) must not run at the same time.
func Prepare(ctx context.Context, eng containerrun.Engine, inst Instance, place managed.Place, opts PrepareOptions) (prepared string, err error) {
	if err := Validate(inst); err != nil {
		return "", err
	}
	key, err := PreparedKey(place.ModelsDir, inst.Model)
	if err != nil {
		return "", err
	}
	names, next, err := preparedFolders(place.ModelsDir, key, inst.Model.Prepared)
	if err != nil {
		return "", err
	}
	draftOn, hasDraft, err := draftOptions(place.ModelsDir, inst.Model)
	if err != nil {
		return "", err
	}
	draft := draftOn
	if inst.Model.NoDraft {
		draft = []string{"--mtp", "off"}
	}
	if opts.OnLine == nil {
		opts.OnLine = func(string) {}
	}
	if opts.Claim == nil {
		opts.Claim = func(string) {}
	}
	p := &preparer{eng: eng, inst: inst, place: place, opts: opts, dir: Folders.Dir(place.DataDir, inst.ID) + prepareSuffix}
	defer func() {
		if err != nil {
			prepared = ""
			err = errors.Join(err, Discard(place.DataDir, place.ModelsDir, inst.ID))
		}
	}()

	for _, name := range names {
		opts.Claim(name)
		err := p.run(ctx, name, false, draft)
		if err == nil {
			return name, nil
		}
		if !errors.Is(err, errNeedsFiles) {
			return "", err
		}
		opts.OnLine("This image needs other prepared files than those in " + name + ".")
	}

	opts.Claim(next)
	if opts.NeedSpace != nil {
		if err := opts.NeedSpace(); err != nil {
			return "", err
		}
	}
	if !hasDraft {
		return next, p.makeFolder(ctx, next, draft)
	}
	// With the draft model, so that the folder is complete for every later
	// instance.
	if err := p.makeFolder(ctx, next, draftOn); err != nil {
		if !inst.Model.NoDraft || ctx.Err() != nil {
			return "", err
		}
		// The user turned it off, perhaps because it cannot be prepared for
		// this card. An instance that needs its files gets another folder.
		opts.OnLine("The draft model could not be prepared. It is off, so the preparation goes on without it.")
		return next, p.makeFolder(ctx, next, draft)
	}
	if inst.Model.NoDraft {
		if err := p.run(ctx, next, false, draft); err != nil {
			_, removeErr := RemovePrepared(place.ModelsDir, next, nil)
			return "", errors.Join(err, removeErr)
		}
	}
	return next, nil
}

// draftOptions are the options of Strata's setup for the draft model of a
// model, and whether it can have one. Most families need no option: Strata
// uses the draft model that it finds. Qwen4 uses it only when it is told to,
// and in a GGUF it is a layer of the model's own file.
func draftOptions(modelsDir string, m Model) (options []string, hasDraft bool, err error) {
	hasFile := m.hasFile(RoleDraft)
	first := m.Files[0]
	switch {
	case m.Family != "qwen4-35b-a3b":
		return nil, hasFile, nil
	case strings.HasSuffix(first.Path, packSuffix):
		if hasFile {
			options = []string{"--mtp", "on"}
		}
		return options, hasFile, nil
	}
	f, err := os.Open(filepath.Join(modelsDir, filepath.FromSlash(first.Path)))
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	meta, err := models.ParseGGUFMetaFrom(f)
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", first.Path, err)
	}
	if meta.HasNextNTensors {
		return []string{"--mtp", "on", "--mtp-sidecar", path.Join(containerModel, linkName(first))}, true, nil
	}
	return nil, hasFile, nil
}

// preparer is one prepare.
type preparer struct {
	eng   containerrun.Engine
	inst  Instance
	place managed.Place
	opts  PrepareOptions
	dir   string // the instance's new folder
}

// makeFolder makes the prepared folder name. It has another name until it is
// finished.
func (p *preparer) makeFolder(ctx context.Context, name string, draft []string) error {
	partial := name + newSuffix()
	if err := p.run(ctx, partial, true, draft); err != nil {
		return err
	}
	root := preparedRoot(p.place.ModelsDir)
	// On the disk before it counts as finished, since it is never written
	// again.
	if err := syncFiles(filepath.Join(root, partial)); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(root, partial), filepath.Join(root, name)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(p.dir, partialFile))
}

// run makes the instance's new folder with one run of Strata's setup. files
// is the name of the prepared folder. Strata can write to it only when it is
// a new one.
func (p *preparer) run(ctx context.Context, files string, isNew bool, draft []string) error {
	if err := p.makeDirs(files, isNew); err != nil {
		return err
	}
	spec, err := p.spec(files, isNew, draft)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithTimeout(ctx, prepareTimeout)
	defer cancel()
	code, lines, err := containerrun.RunToEndLines(runCtx, p.eng, spec, p.opts.OnLine)
	switch {
	case err != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return fmt.Errorf("Strata did not prepare the model within %s", prepareTimeout)
	case err != nil:
		return fmt.Errorf("Strata's preparation of the model: %w", err)
	// Strata can go on without a file that it could not write.
	case !isNew && slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, readOnlyText) }):
		return errNeedsFiles
	case code != 0:
		if why := p.missingFile(lines); why != "" {
			return errors.New(why)
		}
		return fmt.Errorf("Strata could not prepare the model (exit code %d):\n%s", code, problemLines(lines))
	}
	if err := p.finish(); err != nil {
		return err
	}
	if slices.Contains(draft, "on") {
		if on, err := DraftState(p.dir); err != nil || !on {
			return errors.Join(fmt.Errorf("Strata could not prepare the draft model. Turn the draft model off to use the model without it.\n%s", problemLines(lines)), err)
		}
	}
	return nil
}

// makeDirs makes the instance's new folder without its run config, and an
// empty prepared folder when that is a new one.
func (p *preparer) makeDirs(files string, isNew bool) error {
	// An earlier run, or a toolchest that was killed, can have left one.
	if err := Discard(p.place.DataDir, p.place.ModelsDir, p.inst.ID); err != nil {
		return err
	}
	filesDir := filepath.Join(preparedRoot(p.place.ModelsDir), files)
	if isNew {
		if err := managed.WriteFolder(p.dir, map[string][]byte{partialFile: []byte(files)}, p.place.OwnerUID, p.place.OwnerGID); err != nil {
			return err
		}
		if err := p.mkdirs(filesDir, preparedParts...); err != nil {
			return err
		}
	} else {
		for _, part := range preparedParts {
			if info, err := os.Lstat(filepath.Join(filesDir, part)); err != nil || !info.IsDir() {
				return errNeedsFiles
			}
		}
		if err := managed.WriteFolder(p.dir, nil, p.place.OwnerUID, p.place.OwnerGID); err != nil {
			return err
		}
	}
	// The folders that the image's variables name.
	if err := p.mkdirs(p.dir, "install", "state", "config", "home"); err != nil {
		return err
	}
	if err := p.mkdirs(filepath.Join(p.dir, strataDir), preparedParts...); err != nil {
		return err
	}
	if isNVIDIA(p.opts.GPUs[0]) {
		if err := p.mkdirs(p.dir, binDir); err != nil {
			return err
		}
		if err := atomicfile.WriteMode(filepath.Join(p.dir, binDir, "nvidia-smi"), []byte(totalMemoryScript), 0o755); err != nil {
			return err
		}
	}
	return WriteLinks(filepath.Join(p.dir, linksDir), p.place.ModelsDir, p.inst.Model.Files, linkName)
}

// mkdirs makes the folder dir and folders in it for the container's user.
func (p *preparer) mkdirs(dir string, names ...string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	for _, name := range append([]string{""}, names...) {
		d := filepath.Join(dir, name)
		if err := os.Mkdir(d, 0o755); err != nil {
			if errors.Is(err, os.ErrExist) && name == "" {
				continue
			}
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil { // whatever the umask is
			return err
		}
		if err := p.chown(d); err != nil {
			return err
		}
	}
	return nil
}

func (p *preparer) chown(file string) error {
	if p.place.OwnerUID == -1 {
		return nil
	}
	return os.Lchown(file, p.place.OwnerUID, p.place.OwnerGID)
}

// spec is the container that runs Strata's setup.
func (p *preparer) spec(files string, isNew bool, draft []string) (containerapi.CreateSpec, error) {
	var none containerapi.CreateSpec
	mounts, err := folderMounts(p.place, p.dir)
	if err != nil {
		return none, err
	}
	filesDir := filepath.Join(preparedRoot(p.place.ModelsDir), files)
	add := func(dir, target string, readOnly bool) {
		mount, mountErr := p.place.MountAt(dir, target, readOnly)
		mounts, err = append(mounts, mount), errors.Join(err, mountErr)
	}
	add(filepath.Join(p.dir, linksDir), containerModel, true)
	if isNew {
		add(filesDir, containerFiles, false)
	} else {
		// Only these parts: Strata's setup needs a data folder that it can
		// write to, also when it writes nothing.
		for _, part := range preparedParts {
			add(filepath.Join(filesDir, part), path.Join(containerFiles, part), true)
		}
	}
	if err != nil {
		return none, err
	}

	gpu := p.opts.GPUs[0]
	setup, err := p.setupCommand(draft)
	if err != nil {
		return none, err
	}
	spec := limitedSpec(p.place, "llama-toolchest-prepare-strata-"+p.inst.ID, p.inst.Image, gpu)
	spec.Cmd = setup
	spec.WorkingDir = strataRoot
	spec.Env = append(slices.Clone(p.inst.Env), "STRATA_CONTROL_INSTALL=1", "STRATA_NEED_ENGINE=1",
		"STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0", "PYTHONNOUSERSITE=1", "PYTHONPATH="+strataRoot)
	if p.opts.RAMLocked {
		// NumPy asks the kernel for huge pages, which make a prepare faster.
		// But next to an instance with locked RAM, the kernel first moves
		// memory around to make them: Compact took 328 s instead of 112 s.
		spec.Env = append(spec.Env, "NUMPY_MADVISE_HUGEPAGE=0")
	}
	spec.Labels = map[string]string{LabelPrepare: p.inst.ID}
	spec.Mounts = mounts
	spec.NetworkMode = "none"
	if isNVIDIA(gpu) {
		giveGPUs(&spec, p.place, p.opts.GPUs)
	} else if p.place.LabelDisable {
		spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
	}
	return spec, nil
}

// setupCommand is the command of Strata's setup.
func (p *preparer) setupCommand(draft []string) ([]string, error) {
	m := p.inst.Model
	more, err := SplitSetupArgs(p.inst.SetupArgs)
	if err != nil {
		return nil, err
	}
	modelPath := containerModel
	if m.Custom {
		// Strata takes the size of this file for its plan.
		modelPath = path.Join(containerModel, linkName(m.Files[0]))
	}
	vision := m.Vision
	if !m.hasFile(RoleImage) {
		vision = VisionOff
	}
	cmd := []string{strataRoot + "/python/bin/python3", "setup.py", "--yes", "--no-start",
		"--family", m.Family, "--model", m.Build, "--gguf-dir", modelPath, "--data-dir", containerFiles}
	if m.Context > 0 {
		cmd = append(cmd, "--context", strconv.Itoa(m.Context))
	}
	cmd = append(cmd, "--parallel", strconv.Itoa(p.inst.Parallel()), "--vision", vision)
	if m.KV != "" {
		cmd = append(cmd, "--kv", m.KV)
	}
	if m.Custom {
		cmd = append(cmd, "--custom-label="+customLabel(m))
	}
	cmd = append(cmd, draft...)
	cmd = append(cmd, gpuOption(m.Family, p.opts.GPUs)...)
	cmd = append(cmd, more...)
	if isNVIDIA(p.opts.GPUs[0]) {
		cmd = append([]string{"/bin/sh", "-c", `PATH="` + containerData + "/" + binDir + `:$PATH" exec "$@"`, "sh"}, cmd...)
	}
	return cmd, nil
}

// customLabel names a build that Strata does not publish. The names of some
// prepared files have it, so it comes from the model's file: instances with
// the same file can then share them.
func customLabel(m Model) string {
	name := path.Base(m.Files[0].Path)
	if base, _, _, ok := models.ShardPart(name); ok {
		return base
	}
	return strings.TrimSuffix(name, path.Ext(name))
}

// finish completes the instance's new folder after a run of Strata's setup.
func (p *preparer) finish() error {
	configs, err := filepath.Glob(filepath.Join(p.dir, "install", "strata-*.json"))
	if err != nil {
		return err
	}
	if len(configs) != 1 {
		return fmt.Errorf("Strata's setup made %d run configs, not one", len(configs))
	}
	config, err := readConfig(configs[0])
	if err != nil {
		return err
	}
	if err := setConfigGPUs(config, p.opts.GPUs); err != nil {
		return err
	}
	var text bytes.Buffer
	enc := json.NewEncoder(&text)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(config); err != nil {
		return err
	}
	for file, data := range map[string][]byte{
		configs[0]:                         text.Bytes(),
		filepath.Join(p.dir, profileFile):  []byte(filepath.Base(configs[0])),
		filepath.Join(p.dir, settingsFile): []byte(settingsHash(p.inst)),
	} {
		if err := atomicfile.WriteMode(file, data, 0o600); err != nil {
			return err
		}
		if err := p.chown(file); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(p.dir, binDir)); err != nil {
		return err
	}
	// Empty: the server gets the prepared folder there.
	if err := os.RemoveAll(filepath.Join(p.dir, strataDir)); err != nil {
		return err
	}
	return p.mkdirs(filepath.Join(p.dir, strataDir))
}

// readConfig reads a run config, with its numbers as they are in the file.
func readConfig(file string) (map[string]any, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var config map[string]any
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&config); err != nil || config == nil {
		return nil, fmt.Errorf("Strata's run config %s cannot be read: %w", filepath.Base(file), cmp.Or(err, errors.New("it is empty")))
	}
	return config, nil
}

// draftFlags are the engine options for a draft model, by family.
var draftFlags = []string{"--mtp", "--draft", "--dmtp5", "--dspark", "--dspark-gguf"}

// DraftState reports whether the draft model is on in the run config of an
// instance's folder.
func DraftState(dir string) (bool, error) {
	config, err := runConfig(dir)
	if err != nil {
		return false, err
	}
	return config["qwen4_mtp_mode"] == "on" || hasOption(config, draftFlags), nil
}

// ImageState reports whether the model reads images with the run config of an
// instance's folder. Strata can turn that off when it cannot use the image
// file.
func ImageState(dir string) (bool, error) {
	config, err := runConfig(dir)
	if err != nil {
		return false, err
	}
	return config["vision"] != nil || hasOption(config, []string{"--vision", "--mmproj"}), nil
}

// runConfig reads the run config of an instance's folder.
func runConfig(dir string) (map[string]any, error) {
	name, err := profileName(dir)
	if err != nil {
		return nil, err
	}
	return readConfig(filepath.Join(dir, "install", name))
}

// hasOption reports whether a run config has one of these engine options with
// a value that does not turn it off.
func hasOption(config map[string]any, flags []string) bool {
	args, _ := config["args"].([]any)
	for i, arg := range args {
		flag, _ := arg.(string)
		if !slices.Contains(flags, flag) {
			continue
		}
		if i+1 == len(args) || args[i+1] != "off" && args[i+1] != "none" {
			return true
		}
	}
	return false
}

// syncFiles waits until the files in a folder are on the disk.
func syncFiles(dir string) error {
	return filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Sync()
	})
}

// offlineLine is what setup says when it cannot download a file. The container
// has no internet access.
var offlineLine = regexp.MustCompile(`looks offline\), so (.+?) could not be downloaded`)

// missingFile says which file setup wanted to download, "" when that is not
// what went wrong. Setup itself tells the user to look at the connection of
// the computer, which has nothing to do with it.
func (p *preparer) missingFile(lines []string) string {
	for _, line := range lines {
		m := offlineLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		i := slices.IndexFunc(p.inst.Model.Files, func(f File) bool { return f.Role == RoleImage })
		if i >= 0 && strings.Contains(m[1], "picture reader") {
			return fmt.Sprintf("Strata cannot use the image file %s for this model. Turn image input off, or choose another image file for the model on the Models page and scan again.",
				path.Base(p.inst.Model.Files[i].Path))
		}
		return fmt.Sprintf("Strata needs a file that is not there: %s. Strata runs without internet access, so it cannot download the file.", m[1])
	}
	return ""
}

// problemLine starts what setup says about an error: its own form, or that of
// Python's option parser.
var problemLine = regexp.MustCompile(`^\s*\[X\]|(^|: )error: `)

// problemLines is the part of the output that says what is wrong.
func problemLines(lines []string) string {
	n := prepareLogLines
	if i := slices.IndexFunc(lines, problemLine.MatchString); i >= 0 {
		lines = lines[i:]
	} else {
		n = tailLogLines
	}
	return strings.TrimSpace(strings.Join(lines[max(0, len(lines)-n):], "\n"))
}
