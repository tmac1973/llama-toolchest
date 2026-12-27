package huggingface

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/redact"
)

// defaultHFMaxLFSFileBytes is Hugging Face Hub's hard 50.0 GB per-file limit
// on legacy Git LFS batch uploads. Files at or above this size are uploaded
// via Hugging Face Xet (hf_xet / `hf upload`), which supports up to 500 GB.
const defaultHFMaxLFSFileBytes int64 = 50_000_000_000

var xetPercentRe = regexp.MustCompile(`(\d{1,3})%`)

// AccountInfo holds the identity and write-access check returned by WhoAmI.
type AccountInfo struct {
	Username  string   `json:"username"`
	Orgs      []string `json:"orgs,omitempty"`
	CanWrite  bool     `json:"can_write"`
	TokenRole string   `json:"token_role,omitempty"`
}

// RepoInfo describes a created or existing Hugging Face model repository.
type RepoInfo struct {
	RepoID  string `json:"repo_id"`
	URL     string `json:"url"`
	Private bool   `json:"private"`
	Created bool   `json:"created"`
}

// UploadFile describes one file to upload to a Hugging Face repository.
// Either LocalPath (streamed from disk — preferred for large .rad files) or
// Content (in-memory bytes for README.md / .recipe / .kld.json) must be set.
type UploadFile struct {
	PathInRepo string
	LocalPath  string
	Content    []byte
}

// UploadProgress reports upload progress across files.
type UploadProgress struct {
	Stage      string `json:"stage"` // hashing | preupload | uploading | uploading (xet) | validating (xet) | committing | done
	File       string `json:"file,omitempty"`
	BytesSent  int64  `json:"bytes_sent"`
	BytesTotal int64  `json:"bytes_total"`
	Percent    int    `json:"percent"`
	Detail     string `json:"detail,omitempty"`
}

// CommitResult summarizes a completed Hugging Face Hub commit.
type CommitResult struct {
	RepoID    string `json:"repo_id"`
	RepoURL   string `json:"repo_url"`
	CommitSHA string `json:"commit_sha,omitempty"`
	CommitURL string `json:"commit_url,omitempty"`
}

func (c *Client) siteURL() string {
	if c.siteBase != "" {
		return strings.TrimRight(c.siteBase, "/")
	}
	return SiteURL
}

