package basalt

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
)

// ContainerPort is the port Basalt listens on in its container.
const ContainerPort = 8080

// Files in an instance's folder.
const (
	// ConfigFile is the name the image's entrypoint reads.
	ConfigFile = "basalt_config.json"
	KeyFile    = "api_key"
)

// Where the container sees ModelsDir and the instance's folder.
const (
	containerModels = "/models"
	containerData   = "/data"
)

// configVersion is the format of Basalt's config file.
const configVersion = 2

const setByToolchest = "llama-toolchest sets it"

// Settings that the JSON boxes may not have, by the name Basalt gives
// them (settingName), with the reason.
var (
	reservedServer = map[string]string{
		"host":              setByToolchest,
		"port":              setByToolchest,
		"listen-fd":         setByToolchest,
		"web-host":          "llama-toolchest uses one port only",
		"web-port":          "llama-toolchest uses one port only",
		"lazy":              setByToolchest,
		"max-loaded-models": "an instance has one GPU, which holds one model at a time",
	}
	reservedEngine = map[string]string{
		"gpu": setByToolchest,
	}
	reservedEntry = map[string]string{
		"alias":       "use the name field",
		"model":       "use the file field",
		"max-context": "use the context field",
		"kv":          "use the KV cache field",
		"vision":      "use the image input field",
		"gpu":         "the instance sets it",
	}
)

// basaltConfig is Basalt's config file.
type basaltConfig struct {
	Version int              `json:"version"`
	Server  map[string]any   `json:"server"`
	Engine  map[string]any   `json:"engine,omitempty"`
	Models  []map[string]any `json:"models"`
}

// WriteConfig builds Basalt's configuration for an instance. The
// instance's API key is not in it: Basalt accepts a key only on its
// command line, as text or as a file (KeyFile).
//
// The server is always lazy: it starts with no model and loads the one a
// request names. Without that, a start would load the first model, also
// when the request wants the second.
//
// The output is stable: the same instance always gives the same bytes,
// so a hash of it can tell whether a running container has the current
// config.
func WriteConfig(inst Instance) ([]byte, error) {
	server, engine, err := instanceSettings(inst)
	if err != nil {
		return nil, err
	}
	cfg := basaltConfig{Version: configVersion, Server: map[string]any{"port": ContainerPort, "lazy": true}, Engine: engine}
	maps.Copy(cfg.Server, server)
	for _, m := range inst.Models {
		extra, err := entrySettings(m)
		if err != nil {
			return nil, fmt.Errorf("model %s: %w", m.Name, err)
		}
		entry := map[string]any{"alias": m.Name, "model": path.Join(containerModels, filepath.ToSlash(m.File))}
		if m.MaxContext > 0 {
			entry["max-context"] = m.MaxContext
		}
		if m.KV != "" {
			entry["kv"] = m.KV
		}
		if m.Vision != "" {
			entry["vision"] = m.Vision
		}
		maps.Copy(entry, extra)
		cfg.Models = append(cfg.Models, entry)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// instanceSettings reads the "server" and "engine" objects of an
// instance's ExtraJSON.
func instanceSettings(inst Instance) (server, engine map[string]any, err error) {
	top, err := parseObject(inst.ExtraJSON)
	if err != nil {
		return nil, nil, fmt.Errorf("instance settings: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(top)) {
		section, ok := top[name].(map[string]any)
		switch {
		case name != "server" && name != "engine":
			return nil, nil, fmt.Errorf(`instance settings may only have "server" and "engine", not %q`, name)
		case !ok:
			return nil, nil, fmt.Errorf("instance settings: %q must be a JSON object", name)
		case name == "server":
			server, err = section, checkReserved("server.", section, reservedServer)
		default:
			engine, err = section, checkReserved("engine.", section, reservedEngine)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("instance settings: %w", err)
		}
	}
	return server, engine, nil
}

// entrySettings reads a model's ExtraJSON.
func entrySettings(m ModelEntry) (map[string]any, error) {
	extra, err := parseObject(m.ExtraJSON)
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if err := checkReserved("", extra, reservedEntry); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	return extra, nil
}

// checkReserved refuses a setting that is in reserved, or that holds the
// API key, however it is spelled.
func checkReserved(prefix string, settings map[string]any, reserved map[string]string) error {
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		name := settingName(key)
		why := reserved[name]
		if strings.HasPrefix(strings.ReplaceAll(name, "-", ""), "apikey") {
			why = setByToolchest
		}
		if why != "" {
			return fmt.Errorf("%s%s may not be set: %s", prefix, key, why)
		}
	}
	return nil
}

// settingName is the name Basalt reads a config key as: "Max_Context"
// and "--max-context" are both max-context.
func settingName(key string) string {
	return strings.TrimPrefix(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), "_", "-"), "--")
}

