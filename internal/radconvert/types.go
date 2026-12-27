package radconvert

import (
	"cmp"
	"time"
)

// Job status values.
const (
	JobStatusQueued    = "queued"
	JobStatusRunning   = "running"
	JobStatusCompleted = "completed"
	JobStatusFailed    = "failed"
	JobStatusCanceled  = "canceled"
)

// Stage names in execution order.
const (
	StageDownload  = "download"
	StageCalibrate = "calibrate"
	StageKLDRecord = "kld_record"
	StageConvert   = "convert"
	StagePromote   = "promote"
	StageKLDRef    = "kld_ref"
)

// Stage status values.
const (
	StagePending   = "pending"
	StageRunning   = "running"
	StageCompleted = "completed"
	StageFailed    = "failed"
	StageSkipped   = "skipped"
)

// Source kinds.
const (
	SourceLocalCheckpoint = "local_checkpoint"
	SourceHFRepo          = "hf_repo"
)

// Corpus kinds.
const (
	CorpusBundled = "bundled"
	CorpusCustom  = "custom"
	CorpusBlended = "blended"
)

// SourceSpec identifies the checkpoint input for a conversion job.
type SourceSpec struct {
	Kind      string `json:"kind"`                 // "local_checkpoint" | "hf_repo"
	Repo      string `json:"repo,omitempty"`       // e.g. "google/gemma-4-31b-it"
	LocalPath string `json:"local_path,omitempty"` // path relative to <models>/rad/
}

