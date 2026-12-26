package radconvert

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

var safeSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,95}$`)

// ConvertDataDir returns <dataDir>/radiance/convert.
func ConvertDataDir(dataDir string) string {
	return filepath.Join(dataDir, "radiance", "convert")
}

// ImageCacheDir returns <dataDir>/radiance/convert/image-cache.
func ImageCacheDir(dataDir string) string {
	return filepath.Join(ConvertDataDir(dataDir), "image-cache")
}

// CalibDir returns <dataDir>/radiance/convert/calib/<id>.
func CalibDir(dataDir, id string) string {
	return filepath.Join(ConvertDataDir(dataDir), "calib", id)
}

// KLDDir returns <dataDir>/radiance/convert/kld/<id>.
func KLDDir(dataDir, id string) string {
	return filepath.Join(ConvertDataDir(dataDir), "kld", id)
}

// CorporaDir returns <dataDir>/radiance/convert/corpora.
func CorporaDir(dataDir string) string {
	return filepath.Join(ConvertDataDir(dataDir), "corpora")
}

// LogsDir returns <dataDir>/radiance/convert/logs.
func LogsDir(dataDir string) string {
	return filepath.Join(ConvertDataDir(dataDir), "logs")
}

// RecipesDir returns <dataDir>/radiance/convert/recipes.
func RecipesDir(dataDir string) string {
	return filepath.Join(ConvertDataDir(dataDir), "recipes")
}

// ConfigsDir returns <dataDir>/radiance/convert/configs/<jobID>.
func ConfigsDir(dataDir, jobID string) string {
	return filepath.Join(ConvertDataDir(dataDir), "configs", jobID)
}

// JobLogPath returns <dataDir>/radiance/convert/logs/<jobID>.log.
func JobLogPath(dataDir, jobID string) string {
	return filepath.Join(LogsDir(dataDir), jobID+".log")
}

// privateDir makes a folder that only toolchest's user can enter, also when it
// is there from an older version. The converter's containers run as that user
// (ContainerUser), so they can read what is in it.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Best effort: not every filesystem has modes.
	_ = os.Chmod(dir, 0o700)
	return nil
}

// radDir returns <modelsDir>/rad, which holds the checkpoints and .rad files.
func radDir(modelsDir string) string {
	return filepath.Join(modelsDir, models.RadModelsDirName)
}

// checkRadPath refuses a path, relative to the rad folder, that does not name
// something inside it.
func checkRadPath(rel string) error {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) == "." {
		return fmt.Errorf("the path %q is not inside the %s models folder", rel, models.RadModelsDirName)
	}
	return nil
}

// radPath returns the full path of something in the rad folder.
func radPath(modelsDir, rel string) (string, error) {
	if err := checkRadPath(rel); err != nil {
		return "", err
	}
	return filepath.Join(radDir(modelsDir), rel), nil
}

// StagingDir returns <modelsDir>/rad/.staging/<jobID> on the models filesystem
// so promotion into <modelsDir>/rad/local--<slug>/ is an instant atomic rename.
func StagingDir(modelsDir, jobID string) string {
	return filepath.Join(radDir(modelsDir), ".staging", jobID)
}

// OutputDir returns <modelsDir>/rad/local--<slug>.
func OutputDir(modelsDir, slug string) string {
	return filepath.Join(radDir(modelsDir), "local--"+slug)
}

// SanitizeSlug converts an arbitrary model name into a safe single-segment slug.
func SanitizeSlug(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "/", "-")
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), ".-_")
	if len(out) > 80 {
		out = out[:80]
	}
	if out == "" {
		return "model"
	}
	return strings.ToLower(out)
}

// ValidateOutputNames verifies slug and filename are safe single path segments
// with a .rad extension and no path traversal or hidden dot-prefixes.
func ValidateOutputNames(slug, filename string) error {
	if !safeSlugRe.MatchString(slug) || strings.Contains(slug, "..") || strings.HasPrefix(slug, ".") {
		return fmt.Errorf("invalid output slug %q", slug)
	}
	if strings.ContainsAny(filename, `/\`) || strings.Contains(filename, "..") || strings.HasPrefix(filename, ".") {
		return fmt.Errorf("invalid output filename %q", filename)
	}
	if !strings.HasSuffix(filename, ".rad") || len(filename) <= 4 {
		return fmt.Errorf("output filename %q must end with .rad", filename)
	}
	if !safeSlugRe.MatchString(filename) {
		return fmt.Errorf("invalid output filename %q", filename)
	}
	return nil
}

// PromoteStagedOutput verifies the staged .rad file exists and is non-empty,
// atomically renames it into <modelsDir>/rad/local--<slug>/<filename>, and
// writes a sibling <stem>.recipe copy for provenance.
func PromoteStagedOutput(modelsDir, jobID, slug, filename, recipeText string) (relPath string, size int64, err error) {
	if err := ValidateOutputNames(slug, filename); err != nil {
		return "", 0, err
	}
	stagedPath := filepath.Join(StagingDir(modelsDir, jobID), filename)
	info, err := os.Stat(stagedPath)
	if err != nil {
		return "", 0, fmt.Errorf("staged output missing: %w", err)
	}
	if info.IsDir() || info.Size() <= 0 {
		return "", 0, fmt.Errorf("staged output %s is empty", filename)
	}

	destDir := OutputDir(modelsDir, slug)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("create output directory: %w", err)
	}
	destPath := filepath.Join(destDir, filename)
	if err := os.Rename(stagedPath, destPath); err != nil {
		return "", 0, fmt.Errorf("promote staged .rad: %w", err)
	}
	if strings.TrimSpace(recipeText) != "" {
		stem := strings.TrimSuffix(filename, ".rad")
		recipePath := filepath.Join(destDir, stem+".recipe")
		if err := atomicfile.WriteMode(recipePath, []byte(recipeText), 0o644); err != nil {
			return "", 0, fmt.Errorf("write provenance recipe: %w", err)
		}
	}
	_ = os.RemoveAll(StagingDir(modelsDir, jobID))
	return path.Join("local--"+slug, filename), info.Size(), nil
}

// DiskRequirement specifies bytes required on the models and data volumes.
type DiskRequirement struct {
	ModelsBytes int64
	DataBytes   int64
}

// DiskCheckResult reports available vs required bytes on both volumes.
type DiskCheckResult struct {
	ModelsAvailBytes int64 `json:"models_avail_bytes"`
	DataAvailBytes   int64 `json:"data_avail_bytes"`
	SameFilesystem   bool  `json:"same_filesystem"`
	ModelsNeedBytes  int64 `json:"models_need_bytes"`
	DataNeedBytes    int64 `json:"data_need_bytes"`
}

// CheckDiskSpace checks available space on modelsDir and dataDir, deduplicating
// when both reside on the same mount/device so space is not double-counted. It
// keeps the same reserve free as a download does. Free space that cannot be
// read is -1 in the result, and passes.
func CheckDiskSpace(modelsDir, dataDir string, req DiskRequirement) (DiskCheckResult, error) {
	mDir := existingAncestor(modelsDir)
	dDir := existingAncestor(dataDir)
	res := DiskCheckResult{
		ModelsAvailBytes: freeBytes(mDir),
		DataAvailBytes:   freeBytes(dDir),
		SameFilesystem:   sameDevice(mDir, dDir),
		ModelsNeedBytes:  req.ModelsBytes,
		DataNeedBytes:    req.DataBytes,
	}

	const gib = float64(1 << 30)
	check := func(where string, avail, need int64) error {
		need += huggingface.DiskSafetyMarginBytes
		if avail < 0 || avail >= need {
			return nil
		}
		return fmt.Errorf("not enough free space %s: need %.1f GiB (with %.0f GiB that must stay free), only %.1f GiB free",
			where, float64(need)/gib, float64(huggingface.DiskSafetyMarginBytes)/gib, float64(avail)/gib)
	}
	if res.SameFilesystem {
		return res, check("on the disk with the models and the data", res.ModelsAvailBytes, req.ModelsBytes+req.DataBytes)
	}
	if req.ModelsBytes > 0 {
		if err := check("on the models volume", res.ModelsAvailBytes, req.ModelsBytes); err != nil {
			return res, err
		}
	}
	if req.DataBytes > 0 {
		return res, check("on the data volume (calibration and KLD)", res.DataAvailBytes, req.DataBytes)
	}
	return res, nil
}

func existingAncestor(p string) string {
	cur := filepath.Clean(p)
	for {
		if _, err := os.Stat(cur); err == nil {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur
		}
		cur = parent
	}
}

// freeBytes returns the free space of the filesystem that holds dir, or -1
// when it cannot be read.
func freeBytes(dir string) int64 {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return -1
	}
	return int64(fs.Bavail) * int64(fs.Bsize)
}

func sameDevice(a, b string) bool {
	var sa, sb syscall.Stat_t
	return syscall.Stat(a, &sa) == nil && syscall.Stat(b, &sb) == nil && sa.Dev == sb.Dev
}

// DirSize returns total bytes of all regular files under dir (0 on error). A
// file with more than one name counts once.
func DirSize(dir string) int64 {
	type fileID struct{ dev, ino uint64 }
	seen := map[fileID]bool{}
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
			id := fileID{uint64(st.Dev), uint64(st.Ino)}
			if seen[id] {
				return nil
			}
			seen[id] = true
		}
		total += info.Size()
		return nil
	})
	return total
}
