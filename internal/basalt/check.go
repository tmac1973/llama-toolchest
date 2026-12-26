package basalt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
)

// LabelCheck marks a throwaway container of Check.
const LabelCheck = "llama-toolchest.basalt-check"

const (
	// checkCleanupTimeout bounds the removal of a check's container.
	checkCleanupTimeout = 30 * time.Second
	// checkLogLines is how much of the output an error shows when it is
	// not a check result.
	checkLogLines = 20
)

// checkTimeout bounds a config check, without the pull before it. A
// variable, so that a test can shorten it.
var checkTimeout = 60 * time.Second

// checkContainerName is the container of an instance's check. An instance
// ID cannot give the name of another instance's container.
func checkContainerName(id string) string { return "llama-toolchest-check-basalt-" + id }

// checkDir is the folder of an instance's check, beside the instance's
// own. An instance ID may not have a "+".
func checkDir(dataDir, id string) string { return Dir(dataDir, id) + "+check" }

// Check asks Basalt whether it accepts the instance's config: it runs
// "basalt config check" of the instance's image in a throwaway container,
// which has no GPU and no network. It pulls the image first when needed;
// progress (when not nil) gets the pull's lines. It also checks that the
// model files are there, which Basalt's check does not do.
//
// Not every wrong value is found. A KV cache format that the model does
// not have, for example, shows only when the model loads.
func Check(ctx context.Context, eng containerrun.Engine, inst Instance, p Place, progress func(string)) error {
	config, err := WriteConfig(inst)
	if err != nil {
		return err
	}
	if err := CheckModelFiles(inst, p.ModelsDir); err != nil {
		return err
	}
	if err := containerapi.EnsureImage(ctx, eng, inst.Image, progress); err != nil {
		return err
	}

	dir := checkDir(p.DataDir, inst.ID)
	defer os.RemoveAll(dir)
	// A killed toolchest can leave the folder and the container.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	// The API key is not part of the check, so it is not written.
	if err := writeFolder(dir, map[string][]byte{ConfigFile: config}, p.OwnerUID, p.OwnerGID); err != nil {
		return err
	}
	data, err := p.MountAt(dir, containerData, true)
	if err != nil {
		return err
	}
	spec := p.limitedSpec(checkContainerName(inst.ID), inst.Image)
	spec.Entrypoint = []string{"basalt"}
	spec.Cmd = []string{"config", "check", containerData + "/" + ConfigFile, "--json"}
	spec.Labels = map[string]string{LabelCheck: inst.ID}
	spec.Mounts = []containerapi.Mount{data}
	spec.NetworkMode = "none"
	if p.LabelDisable {
		spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
	}

	runCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	code, lines, err := runToEnd(runCtx, eng, spec)
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return fmt.Errorf("Basalt's config check did not end within %s", checkTimeout)
		}
		return fmt.Errorf("Basalt's config check: %w", err)
	}
	return checkResult(code, lines, inst.Models)
}