// JobStage records the execution state of one stage in a conversion job.
type JobStage struct {
	Name       string    `json:"name"`
	Status     string    `json:"status"` // pending|running|completed|failed|skipped
	Message    string    `json:"message,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// KLDReport stores post-conversion KL-divergence and top-1 agreement metrics.
type KLDReport struct {
	MeanKLD         float64 `json:"mean_kld"`
	MedianKLD       float64 `json:"median_kld"`
	P99KLD          float64 `json:"p99_kld"`
	P999KLD         float64 `json:"p999_kld"`
	P9999KLD        float64 `json:"p9999_kld"`
	Top1Agreement   float64 `json:"top1_agreement"`
	ScoredPositions int64   `json:"scored_positions"`
	CorpusName      string  `json:"corpus_name,omitempty"`
	// CalibrationText is set when the model was calibrated with the same text.
	// The values are then lower than for any other text.
	CalibrationText bool   `json:"calibration_text,omitempty"`
	ReportRelPath   string `json:"report_rel_path,omitempty"`

	corpusID string // the corpus of the reference, as the report names it
}

// ServeHints captures model-card hints carried forward into Radiance instance
// handoff and auto-generated Hugging Face READMEs.
type ServeHints struct {
	ChatTemplatePath   string            `json:"chat_template_path,omitempty"`
	DraftMethod        string            `json:"draft_method,omitempty"`
	DraftRepo          string            `json:"draft_repo,omitempty"`
	HasVisionTower     bool              `json:"has_vision_tower,omitempty"`
	HasAudioTower      bool              `json:"has_audio_tower,omitempty"`
	RecommendedContext int64             `json:"recommended_context,omitempty"`
	Temperature        *float64          `json:"temperature,omitempty"`
	TopP               *float64          `json:"top_p,omitempty"`
	TopK               *int              `json:"top_k,omitempty"`
	MinP               *float64          `json:"min_p,omitempty"`
	ExtraYAML          string            `json:"extra_yaml,omitempty"`
	Notes              []string          `json:"notes,omitempty"`
	Quotes             map[string]string `json:"quotes,omitempty"`
}

// PublishRecord records a completed Hugging Face publish for a job.
type PublishRecord struct {
	RepoID         string    `json:"repo_id"`
	RepoURL        string    `json:"repo_url"`
	CommitSHA      string    `json:"commit_sha,omitempty"`
	Private        bool      `json:"private"`
	PublishedFiles []string  `json:"published_files,omitempty"`
	PublishedAt    time.Time `json:"published_at"`
}

// JobPatch carries optional field updates applied to a failed or canceled job
// before resuming it.
type JobPatch struct {
	RecipeText          *string     `json:"recipe_text,omitempty"`
	StripCalib          *bool       `json:"strip_calib,omitempty"`
	CalibLayersOverride *string     `json:"calib_layers_override,omitempty"`
	Image               *string     `json:"image,omitempty"`
	DraftSource         *SourceSpec `json:"draft_source,omitempty"`
	ExtraSetFlags       []string    `json:"extra_set_flags,omitempty"`
	Target              *TargetSpec `json:"target,omitempty"`
	PlannedHostPoolMiB  *int64      `json:"planned_host_pool_mib,omitempty"`
	UseGPUConvert       *bool       `json:"use_gpu_convert,omitempty"`
	GPUs                []int       `json:"gpus,omitempty"`
	KeepGPUsOnFailure   *bool       `json:"keep_gpus_on_failure,omitempty"`
	ServeHints          *ServeHints `json:"serve_hints,omitempty"`
}

// Job is one persisted Radiance conversion (and optional calibration / KLD) job.
type Job struct {
	ID                       string         `json:"id"`
	Name                     string         `json:"name"`
	Image                    string         `json:"image"`
	Source                   SourceSpec     `json:"source"`
	DraftSource              *SourceSpec    `json:"draft_source,omitempty"`
	ExtraSetFlags            []string       `json:"extra_set_flags,omitempty"`
	Target                   TargetSpec     `json:"target"`
	PlannedHostPoolMiB       int64          `json:"planned_host_pool_mib,omitempty"`
	RecipeName               string         `json:"recipe_name,omitempty"`
	RecipeText               string         `json:"recipe_text"`
	StripCalib               bool           `json:"strip_calib,omitempty"`
	ReuseRADPath             string         `json:"reuse_rad_path,omitempty"`
	OutputSlug               string         `json:"output_slug"`
	OutputFilename           string         `json:"output_filename"`
	OutputRelPath            string         `json:"output_rel_path,omitempty"`
	OutputSizeBytes          int64          `json:"output_size_bytes,omitempty"`
	CalibrationID            string         `json:"calibration_id,omitempty"`
	CorpusID                 string         `json:"corpus_id,omitempty"`
	KLDCorpusID              string         `json:"kld_corpus_id,omitempty"`
	CalibLayersOverride      string         `json:"calib_layers_override,omitempty"`
	RunCalibration           bool           `json:"run_calibration,omitempty"`
	RunKLD                   bool           `json:"run_kld,omitempty"`
	UseGPUConvert            bool           `json:"use_gpu_convert,omitempty"`
	GPUs                     []int          `json:"gpus,omitempty"`
	PauseConflictingRadiance bool           `json:"pause_conflicting_radiance,omitempty"`
	KeepGPUsOnFailure        bool           `json:"keep_gpus_on_failure,omitempty"`
	SuspendedRadianceIDs     []string       `json:"suspended_radiance_ids,omitempty"`
	Status                   string         `json:"status"`
	CurrentStage             string         `json:"current_stage,omitempty"`
	Stages                   []JobStage     `json:"stages,omitempty"`
	KLD                      *KLDReport     `json:"kld,omitempty"`
	ServeHints               *ServeHints    `json:"serve_hints,omitempty"`
	Error                    string         `json:"error,omitempty"`
	CreatedAt                time.Time      `json:"created_at"`
	StartedAt                time.Time      `json:"started_at,omitempty"`
	FinishedAt               time.Time      `json:"finished_at,omitempty"`
	Publish                  *PublishRecord `json:"publish,omitempty"`
}

// CalibrationRecord persists metadata for a reusable Hessian calibration directory.
type CalibrationRecord struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	SourceKey       string       `json:"source_key"`
	ModelType       string       `json:"model_type,omitempty"`
	CorpusID        string       `json:"corpus_id,omitempty"`
	CorpusTokens    int64        `json:"corpus_tokens,omitempty"`
	LayersCompleted []LayerRange `json:"layers_completed,omitempty"`
	TotalLayers     int          `json:"total_layers,omitempty"`
	Complete        bool         `json:"complete,omitempty"`
	DirPath         string       `json:"dir_path"`
	SizeBytes       int64        `json:"size_bytes,omitempty"`
	HasKLDRef       bool         `json:"has_kld_ref,omitempty"`
	KLDRefDir       string       `json:"kld_ref_dir,omitempty"`
	// KLDCorpusID is the corpus of the KLD reference. An older toolchest did
	// not save it: its references use the text of the calibration.
	KLDCorpusID string    `json:"kld_corpus_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// kldCorpus returns the ID of the corpus of the KLD reference.
func (c CalibrationRecord) kldCorpus() string {
	return corpusKey(cmp.Or(c.KLDCorpusID, c.CorpusID))
}

// kldCorpus returns the ID of the corpus that a new KLD reference of the job
// uses. Jobs that an older toolchest saved have one corpus for both.
func (j *Job) kldCorpus() string {
	return corpusKey(cmp.Or(j.KLDCorpusID, j.CorpusID))
}

// CorpusEntry describes one calibration / KLD JSONL corpus.
type CorpusEntry struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"` // bundled | custom | blended
	Lines     int       `json:"lines"`
	Bytes     int64     `json:"bytes"`
	Path      string    `json:"path,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}