// WhoAmI calls GET /api/whoami-v2 using the configured Bearer token and checks
// whether the token has write permission to create/push model repositories.
func (c *Client) WhoAmI(ctx context.Context) (AccountInfo, error) {
	if strings.TrimSpace(c.Token()) == "" {
		return AccountInfo{}, errors.New("no Hugging Face token is saved in Settings; add a token with write permission to publish models")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL()+"/whoami-v2", nil)
	if err != nil {
		return AccountInfo{}, err
	}
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return AccountInfo{}, fmt.Errorf("contacting Hugging Face: %w", redact.Error(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return AccountInfo{}, errors.New("Hugging Face rejected the saved token; check your token in Settings")
	}
	if resp.StatusCode >= 400 {
		return AccountInfo{}, fmt.Errorf("Hugging Face whoami answered HTTP %d", resp.StatusCode)
	}
	var raw struct {
		Name string `json:"name"`
		Orgs []struct {
			Name string `json:"name"`
		} `json:"orgs"`
		Auth struct {
			AccessToken struct {
				Role        string `json:"role"`
				FineGrained *struct {
					Scoped []struct {
						Permissions []string `json:"permissions"`
					} `json:"scoped"`
				} `json:"fineGrained"`
			} `json:"accessToken"`
		} `json:"auth"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return AccountInfo{}, fmt.Errorf("reading Hugging Face identity: %w", err)
	}
	info := AccountInfo{
		Username:  raw.Name,
		TokenRole: raw.Auth.AccessToken.Role,
	}
	for _, o := range raw.Orgs {
		if o.Name != "" {
			info.Orgs = append(info.Orgs, o.Name)
		}
	}
	role := strings.ToLower(raw.Auth.AccessToken.Role)
	switch {
	case role == "write":
		info.CanWrite = true
	case role == "finegrained" && raw.Auth.AccessToken.FineGrained != nil:
		// The repository permissions are "repo.content.read",
		// "repo.access.read" and "repo.write". The others that end in
		// ".write" are for inference, discussions and the like, and the
		// global ones are never about repositories.
		for _, sc := range raw.Auth.AccessToken.FineGrained.Scoped {
			for _, p := range sc.Permissions {
				p = strings.ToLower(p)
				if strings.HasPrefix(p, "repo.") && strings.HasSuffix(p, "write") {
					info.CanWrite = true
				}
			}
		}
	case role == "":
		// Classic tokens without role metadata on custom/mock servers.
		info.CanWrite = true
	}
	if !info.CanWrite {
		return info, errors.New("the Hugging Face token in Settings is read-only; create a token with write access and save it in Settings before publishing")
	}
	return info, nil
}

// EnsureRepo creates model repository repoID ("owner/name") on Hugging Face,
// private when private is true. If the repository already exists, it is used
// as it is: Created is false and Private is its real visibility. An existing
// repository that is public, or whose visibility cannot be read, is an error
// when private was asked for, so that nothing private is uploaded to it.
func (c *Client) EnsureRepo(ctx context.Context, repoID string, private bool) (RepoInfo, error) {
	repoID = strings.TrimSpace(repoID)
	if err := checkRepoID(repoID); err != nil {
		return RepoInfo{}, err
	}
	owner, name, _ := strings.Cut(repoID, "/")
	payload := map[string]any{
		"type":         "model",
		"name":         name,
		"organization": owner,
		"private":      private,
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL()+"/repos/create", bytes.NewReader(buf))
	if err != nil {
		return RepoInfo{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return RepoInfo{}, fmt.Errorf("create Hugging Face repo %s: %w", repoID, redact.Error(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	info := RepoInfo{RepoID: repoID, URL: c.siteURL() + "/" + repoID, Private: private, Created: true}
	if resp.StatusCode == http.StatusConflict {
		info.Created = false
		isPrivate, err := c.repoIsPrivate(ctx, repoID)
		switch {
		case err != nil && private:
			return RepoInfo{}, fmt.Errorf("%s already exists on Hugging Face, and the app could not check that it is private. Nothing was uploaded. %w", repoID, err)
		case err != nil:
			// Public was asked for, so the upload shows nothing that was
			// meant to be private.
			slog.Warn("could not read the visibility of a Hugging Face repository", "repo", repoID, "error", err)
		case private && !isPrivate:
			return RepoInfo{}, fmt.Errorf("%s already exists on Hugging Face and is public, but you asked for a private repository. Nothing was uploaded. Make it private on Hugging Face, or use a different name", repoID)
		default:
			info.Private = isPrivate
		}
		return info, nil
	}
	if resp.StatusCode >= 400 {
		return RepoInfo{}, fmt.Errorf("create Hugging Face repo %s failed (HTTP %d): %s", repoID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return info, nil
}

// repoIsPrivate asks Hugging Face whether an existing repository is private.
func (c *Client) repoIsPrivate(ctx context.Context, repoID string) (bool, error) {
	var raw struct {
		Private *bool `json:"private"`
	}
	if err := c.getModelJSON(ctx, c.apiURL()+"/models/"+repoID, repoID, &raw); err != nil {
		return false, redact.Error(err)
	}
	if raw.Private == nil {
		return false, errors.New("Hugging Face did not say whether the repository is private")
	}
	return *raw.Private, nil
}

type preparedUploadFile struct {
	UploadFile
	size   int64
	sha256 string
	sample []byte
	isLFS  bool
}

// UploadFiles uploads files to repoID on branch ("main" if empty) using
// Hugging Face's preupload + Git LFS batch (single-part and multipart S3
// streaming) + atomic NDJSON commit APIs. Large files are streamed from disk
// with bounded memory.
func (c *Client) UploadFiles(ctx context.Context, repoID, branch, commitMsg string, files []UploadFile, progress func(UploadProgress)) (CommitResult, error) {
	if len(files) == 0 {
		return CommitResult{}, errors.New("no files to upload")
	}
	repoID = strings.TrimSpace(repoID)
	if err := checkRepoID(repoID); err != nil {
		return CommitResult{}, err
	}
	if branch == "" {
		branch = "main"
	}
	if commitMsg == "" {
		commitMsg = "Upload Radiance converted model"
	}
	emit := func(p UploadProgress) {
		if progress != nil {
			progress(p)
		}
	}

	// 0. Check file sizes upfront; Hugging Face's legacy Git LFS batch endpoint
	// rejects single files over 50.0 GB (HTTP 422), so route >=50 GB uploads
	// through Hugging Face Xet (`hf_xet`) which supports single files up to 500 GB.
	lfsLimit := c.lfsMaxBytes
	if lfsLimit <= 0 {
		lfsLimit = defaultHFMaxLFSFileBytes
	}
	var quickTotal, maxSingle int64
	for _, f := range files {
		sz := int64(len(f.Content))
		if f.LocalPath != "" {
			info, err := os.Stat(f.LocalPath)
			if err != nil {
				return CommitResult{}, fmt.Errorf("stat %s: %w", f.PathInRepo, err)
			}
			sz = info.Size()
		}
		quickTotal += sz
		if sz > maxSingle {
			maxSingle = sz
		}
	}
	if maxSingle >= lfsLimit {
		return c.uploadViaXet(ctx, repoID, branch, commitMsg, files, quickTotal, emit)
	}

	// 1. Stat, sample, and compute SHA-256 for every file.
	prepared := make([]preparedUploadFile, 0, len(files))
	var totalBytes int64
	for _, f := range files {
		pf, err := prepareUploadFile(f)
		if err != nil {
			return CommitResult{}, err
		}
		totalBytes += pf.size
		prepared = append(prepared, pf)
		emit(UploadProgress{Stage: "hashing", File: f.PathInRepo, BytesTotal: totalBytes})
	}

	// 2. Call preupload to let HF classify LFS vs regular files.
	emit(UploadProgress{Stage: "preupload", BytesTotal: totalBytes})
	if err := c.preupload(ctx, repoID, branch, prepared); err != nil {
		return CommitResult{}, err
	}

	// 3. Upload LFS files via LFS batch API (single-part or multipart S3).
	var lfsFiles []preparedUploadFile
	for _, pf := range prepared {
		if pf.isLFS {
			lfsFiles = append(lfsFiles, pf)
		}
	}
	var bytesSent int64
	if len(lfsFiles) > 0 {
		if err := c.uploadLFSObjects(ctx, repoID, lfsFiles, totalBytes, &bytesSent, emit); err != nil {
			return CommitResult{}, err
		}
	}

	// 4. Commit all files atomically with NDJSON.
	emit(UploadProgress{Stage: "committing", BytesSent: bytesSent, BytesTotal: totalBytes, Percent: 99})
	res, err := c.commitNDJSON(ctx, repoID, branch, commitMsg, prepared)
	if err != nil {
		return CommitResult{}, err
	}
	emit(UploadProgress{Stage: "done", BytesSent: totalBytes, BytesTotal: totalBytes, Percent: 100})
	return res, nil
}

// The Python packages that upload files over the Git LFS limit. They run with
// the user's write token, so the versions are exact.
//
// To update: take the current stable versions from
// https://pypi.org/project/huggingface_hub/ and https://pypi.org/project/hf-xet/
// (the first names the range of the second that it accepts). Then check in
// the source of the new release that the names xetUploadScript uses are still
// there. Its progress hook, _upload_pipeline._LiveDisplay.new_xet_callback, is
// private: when it moves, uploads still work but show no progress.
const (
	xetHubPackage = "huggingface_hub[hf_xet]==2.8.0"
	xetPackage    = "hf_xet==1.8.2"
)

// xetStopDelay is how long a cancelled Xet upload has to stop before it is
// killed.
const xetStopDelay = 5 * time.Second

const xetUploadScript = `
import json, sys, time
from huggingface_hub import HfApi

try:
    from huggingface_hub._upload_pipeline import _LiveDisplay

    def _json_xet_callback(_display):
        last = 0.0
        def callback(g, *args, **kwargs):
            nonlocal last
            now = time.monotonic()
            if now - last < 0.5:
                return
            last = now
            shard = getattr(g, "shard", None)
            payload = {
                "bytes_done": int(getattr(g, "total_bytes_completed", 0) or 0),
                "bytes_total": int(getattr(g, "total_bytes", 0) or 0),
                "transfer_done": int(getattr(g, "total_transfer_bytes_completed", 0) or 0),
                "transfer_total": int(getattr(g, "total_transfer_bytes", 0) or 0),
                "rate": float(getattr(g, "total_transfer_bytes_completion_rate", 0.0) or 0.0),
                "proc_rate": float(getattr(g, "total_bytes_completion_rate", 0.0) or 0.0),
                "shards_done": int(getattr(shard, "total_shards_completed", 0) or 0) if shard else 0,
                "shards_total": int(getattr(shard, "total_shards", 0) or 0) if shard else 0,
            }
            print("XET_PROGRESS " + json.dumps(payload), flush=True)
        return callback

    _LiveDisplay.new_xet_callback = _json_xet_callback
except Exception:
    pass

repo_id, folder, branch, msg = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
info = HfApi().upload_folder(
    folder_path=folder,
    repo_id=repo_id,
    repo_type="model",
    revision=branch,
    commit_message=msg,
)
if getattr(info, "oid", None):
    print("COMMIT_OID " + str(info.oid), flush=True)
if getattr(info, "commit_url", None):
    print("COMMIT_URL " + str(info.commit_url), flush=True)
`

type xetProgressEvent struct {
	BytesDone     int64   `json:"bytes_done"`
	BytesTotal    int64   `json:"bytes_total"`
	TransferDone  int64   `json:"transfer_done"`
	TransferTotal int64   `json:"transfer_total"`
	Rate          float64 `json:"rate"`
	ProcRate      float64 `json:"proc_rate"`
	ShardsDone    int64   `json:"shards_done"`
	ShardsTotal   int64   `json:"shards_total"`
}

func formatByteSize(b int64) string {
	const (
		kib = 1024.0
		mib = 1024.0 * kib
		gib = 1024.0 * mib
	)
	f := float64(b)
	switch {
	case f >= gib:
		return fmt.Sprintf("%.1f GiB", f/gib)
	case f >= mib:
		return fmt.Sprintf("%.1f MiB", f/mib)
	case f >= kib:
		return fmt.Sprintf("%.1f KiB", f/kib)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func formatRate(bps float64) string {
	if bps <= 0 {
		return ""
	}
	const (
		kb = 1000.0
		mb = 1000.0 * kb
		gb = 1000.0 * mb
	)
	switch {
	case bps >= gb:
		return fmt.Sprintf("%.1f GB/s", bps/gb)
	case bps >= mb:
		return fmt.Sprintf("%.1f MB/s", bps/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0f KB/s", bps/kb)
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func progressFromXetEvent(ev xetProgressEvent, largestName string, fallbackTotal int64, lastPct int) UploadProgress {
	tot := ev.BytesTotal
	if tot <= 0 {
		tot = fallbackTotal
	}
	stage := "uploading (xet)"
	var sent, denom int64
	var pctVal int
	var parts []string

	if ev.ShardsTotal > 0 && ev.ShardsDone < ev.ShardsTotal && ev.TransferTotal > 0 && ev.TransferDone >= ev.TransferTotal {
		stage = "validating (xet)"
		sent = ev.TransferDone
		denom = ev.TransferTotal
		pctVal = 98
		parts = append(parts, fmt.Sprintf("Validating chunks %d/%d", ev.ShardsDone, ev.ShardsTotal))
	} else if ev.TransferTotal > 0 {
		sent = ev.TransferDone
		denom = ev.TransferTotal
		// Blend file processing (chunking/hashing) + network transfer so the bar
		// moves steadily from the start even before large transfers finish.
		procFrac := 0.0
		if tot > 0 {
			procFrac = min(1.0, float64(ev.BytesDone)/float64(tot))
		}
		txFrac := min(1.0, float64(ev.TransferDone)/float64(ev.TransferTotal))
		// Weight transfer 80%, processing 20% so progress reflects real upload time.
		pctVal = int((procFrac*0.20 + txFrac*0.80) * 98.0)
		parts = append(parts, fmt.Sprintf("Uploaded %s / %s", formatByteSize(ev.TransferDone), formatByteSize(ev.TransferTotal)))
		if ev.BytesDone > 0 && ev.BytesDone < tot {
			parts = append(parts, fmt.Sprintf("hashed %s / %s", formatByteSize(ev.BytesDone), formatByteSize(tot)))
		}
		if r := formatRate(ev.Rate); r != "" {
			parts = append(parts, r)
		}
	} else {
		stage = "hashing (xet)"
		sent = ev.BytesDone
		denom = tot
		if tot > 0 {
			pctVal = int(min(1.0, float64(ev.BytesDone)/float64(tot)) * 20.0)
		}
		if ev.BytesDone > 0 {
			parts = append(parts, fmt.Sprintf("Chunking %s / %s", formatByteSize(ev.BytesDone), formatByteSize(tot)))
		}
		if r := formatRate(ev.ProcRate); r != "" {
			parts = append(parts, r)
		}
	}

	if pctVal < lastPct {
		pctVal = lastPct
	}
	if pctVal < 1 {
		pctVal = 1
	}
	if pctVal > 99 {
		pctVal = 99
	}
	return UploadProgress{
		Stage:      stage,
		File:       largestName,
		BytesSent:  sent,
		BytesTotal: denom,
		Percent:    pctVal,
		Detail:     strings.Join(parts, " · "),
	}
}

// xetCommand is the command that uploads stageDir with Hugging Face's own
// client: xetUploadScript through uv, or else the client's hf command,
// through uvx or as it is installed on the machine. The versions are pinned,
// except for an installed hf.
func xetCommand(repoID, stageDir, branch, commitMsg string) (bin string, args []string, err error) {
	hfArgs := []string{"upload", repoID, stageDir, ".", "--repo-type", "model", "--revision", branch, "--commit-message", commitMsg}
	if p, err := exec.LookPath("uv"); err == nil {
		return p, []string{"run", "--no-project", "--with", xetHubPackage, "--with", xetPackage,
			"python", "-c", xetUploadScript, repoID, stageDir, branch, commitMsg}, nil
	}
	if p, err := exec.LookPath("uvx"); err == nil {
		return p, append([]string{"--from", xetHubPackage, "--with", xetPackage, "hf"}, hfArgs...), nil
	}
	if p, err := exec.LookPath("hf"); err == nil {
		return p, hfArgs, nil
	}
	return "", nil, errors.New("file exceeds Hugging Face's 50.0 GB Git LFS limit and requires Hugging Face Xet (hf_xet), but neither 'uv', 'uvx', nor 'hf' is installed")
}

var outputURLRe = regexp.MustCompile(`https?://[^\s"'<>)]+`)

// hideSecrets prepares output of the Xet process for an error message. The
// process has the token and talks to signed addresses, and an HTTP error or
// a debug trace can print both.
func hideSecrets(out, token string) string {
	if token != "" {
		out = strings.ReplaceAll(out, token, "HIDDEN")
	}
	return outputURLRe.ReplaceAllStringFunc(out, redact.URL)
}

// uploadViaXet uploads files (including >50 GB .rad files) with the command
// of xetCommand.
func (c *Client) uploadViaXet(ctx context.Context, repoID, branch, commitMsg string, files []UploadFile, totalBytes int64, emit func(UploadProgress)) (CommitResult, error) {
	stageDir, err := os.MkdirTemp("", "llama-toolchest-hf-xet-*")
	if err != nil {
		return CommitResult{}, fmt.Errorf("create Xet staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	var largestName string
	for _, f := range files {
		rel := filepath.Clean(strings.TrimLeft(filepath.ToSlash(f.PathInRepo), "/"))
		if rel == "" || rel == "." || strings.HasPrefix(rel, "..") {
			return CommitResult{}, fmt.Errorf("invalid upload path %q", f.PathInRepo)
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return CommitResult{}, err
		}
		if f.LocalPath != "" {
			abs, aerr := filepath.Abs(f.LocalPath)
			if aerr != nil {
				return CommitResult{}, aerr
			}
			if err := os.Symlink(abs, dst); err != nil {
				return CommitResult{}, fmt.Errorf("stage %s for Xet upload: %w", f.PathInRepo, err)
			}
			largestName = f.PathInRepo
		} else {
			if err := os.WriteFile(dst, f.Content, 0o644); err != nil {
				return CommitResult{}, fmt.Errorf("write %s for Xet upload: %w", f.PathInRepo, err)
			}
		}
	}

	var bin string
	var args []string
	if c.xetCmdFn != nil {
		bin, args, err = c.xetCmdFn(ctx, repoID, stageDir, branch, commitMsg)
	} else {
		bin, args, err = xetCommand(repoID, stageDir, branch, commitMsg)
	}
	if err != nil {
		return CommitResult{}, err
	}

	emit(UploadProgress{Stage: "uploading (xet)", File: largestName, BytesTotal: totalBytes, Percent: 1, Detail: "Initializing Hugging Face Xet upload…"})
	token := c.Token()
	cmd := exec.CommandContext(ctx, bin, args...)
	// uv runs Python as a child process. A kill, the default on a cancel,
	// stops only uv: the upload goes on, and Wait blocks on its output. uv
	// passes SIGTERM on to the child.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = xetStopDelay
	cmd.Env = append(os.Environ(),
		"HF_TOKEN="+token,
		"HUGGING_FACE_HUB_TOKEN="+token,
		"HF_HUB_ENABLE_HF_TRANSFER=0",
		"HF_HUB_DISABLE_PROGRESS_BARS=0",
		"PYTHONUNBUFFERED=1",
	)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return CommitResult{}, fmt.Errorf("start Hugging Face Xet upload: %w", err)
	}

	var tail []string
	var commitURL, commitSHA string
	lastPct := 1
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		sc := bufio.NewScanner(pr)
		sc.Split(splitCRorLF)
		buf := make([]byte, 64*1024)
		sc.Buffer(buf, 512*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if raw, ok := strings.CutPrefix(line, "XET_PROGRESS "); ok {
				var ev xetProgressEvent
				if json.Unmarshal([]byte(raw), &ev) == nil {
					p := progressFromXetEvent(ev, largestName, totalBytes, lastPct)
					lastPct = p.Percent
					emit(p)
				}
				continue
			}
			if oid, ok := strings.CutPrefix(line, "COMMIT_OID "); ok {
				commitSHA = strings.TrimSpace(oid)
				continue
			}
			if u, ok := strings.CutPrefix(line, "COMMIT_URL "); ok {
				commitURL = strings.TrimSpace(u)
				continue
			}
			if strings.Contains(line, "https://huggingface.co/") && strings.Contains(line, "/commit/") {
				for _, tok := range strings.Fields(line) {
					if strings.HasPrefix(tok, "https://huggingface.co/") {
						commitURL = strings.TrimRight(tok, ".,)")
					}
				}
			}
			if m := xetPercentRe.FindStringSubmatch(line); len(m) == 2 {
				if pctVal, perr := strconv.Atoi(m[1]); perr == nil && pctVal >= 0 && pctVal <= 100 && pctVal >= lastPct {
					lastPct = pctVal
					if lastPct > 99 {
						lastPct = 99
					}
					emit(UploadProgress{
						Stage:      "uploading (xet)",
						File:       largestName,
						BytesSent:  totalBytes * int64(lastPct) / 100,
						BytesTotal: totalBytes,
						Percent:    lastPct,
					})
				}
			}
			tail = append(tail, line)
			if len(tail) > 12 {
				tail = tail[len(tail)-12:]
			}
		}
	}()

	waitErr := cmd.Wait()
	_ = pw.Close()
	<-readDone
	_ = pr.Close()
	if waitErr != nil {
		if ctx.Err() != nil {
			return CommitResult{}, ctx.Err()
		}
		return CommitResult{}, fmt.Errorf("Hugging Face Xet upload failed: %w\n%s", waitErr, hideSecrets(strings.Join(tail, "\n"), token))
	}

	emit(UploadProgress{Stage: "done", BytesSent: totalBytes, BytesTotal: totalBytes, Percent: 100})
	return CommitResult{
		RepoID:    repoID,
		RepoURL:   c.siteURL() + "/" + repoID,
		CommitSHA: commitSHA,
		CommitURL: commitURL,
	}, nil
}

func splitCRorLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i, b := range data {
		if b == '\n' || b == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func prepareUploadFile(f UploadFile) (preparedUploadFile, error) {
	if f.LocalPath != "" {
		fh, err := os.Open(f.LocalPath)
		if err != nil {
			return preparedUploadFile{}, fmt.Errorf("open %s: %w", f.PathInRepo, err)
		}
		defer fh.Close()
		info, err := fh.Stat()
		if err != nil {
			return preparedUploadFile{}, err
		}
		h := sha256.New()
		sample := make([]byte, 512)
		n, rerr := io.ReadFull(fh, sample)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return preparedUploadFile{}, rerr
		}
		sample = sample[:n]
		h.Write(sample)
		if _, err := io.Copy(h, fh); err != nil {
			return preparedUploadFile{}, err
		}
		return preparedUploadFile{
			UploadFile: f,
			size:       info.Size(),
			sha256:     hex.EncodeToString(h.Sum(nil)),
			sample:     sample,
		}, nil
	}
	sum := sha256.Sum256(f.Content)
	sample := f.Content
	if len(sample) > 512 {
		sample = sample[:512]
	}
	return preparedUploadFile{
		UploadFile: f,
		size:       int64(len(f.Content)),
		sha256:     hex.EncodeToString(sum[:]),
		sample:     sample,
	}, nil
}

func (c *Client) preupload(ctx context.Context, repoID, branch string, files []preparedUploadFile) error {
	reqFiles := make([]map[string]any, 0, len(files))
	for _, f := range files {
		reqFiles = append(reqFiles, map[string]any{
			"path":   f.PathInRepo,
			"size":   f.size,
			"sample": base64.StdEncoding.EncodeToString(f.sample),
		})
	}
	buf, _ := json.Marshal(map[string]any{"files": reqFiles})
	u := fmt.Sprintf("%s/models/%s/preupload/%s", c.apiURL(), repoID, url.PathEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(buf))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("preupload %s: %w", repoID, redact.Error(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("preupload %s failed (HTTP %d): %s", repoID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Files []struct {
			Path       string `json:"path"`
			UploadMode string `json:"uploadMode"`
		} `json:"files"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return fmt.Errorf("decode preupload: %w", err)
	}
	byPath := map[string]string{}
	for _, f := range out.Files {
		byPath[f.Path] = f.UploadMode
	}
	for i := range files {
		mode := byPath[files[i].PathInRepo]
		files[i].isLFS = mode == "lfs" || strings.HasSuffix(files[i].PathInRepo, ".rad")
	}
	return nil
}

// newActionRequest is http.NewRequestWithContext for an address from an LFS
// reply. Such an address can hold a signature, and the error for one that
// does not parse repeats all of it, so this error leaves it out.
func newActionRequest(ctx context.Context, method, href string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, href, body)
	if err != nil {
		return nil, errors.New("Hugging Face gave an upload address that is not valid")
	}
	return req, nil
}

// setActionAuth adds the token to a request whose address came from an LFS
// reply, but only when that address is on the Hugging Face site itself.
// The reply can also name a file store, which must not get the token. An
// Authorization header that the reply gave for the action stays.
func (c *Client) setActionAuth(req *http.Request) {
	if req.Header.Get("Authorization") != "" {
		return
	}
	site, err := url.Parse(c.siteURL())
	if err != nil || req.URL.Scheme != site.Scheme || !strings.EqualFold(req.URL.Host, site.Host) {
		return
	}
	c.SetAuth(req)
}

func (c *Client) uploadLFSObjects(ctx context.Context, repoID string, files []preparedUploadFile, totalBytes int64, bytesSent *int64, emit func(UploadProgress)) error {
	objs := make([]map[string]any, 0, len(files))
	byOID := map[string]preparedUploadFile{}
	for _, f := range files {
		objs = append(objs, map[string]any{"oid": f.sha256, "size": f.size})
		byOID[f.sha256] = f
	}
	payload, _ := json.Marshal(map[string]any{
		"operation": "upload",
		"transfers": []string{"basic", "multipart"},
		"objects":   objs,
		"hash_algo": "sha256",
	})
	batchURL := fmt.Sprintf("%s/%s.git/info/lfs/objects/batch", c.siteURL(), repoID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, batchURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/vnd.git-lfs+json")
	req.Header.Set("Accept", "application/vnd.git-lfs+json")
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("LFS batch %s: %w", repoID, redact.Error(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("LFS batch failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var batchResp struct {
		Transfer string `json:"transfer"`
		Objects  []struct {
			OID   string `json:"oid"`
			Size  int64  `json:"size"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Actions *struct {
				Upload *struct {
					Href   string            `json:"href"`
					Header map[string]string `json:"header"`
				} `json:"upload"`
				Verify *struct {
					Href   string            `json:"href"`
					Header map[string]string `json:"header"`
				} `json:"verify"`
			} `json:"actions"`
		} `json:"objects"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&batchResp); err != nil {
		return fmt.Errorf("decode LFS batch: %w", err)
	}

	uploadClient := &http.Client{Transport: c.httpClient.Transport}
	for _, obj := range batchResp.Objects {
		pf, ok := byOID[obj.OID]
		if !ok {
			continue
		}
		if obj.Error != nil {
			return fmt.Errorf("Hugging Face refused %s: %s (code %d)", pf.PathInRepo, strings.TrimSpace(obj.Error.Message), obj.Error.Code)
		}
		if obj.Actions == nil || obj.Actions.Upload == nil {
			// Already exists on Hugging Face LFS storage.
			*bytesSent += pf.size
			emit(UploadProgress{Stage: "uploading", File: pf.PathInRepo, BytesSent: *bytesSent, BytesTotal: totalBytes, Percent: pct(*bytesSent, totalBytes)})
			continue
		}
		up := obj.Actions.Upload
		if batchResp.Transfer == "multipart" && up.Header["chunk_size"] != "" {
			if err := c.uploadMultipartLFS(ctx, uploadClient, pf, up.Href, up.Header, totalBytes, bytesSent, emit); err != nil {
				return err
			}
		} else {
			if err := c.uploadBasicLFS(ctx, uploadClient, pf, up.Href, up.Header, totalBytes, bytesSent, emit); err != nil {
				return err
			}
		}
		if obj.Actions.Verify != nil && obj.Actions.Verify.Href != "" {
			vBody, _ := json.Marshal(map[string]any{"oid": obj.OID, "size": obj.Size})
			vReq, err := newActionRequest(ctx, http.MethodPost, obj.Actions.Verify.Href, bytes.NewReader(vBody))
			if err != nil {
				return err
			}
			vReq.Header.Set("Content-Type", "application/json")
			for k, v := range obj.Actions.Verify.Header {
				vReq.Header.Set(k, v)
			}
			c.setActionAuth(vReq)
			vResp, err := uploadClient.Do(vReq)
			if err != nil {
				return fmt.Errorf("verify LFS %s: %w", pf.PathInRepo, redact.Error(err))
			}
			vResp.Body.Close()
			if vResp.StatusCode >= 400 {
				return fmt.Errorf("verify LFS %s failed (HTTP %d)", pf.PathInRepo, vResp.StatusCode)
			}
		}
	}
	return nil
}

func (c *Client) uploadBasicLFS(ctx context.Context, client *http.Client, pf preparedUploadFile, href string, headers map[string]string, totalBytes int64, bytesSent *int64, emit func(UploadProgress)) error {
	var body io.Reader
	if pf.LocalPath != "" {
		fh, err := os.Open(pf.LocalPath)
		if err != nil {
			return err
		}
		defer fh.Close()
		body = &progressReader{r: fh, onRead: func(n int64) {
			*bytesSent += n
			emit(UploadProgress{Stage: "uploading", File: pf.PathInRepo, BytesSent: *bytesSent, BytesTotal: totalBytes, Percent: pct(*bytesSent, totalBytes)})
		}}
	} else {
		body = bytes.NewReader(pf.Content)
	}
	req, err := newActionRequest(ctx, http.MethodPut, href, body)
	if err != nil {
		return err
	}
	req.ContentLength = pf.size
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload %s: %w", pf.PathInRepo, redact.Error(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upload %s failed (HTTP %d)", pf.PathInRepo, resp.StatusCode)
	}
	if pf.LocalPath == "" {
		*bytesSent += pf.size
		emit(UploadProgress{Stage: "uploading", File: pf.PathInRepo, BytesSent: *bytesSent, BytesTotal: totalBytes, Percent: pct(*bytesSent, totalBytes)})
	}
	return nil
}

// multipartURLs returns the upload address of each part. Hugging Face names the
// parts in the header by number, with zeros in front ("00001").
func multipartURLs(headers map[string]string) map[int]string {
	urls := map[int]string{}
	for k, v := range headers {
		if n, err := strconv.ParseUint(k, 10, 31); err == nil {
			urls[int(n)] = v
		}
	}
	return urls
}

func (c *Client) uploadMultipartLFS(ctx context.Context, client *http.Client, pf preparedUploadFile, completeHref string, headers map[string]string, totalBytes int64, bytesSent *int64, emit func(UploadProgress)) error {
	chunkSize, err := strconv.ParseInt(headers["chunk_size"], 10, 64)
	if err != nil || chunkSize <= 0 {
		return fmt.Errorf("invalid multipart chunk_size %q", headers["chunk_size"])
	}
	partURLs := multipartURLs(headers)
	var ra io.ReaderAt
	if pf.LocalPath != "" {
		fh, err := os.Open(pf.LocalPath)
		if err != nil {
			return err
		}
		defer fh.Close()
		ra = fh
	} else {
		ra = bytes.NewReader(pf.Content)
	}

	type completedPart struct {
		PartNumber int    `json:"partNumber"`
		ETag       string `json:"etag"`
	}
	var parts []completedPart
	partNum := 1
	for offset := int64(0); offset < pf.size; offset += chunkSize {
		partURL := partURLs[partNum]
		if partURL == "" {
			return fmt.Errorf("missing multipart upload URL for part %d", partNum)
		}
		sz := min(chunkSize, pf.size-offset)
		sr := io.NewSectionReader(ra, offset, sz)
		pr := &progressReader{r: sr, onRead: func(n int64) {
			*bytesSent += n
			emit(UploadProgress{Stage: "uploading", File: pf.PathInRepo, BytesSent: *bytesSent, BytesTotal: totalBytes, Percent: pct(*bytesSent, totalBytes)})
		}}
		req, err := newActionRequest(ctx, http.MethodPut, partURL, pr)
		if err != nil {
			return err
		}
		req.ContentLength = sz
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("upload %s part %d: %w", pf.PathInRepo, partNum, redact.Error(err))
		}
		resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("upload %s part %d failed (HTTP %d)", pf.PathInRepo, partNum, resp.StatusCode)
		}
		parts = append(parts, completedPart{
			PartNumber: partNum,
			ETag:       strings.Trim(resp.Header.Get("ETag"), `"`),
		})
		partNum++
	}

	compBody, _ := json.Marshal(map[string]any{
		"oid":   pf.sha256,
		"parts": parts,
	})
	compReq, err := newActionRequest(ctx, http.MethodPost, completeHref, bytes.NewReader(compBody))
	if err != nil {
		return err
	}
	compReq.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		// The other entries are the chunk size and the part addresses.
		if strings.EqualFold(k, "Authorization") {
			compReq.Header.Set(k, v)
		}
	}
	c.setActionAuth(compReq)
	compResp, err := client.Do(compReq)
	if err != nil {
		return fmt.Errorf("complete multipart upload %s: %w", pf.PathInRepo, redact.Error(err))
	}
	compResp.Body.Close()
	if compResp.StatusCode >= 400 {
		return fmt.Errorf("complete multipart upload %s failed (HTTP %d)", pf.PathInRepo, compResp.StatusCode)
	}
	return nil
}

func (c *Client) commitNDJSON(ctx context.Context, repoID, branch, commitMsg string, files []preparedUploadFile) (CommitResult, error) {
	var buf bytes.Buffer
	writeLine := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
		buf.WriteByte('\n')
		return nil
	}
	_ = writeLine(map[string]any{
		"key":   "header",
		"value": map[string]any{"summary": commitMsg},
	})
	for _, pf := range files {
		if pf.isLFS {
			_ = writeLine(map[string]any{
				"key": "lfsFile",
				"value": map[string]any{
					"path": pf.PathInRepo,
					"algo": "sha256",
					"oid":  pf.sha256,
					"size": pf.size,
				},
			})
			continue
		}
		content := pf.Content
		if pf.LocalPath != "" {
			var err error
			content, err = os.ReadFile(pf.LocalPath)
			if err != nil {
				return CommitResult{}, err
			}
		}
		_ = writeLine(map[string]any{
			"key": "file",
			"value": map[string]any{
				"path":     pf.PathInRepo,
				"encoding": "base64",
				"content":  base64.StdEncoding.EncodeToString(content),
			},
		})
	}

	u := fmt.Sprintf("%s/models/%s/commit/%s", c.apiURL(), repoID, url.PathEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return CommitResult{}, err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return CommitResult{}, fmt.Errorf("commit %s: %w", repoID, redact.Error(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode >= 400 {
		return CommitResult{}, fmt.Errorf("commit %s failed (HTTP %d): %s", repoID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		CommitOid string `json:"commitOid"`
		CommitURL string `json:"commitUrl"`
	}
	_ = json.Unmarshal(raw, &out)
	return CommitResult{
		RepoID:    repoID,
		RepoURL:   c.siteURL() + "/" + repoID,
		CommitSHA: out.CommitOid,
		CommitURL: out.CommitURL,
	}, nil
}

type progressReader struct {
	r      io.Reader
	onRead func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 && p.onRead != nil {
		p.onRead(int64(n))
	}
	return n, err
}

func pct(done, total int64) int {
	if total <= 0 {
		return 0
	}
	v := int(done * 100 / total)
	if v > 100 {
		return 100
	}
	return v
}