// CheckModelFiles checks that each model's files are there in full, and
// that the container will see them: only the basalt folder is mounted, so
// a link to a file outside it leads nowhere.
func CheckModelFiles(inst Instance, modelsDir string) error {
	root, err := filepath.EvalSymlinks(ModelsDir(modelsDir))
	if err != nil {
		return fmt.Errorf("the folder of the Basalt models cannot be read: %w", err)
	}
	there := func(file string) bool {
		_, err := os.Lstat(filepath.Join(root, file))
		return err == nil
	}
	var problems []string
	for _, m := range inst.Models {
		pack := packOf(m.File, func(file string) bool { return there(file) || there(file+atomicfile.PartSuffix) })
		for _, file := range pack {
			if why := fileProblem(root, file); why != "" {
				problems = append(problems, fmt.Sprintf("model %s: %s", m.Name, why))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

// fileProblem says why a container cannot read a model file, whose path is
// relative to root; "" when it can.
func fileProblem(root, file string) string {
	path := filepath.Join(root, file)
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		if _, err := os.Stat(path + atomicfile.PartSuffix); err == nil {
			return fmt.Sprintf("the file %s is not downloaded in full", file)
		}
		return fmt.Sprintf("the file %s is missing", file)
	}
	if rel, err := filepath.Rel(root, target); err != nil || !filepath.IsLocal(rel) {
		return fmt.Sprintf("%s is a link to a file outside the basalt folder, which the container cannot see", file)
	}
	if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
		return fmt.Sprintf("%s is not a file", file)
	}
	return ""
}

// runToEnd runs a container until its program ends, and removes it in
// every case. It returns the exit code and the output.
func runToEnd(ctx context.Context, eng containerrun.Engine, spec containerapi.CreateSpec) (code int, lines []string, err error) {
	if err := eng.Remove(ctx, spec.Name, true); err != nil {
		return -1, nil, fmt.Errorf("remove an old container: %w", err)
	}
	// By name, and before Create returns: an engine finishes a create
	// whose client went away.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkCleanupTimeout)
		defer cancel()
		if rmErr := eng.Remove(ctx, spec.Name, true); rmErr != nil && err == nil {
			err = fmt.Errorf("remove the container: %w", rmErr)
		}
	}()
	id, err := eng.Create(ctx, spec)
	if err != nil {
		return -1, nil, fmt.Errorf("create container: %w", err)
	}
	if err := eng.Start(ctx, id); err != nil {
		return -1, nil, fmt.Errorf("start container: %w", err)
	}
	if code, err = eng.Wait(ctx, id); err != nil {
		return -1, nil, err
	}
	out, err := eng.Logs(ctx, id, false, time.Time{})
	if err != nil {
		return code, nil, fmt.Errorf("read the output: %w", err)
	}
	for line := range out {
		lines = append(lines, line)
	}
	return code, lines, ctx.Err()
}

// checkResult turns the output of "basalt config check --json" into an
// error with one line per problem; nil when Basalt accepts the config.
func checkResult(code int, lines []string, models []ModelEntry) error {
	var result struct {
		OK     *bool `json:"ok"`
		Errors []struct {
			// Path is null when Basalt cannot say which setting it is.
			Path    string `json:"path"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	// The log has the standard error output too, so the JSON object may
	// have other lines before and after it.
	if i := slices.Index(lines, "{"); i >= 0 {
		text := strings.Join(lines[i:], "\n")
		if err := json.NewDecoder(strings.NewReader(text)).Decode(&result); err != nil {
			result.OK = nil
		}
	}
	switch {
	case result.OK != nil && *result.OK:
		return nil
	case result.OK == nil || len(result.Errors) == 0:
		tail := lines[max(0, len(lines)-checkLogLines):]
		return fmt.Errorf("Basalt could not check the settings (exit code %d):\n%s", code, strings.Join(tail, "\n"))
	}
	var problems []string
	for _, e := range result.Errors {
		problems = append(problems, problemLine(e.Path, e.Message, models))
	}
	return errors.New("Basalt refused the settings:\n" + strings.Join(problems, "\n"))
}

// modelPath is a path into the config's list of models: "models[1]" or
// "models[1].idle-unload".
var modelPath = regexp.MustCompile(`^models\[(\d+)\](?:\.(.+))?$`)

// problemLine is one problem as a line, which names the model as the user
// does and not by its place in the config.
func problemLine(path, message string, models []ModelEntry) string {
	where := path
	if m := modelPath.FindStringSubmatch(path); m != nil {
		if i, err := strconv.Atoi(m[1]); err == nil && i < len(models) {
			where = "model " + models[i].Name
			// Some messages start with the setting themselves.
			if m[2] != "" && !strings.HasPrefix(message, m[2]+":") {
				message = m[2] + ": " + message
			}
		}
	}
	if where == "" {
		return message
	}
	return where + ": " + message
}