// parseObject reads a JSON object; empty text is an empty object.
// Numbers keep the digits they were written with.
func parseObject(text string) (map[string]any, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not valid JSON: there is text after the object")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New(`must be a JSON object, such as {"idle-unload": 600}`)
	}
	return m, nil
}

// Dir is an instance's folder, <data>/basalt/<id>. Its container mounts
// it writable as /data: Basalt keeps its logs and totals there.
func Dir(dataDir, id string) string {
	return filepath.Join(dataDir, "basalt", id)
}

// RemoveDir deletes an instance's folder. A store file that was edited by
// hand can have an instance "..", whose folder would be the data folder,
// so it refuses a name that Validate refuses.
func RemoveDir(dataDir, id string) error {
	if err := instancestore.ValidateID(id); err != nil {
		return err
	}
	return os.RemoveAll(Dir(dataDir, id))
}

// MoveDir gives an instance's folder to its new name; an instance that
// never ran has none. It does not replace a folder that is there already.
// The container must not run.
func MoveDir(dataDir, oldID, newID string) error {
	if err := errors.Join(instancestore.ValidateID(oldID), instancestore.ValidateID(newID)); err != nil {
		return err
	}
	if _, err := os.Lstat(Dir(dataDir, newID)); err == nil {
		return fmt.Errorf("the folder %s exists already", Dir(dataDir, newID))
	}
	err := os.Rename(Dir(dataDir, oldID), Dir(dataDir, newID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// maxRunning is Basalt's setting for how many requests a model answers at
// once. It is a model's setting or an engine setting for all models.
const maxRunning = "max-running"

// Parallel is how many requests the instance's model named name answers
// at once: its own setting, then the instance's, then Basalt's default.
func (inst Instance) Parallel(name string) int {
	if i := slices.IndexFunc(inst.Models, func(m ModelEntry) bool { return m.Name == name }); i >= 0 {
		if entry, err := entrySettings(inst.Models[i]); err == nil {
			if n, ok := intSetting(entry, maxRunning); ok {
				return n
			}
		}
	}
	if _, engine, err := instanceSettings(inst); err == nil {
		if n, ok := intSetting(engine, maxRunning); ok {
			return n
		}
	}
	return 1
}

// intSetting reads a setting that is a number of 1 or more, by the name
// Basalt gives it. Basalt also takes a number written as text.
func intSetting(settings map[string]any, name string) (int, bool) {
	for key, v := range settings {
		if settingName(key) == name {
			n, err := strconv.Atoi(fmt.Sprint(v))
			return n, err == nil && n > 0
		}
	}
	return 0, false
}

// NeedsRestart reports whether a running instance must start again to
// apply a change from old to now: anything its container or its config is
// made from. The rest (auto-start, idle stop, lock) is toolchest's own.
func NeedsRestart(old, now Instance) bool {
	if old.ID != now.ID || old.GPU != now.GPU || old.Port != now.Port || old.Image != now.Image || old.APIKey != now.APIKey {
		return true
	}
	a, oldErr := WriteConfig(old)
	b, nowErr := WriteConfig(now)
	return oldErr != nil || nowErr != nil || !bytes.Equal(a, b)
}

// Prepare writes an instance's config and API key into its folder dir,
// for its user only. uid and gid are the container's user, which gets the
// folder; uid -1 leaves the owner as it is. The container must not run.
func Prepare(dir string, inst Instance, uid, gid int) error {
	config, err := WriteConfig(inst)
	if err != nil {
		return err
	}
	return writeFolder(dir, map[string][]byte{ConfigFile: config, KeyFile: []byte(inst.APIKey + "\n")}, uid, gid)
}

// writeFolder writes files into the folder dir, all for the user uid and
// gid only.
func writeFolder(dir string, files map[string][]byte, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The folder may be an old one with another mode.
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	owned := []string{dir}
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := atomicfile.WriteMode(p, data, 0o600); err != nil {
			return err
		}
		owned = append(owned, p)
	}
	if uid == -1 {
		return nil
	}
	for _, p := range owned {
		if err := os.Lchown(p, uid, gid); err != nil {
			return err
		}
	}
	return nil
}
