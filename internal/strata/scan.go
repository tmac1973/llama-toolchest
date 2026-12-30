package strata

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/managed"
)

// Group is a set of files that Strata looks at together: the files of one
// model, or a download folder with several builds that share files. A file
// whose Role is set belongs to each build of the group. One without a Role
// belongs to the builds that Strata names it for.
type Group []File

// Found is what Strata says about a group.
type Found struct {
	Builds []Build `json:"builds,omitempty"`
	// Reason says why there is no build.
	Reason string `json:"reason,omitempty"`
}

// Build is a model that Strata recognised.
type Build struct {
	// Family, Build and Custom are as in Model.
	Family string `json:"family"`
	Build  string `json:"build"`
	Custom bool   `json:"custom,omitempty"`
	// Title is Strata's name for people.
	Title string `json:"title"`
	// CanStart is false when a file that Strata needs is missing, or when
	// Strata cannot run the model, which Reason then explains.
	CanStart bool   `json:"can_start"`
	Reason   string `json:"reason,omitempty"`
	// Files are the files that are there, as in Model.
	Files   []File        `json:"files"`
	Missing []MissingFile `json:"missing,omitempty"`
	// PreparedBytes is what the files take that Strata makes from this
	// model. It is 0 for Strata's own builds, which need some space too.
	PreparedBytes int64 `json:"prepared_bytes,omitempty"`
}

// MissingFile is a file of a build that is not there.
type MissingFile struct {
	Name string `json:"name"`
	// Size and SHA256 are 0 and "" when Strata does not say them.
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	// Source is where Strata gets the file, such as "Hugging Face
	// unsloth/Qwen4-35B-A3B-GGUF".
	Source string `json:"source,omitempty"`
	Role   string `json:"role"`
	// Optional is a file that Strata can start without.
	Optional bool `json:"optional,omitempty"`
}

// unknownModel is the reason when Strata gives none.
const unknownModel = "Strata does not know this model."

// LabelScan marks the throwaway container of a scan.
const LabelScan = "llama-toolchest.strata-scan"

const (
	scanContainer = "llama-toolchest-scan-strata"
	// scanDir is the folder of a scan, beside the instances' own. An
	// instance ID may not have a "+".
	scanDir = "+scan"
	// containerScan is where the scan container sees scanDir.
	containerScan = "/scan"
	// scanLogLines is how much of the output an error shows.
	scanLogLines = 20
)

// scanTimeout bounds one container. A variable, so that a test can shorten
// it.
var scanTimeout = 5 * time.Minute

// scanScript runs "strata scan" for each folder of /scan, six at a time. It
// prints the results at the end, one line each, since the lines of programs
// that run at the same time could mix. A line has the folder's name and
// then Strata's JSON, or a "!" and Strata's last error line.
const scanScript = `cd /scan || exit 1
i=0
for n in *; do
	/opt/strata/terminal/bin/strata scan "/scan/$n" --output json >"/tmp/$n.out" 2>"/tmp/$n.err" &
	i=$((i + 1))
	[ $((i % 6)) -ne 0 ] || wait
done
wait
for n in *; do
	if [ -s "/tmp/$n.out" ]; then
		printf '%s ' "$n"
		cat "/tmp/$n.out"
	else
		printf '%s !' "$n"
		tail -n 1 "/tmp/$n.err"
	fi
	echo
done
`

// Scanner asks Strata what model files are. It runs one scan at a time.
type Scanner struct {
	busy chan struct{}
}

// NewScanner returns a Scanner.
func NewScanner() *Scanner { return &Scanner{busy: make(chan struct{}, 1)} }

// lock waits for the end of another scan.
func (s *Scanner) lock(ctx context.Context) (unlock func(), err error) {
	select {
	case s.busy <- struct{}{}:
		return func() { <-s.busy }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Scan asks the Strata of an image what each group is. The answers are in
// the order of the groups. The image must be there already: a scan never
// pulls one. The container has no network and no GPU.
//
// Answers are kept in <data>/strata/scan.json, so files that have not changed
// are not looked at again.
func (s *Scanner) Scan(ctx context.Context, eng containerrun.Engine, place managed.Place, image string, groups []Group) ([]Found, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	c := openCache(place.DataDir)
	found, err := c.scan(ctx, eng, place, image, groups)
	if err != nil {
		return nil, err
	}
	c.save(false)
	return found, nil
}

// cacheVersion is the form of the answers in the cache file. A file with
// another one is not used.
const cacheVersion = 2

// scanCache is the cache file.
type scanCache struct {
	Version int              `json:"version"`
	Answers map[string]Found `json:"answers"`

	path    string
	used    map[string]bool
	changed bool
}

func openCache(dataDir string) *scanCache {
	c := &scanCache{}
	p := filepath.Join(dataDir, string(Folders), "scan.json")
	if !jsonstore.LoadBestEffort(p, c, "cannot read the results of the last Strata scan") || c.Version != cacheVersion || c.Answers == nil {
		c = &scanCache{Version: cacheVersion, Answers: map[string]Found{}}
	}
	c.path, c.used = p, map[string]bool{}
	return c
}

// save writes the cache file when it changed. With prune, answers that were
// not used since openCache are removed.
func (c *scanCache) save(prune bool) {
	if prune {
		n := len(c.Answers)
		maps.DeleteFunc(c.Answers, func(key string, _ Found) bool { return !c.used[key] })
		c.changed = c.changed || len(c.Answers) != n
	}
	if !c.changed {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err == nil {
		jsonstore.SaveBestEffort(c.path, c, 0o600, "cannot save the results of the Strata scan")
	}
}

// scan is Scan, with the answers that the cache does not have from one
// container.
func (c *scanCache) scan(ctx context.Context, eng containerrun.Engine, place managed.Place, image string, groups []Group) ([]Found, error) {
	found := make([]Found, len(groups))
	keys := make([]string, len(groups))
	groups = slices.Clone(groups)
	var ask []int
	for i, g := range groups {
		var err error
		if groups[i], keys[i], err = lookAt(place.ModelsDir, image, g); err != nil {
			found[i].Reason = err.Error()
			continue
		}
		answer, ok := c.Answers[keys[i]]
		if !ok {
			ask = append(ask, i)
			continue
		}
		found[i], c.used[keys[i]] = answer, true
	}
	if len(ask) > 0 {
		answers, err := runScan(ctx, eng, place, image, groups, ask, func(dir string, g Group) error {
			return WriteLinks(dir, place.ModelsDir, g, scanName)
		})
		if err != nil {
			return nil, err
		}
		for i, a := range answers {
			found[i] = a.found
			if a.final {
				c.Answers[keys[i]], c.used[keys[i]], c.changed = a.found, true, true
			}
		}
	}
	for i := range found {
		found[i].Builds = slices.Clone(found[i].Builds)
		for j := range found[i].Builds {
			addTokenizer(place.ModelsDir, &found[i].Builds[j])
		}
	}
	return found, nil
}

// lookAt reads the sizes of a group's files, and gives the key of the group
// in the cache: another one for another image, and when a file changes.
func lookAt(modelsDir, image string, g Group) (Group, string, error) {
	out := slices.Clone(g)
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", image)
	for i, f := range out {
		info, err := os.Stat(filepath.Join(modelsDir, filepath.FromSlash(f.Path)))
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", fmt.Errorf("the file %s is missing", f.Path)
		}
		if err != nil {
			return nil, "", err
		}
		out[i].Size = info.Size()
		fmt.Fprintf(h, "%q %d %d %s\n", f.Path, info.Size(), info.ModTime().UnixNano(), f.Role)
	}
	return out, fmt.Sprintf("%x", h.Sum(nil)), nil
}

// answer is what a scan container says about a group. It is final when a
// second scan of the same files would say the same.
type answer struct {
	found Found
	final bool
}

// runScan runs the container for the groups with the indexes ask. write makes
// the folder with the files of a group.
func runScan(ctx context.Context, eng containerrun.Engine, place managed.Place, image string, groups []Group, ask []int, write func(dir string, g Group) error) (map[int]answer, error) {
	dir := Folders.Dir(place.DataDir, scanDir)
	defer os.RemoveAll(dir)
	// A killed toolchest can leave the folder.
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return nil, err
	}
	answers := map[int]answer{}
	written := 0
	for _, i := range ask {
		if err := write(filepath.Join(dir, strconv.Itoa(i)), groups[i]); err != nil {
			answers[i] = answer{found: Found{Reason: err.Error()}}
			continue
		}
		written++
	}
	if written == 0 {
		return answers, nil
	}
	spec, err := scanSpec(place, image, dir)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	code, lines, err := containerrun.RunToEnd(runCtx, eng, spec)
	switch {
	case err != nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return nil, fmt.Errorf("Strata did not finish its look at the model files within %s", scanTimeout)
	case err != nil:
		return nil, fmt.Errorf("Strata's look at the model files: %w", err)
	case code != 0:
		tail := lines[max(0, len(lines)-scanLogLines):]
		return nil, fmt.Errorf("Strata could not look at the model files (exit code %d):\n%s", code, strings.Join(tail, "\n"))
	}
	for _, line := range lines {
		number, text, _ := strings.Cut(line, " ")
		i, err := strconv.Atoi(number)
		if _, done := answers[i]; err == nil && !done && slices.Contains(ask, i) {
			answers[i] = readAnswer(text, groups[i])
		}
	}
	for _, i := range ask {
		if _, ok := answers[i]; !ok {
			answers[i] = answer{found: Found{Reason: "Strata gave no answer for these files."}}
		}
	}
	return answers, nil
}

func scanSpec(place managed.Place, image, dir string) (containerapi.CreateSpec, error) {
	scan, err := place.MountAt(dir, containerScan, true)
	if err != nil {
		return containerapi.CreateSpec{}, err
	}
	library, err := place.MountAt(place.ModelsDir, containerModels, true)
	if err != nil {
		return containerapi.CreateSpec{}, err
	}
	spec := place.LimitedSpec(scanContainer, image)
	spec.Init = false // the script is the first process
	spec.Entrypoint = []string{"/bin/sh", "-c"}
	spec.Cmd = []string{scanScript}
	spec.Env = []string{"STRATA_NO_ACQUIRE=1", "STRATA_NO_AUTO_UPDATE=1", "STRATA_UPDATE_CHECK=0"}
	spec.Labels = map[string]string{LabelScan: "1"}
	spec.Mounts = []containerapi.Mount{scan, library}
	spec.NetworkMode = "none"
	if place.LabelDisable {
		spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
	}
	return spec, nil
}

// scanAnswer is the part of the JSON of "strata scan" that toolchest reads.
type scanAnswer struct {
	OK       *bool    `json:"ok"`
	Problems []string `json:"problems"`
	// Files are all the files that Strata looked at. PinnedName is the
	// published file that one is, by its size, or by its name.
	Files []struct {
		Name       string `json:"name"`
		PinnedName string `json:"pinned_name"`
	} `json:"files"`
	Builds []struct {
		Family   string `json:"family"`
		Model    string `json:"model"`
		Title    string `json:"title"`
		CanStart bool   `json:"can_start"`
		Custom   bool   `json:"custom"`
		Files    []struct {
			Role string `json:"role"`
			Name string `json:"name"`
		} `json:"files"`
		Missing []struct {
			Name     string `json:"name"`
			Bytes    int64  `json:"bytes"`
			SHA256   string `json:"sha256"`
			Role     string `json:"role"`
			Source   string `json:"source"`
			Optional bool   `json:"optional"`
		} `json:"missing"`
		Prepared []struct {
			Bytes int64 `json:"bytes"`
		} `json:"prepared"`
	} `json:"builds"`
}

// roleOf turns Strata's roles into ours. It is "" for a file that toolchest
// does not use, such as a Loop adapter.
func roleOf(strataRole string) string {
	switch strataRole {
	case "model", "shard1":
		return RoleModel
	case "ple", "shard2":
		return RoleTable
	case "mtp":
		return RoleDraft
	case "mmproj", "vision":
		return RoleImage
	}
	return ""
}

// readAnswer reads the answer of "strata scan" for a group.
func readAnswer(text string, g Group) answer {
	if why, failed := strings.CutPrefix(text, "!"); failed {
		return answer{found: Found{Reason: "Strata could not look at these files: " + cmp.Or(strings.TrimSpace(why), "it gave no reason")}}
	}
	var got scanAnswer
	if err := json.Unmarshal([]byte(text), &got); err != nil || got.OK == nil {
		return answer{found: Found{Reason: "Strata's answer for these files cannot be read."}}
	}
	reason := cmp.Or(strings.Join(got.Problems, " "), unknownModel)
	if len(got.Builds) == 0 {
		return answer{found: Found{Reason: reason}, final: true}
	}
	published := map[string]string{}
	for _, f := range got.Files {
		published[f.Name] = f.PinnedName
	}
	var found Found
	for _, b := range got.Builds {
		build := Build{Family: b.Family, Build: b.Model, Custom: b.Custom, Title: cmp.Or(b.Title, b.Model), CanStart: b.CanStart}
		add := func(f File, role string) {
			if role != "" && !slices.ContainsFunc(build.Files, func(o File) bool { return o.Path == f.Path }) {
				f.Role = role
				build.setName(&f, published[scanName(f)])
				build.Files = append(build.Files, f)
			}
		}
		for _, f := range b.Files {
			i := slices.IndexFunc(g, func(o File) bool { return scanName(o) == f.Name })
			if i < 0 {
				continue
			}
			role := roleOf(f.Role)
			if role == RoleModel && KindOf(published[f.Name]) == RoleDraft {
				role = RoleDraft // of HY-4 Flash, which Strata lists as a model
			}
			add(g[i], role)
		}
		for _, f := range g {
			add(f, f.Role)
		}
		slices.SortStableFunc(build.Files, func(a, b File) int {
			return cmp.Compare(btoi(a.Role != RoleModel), btoi(b.Role != RoleModel))
		})
		for _, m := range b.Missing {
			build.Missing = append(build.Missing, MissingFile{Name: m.Name, Size: m.Bytes, SHA256: m.SHA256, Source: m.Source,
				Role: cmp.Or(roleOf(m.Role), m.Role), Optional: m.Optional})
		}
		for _, p := range b.Prepared {
			build.PreparedBytes += p.Bytes
		}
		if build.Family == "" {
			// A split model that Strata does not know. It may still name
			// shards as missing, even those that are there.
			build.CanStart, build.Missing = false, nil
		}
		if !build.CanStart && !build.needsFiles() {
			build.Reason = reason
		}
		found.Builds = append(found.Builds, build)
	}
	return answer{found: found, final: true}
}

// setName gives a file the name that Strata's setup looks for. published is
// the name of the published file that Strata takes it for, "" for none.
//
// A model in Strata's own format is an exception. Under the published name,
// setup refuses a file with other contents, such as a fine-tune. Under its
// own name, as a custom build, it takes any file.
func (b *Build) setName(f *File, published string) {
	switch {
	case !isFileName(published) || published == setupName(f.Path) || f.Role == RoleTokenizer:
	case f.Role == RoleModel && strings.HasSuffix(f.Path, packSuffix):
		b.Custom = true
	default:
		f.Name = published
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// needsFiles reports whether a file is missing that Strata cannot start
// without.
func (b Build) needsFiles() bool {
	return slices.ContainsFunc(b.Missing, func(m MissingFile) bool { return !m.Optional })
}

// tokenizerFiles are the files that a build in Strata's own format needs in
// the folder "tokenizer" beside its model, by family. Strata's scan does not
// say when they are missing, and only the prepare step or the start fails.
var tokenizerFiles = map[string][]string{
	"qwen4-35b-a3b": {"tokenizer.json", "tokenizer_config.json", "chat_template.jinja", "generation_config.json"},
	"nemochonk":     {"tekken.json", "tokenizer.json", "chat_template.jinja", "generation_config.json"},
}

// addTokenizer adds the tokenizer files that a build needs to its files, or
// to the missing ones. They are beside the model, or where toolchest
// downloads them.
func addTokenizer(modelsDir string, b *Build) {
	if len(b.Files) == 0 || !strings.HasSuffix(b.Files[0].Path, packSuffix) {
		return
	}
	b.Files, b.Missing = slices.Clone(b.Files), slices.Clone(b.Missing)
	dir := path.Join(path.Dir(b.Files[0].Path), tokenizerDir)
	for _, name := range tokenizerFiles[b.Family] {
		file := path.Join(dir, name)
		if slices.ContainsFunc(b.Files, func(f File) bool { return f.Path == file }) {
			continue
		}
		if info, err := os.Stat(filepath.Join(modelsDir, filepath.FromSlash(file))); err == nil && info.Mode().IsRegular() {
			b.Files = append(b.Files, File{Path: file, Size: info.Size(), Role: RoleTokenizer})
			continue
		}
		missing := MissingFile{Name: name, Role: RoleTokenizer}
		if pin, ok := curatedTokenizer(b.Family, name); ok {
			if f, ok := fileAt(modelsDir, filepath.Join(modelsDir, filepath.FromSlash(pin.LocalPath())), RoleTokenizer); ok && f.Size == pin.Size {
				b.Files = append(b.Files, f)
				continue
			}
			missing.Size, missing.SHA256, missing.Source = pin.Size, pin.SHA256, HubSource+pin.Repo
		}
		b.Missing = append(b.Missing, missing)
		b.CanStart = false
	}
}
