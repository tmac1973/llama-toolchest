package radconvert

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/readonly"
)

// SchemaVersion is the radiance_convert.json format this build reads and writes.
const SchemaVersion = 1

var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("id already in use")
)

type storeFile struct {
	SchemaVersion int                 `json:"schema_version"`
	Jobs          []Job               `json:"jobs"`
	Calibrations  []CalibrationRecord `json:"calibrations"`
	Corpora       []CorpusEntry       `json:"corpora"`
}

// Store persists conversion jobs, saved calibration directories, and custom
// corpora to <data>/config/radiance_convert.json (mode 0600).
type Store struct {
	f *jsonstore.File[storeFile]
}

// StorePath returns where the converter store lives under dataDir.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "radiance_convert.json")
}

// LoadStore opens or initializes the converter store under dataDir.
func LoadStore(dataDir string) *Store {
	s := &Store{
		f: jsonstore.Open(
			StorePath(dataDir),
			"Radiance converter",
			SchemaVersion,
			storeFile{SchemaVersion: SchemaVersion},
		),
	}
	// Up to 2.79, toolchest also called a calibration complete when Radiance
	// had saved nothing. Such a record is of no use to a conversion.
	s.f.Fix(func(d *storeFile) {
		for i := range d.Calibrations {
			if c := &d.Calibrations[i]; !hasCalibrationFiles(c.DirPath) {
				c.Complete, c.LayersCompleted, c.SizeBytes = false, nil, 0
			}
		}
	})
	return s
}

// hasCalibrationFiles reports whether a folder has a file at all, or cannot be
// read, in which case nothing is known about it.
func hasCalibrationFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return len(entries) > 0
}

// ReadOnlyReason returns "" when writable, or the reason the store is read-only.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

// writable returns the error of a read-only store. A delete checks it before
// it removes files whose record would stay.
func (s *Store) writable() error {
	return readonly.Check(s.ReadOnlyReason(), jsonstore.ErrReadOnly)
}

func cloneValue[T any](v T) T {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out T
	if json.Unmarshal(raw, &out) != nil {
		return v
	}
	return out
}

// jobList, calibrationList and corpusList do the ID-keyed work on the
// slices of the store file.
var (
	jobList = jsonstore.List[Job]{
		Name: "conversion job", ID: func(j Job) string { return j.ID },
		Clone: cloneValue[Job], NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
	calibrationList = jsonstore.List[CalibrationRecord]{
		Name: "calibration", ID: func(c CalibrationRecord) string { return c.ID },
		Clone: cloneValue[CalibrationRecord], NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
	corpusList = jsonstore.List[CorpusEntry]{
		Name: "corpus", ID: func(c CorpusEntry) string { return c.ID },
		Clone: cloneValue[CorpusEntry], NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
)

// newestFirst returns copies of items, which a store file has oldest first.
func newestFirst[T any](l jsonstore.List[T], items []T) []T {
	out := l.All(items)
	slices.Reverse(out)
	return out
}

// Jobs returns deep copies of all jobs, newest first.
func (s *Store) Jobs() (out []Job) {
	s.f.View(func(d *storeFile) { out = newestFirst(jobList, d.Jobs) })
	return out
}

// Job returns a deep copy of one job by ID.
func (s *Store) Job(id string) (job Job, err error) {
	s.f.View(func(d *storeFile) { job, err = jobList.Get(d.Jobs, id) })
	return job, err
}

// AddJob persists a new job.
func (s *Store) AddJob(job Job) error {
	return s.f.Update(func(d *storeFile) error { return jobList.Add(&d.Jobs, job) })
}

// UpdateJob mutates an existing job atomically. An error from fn leaves the
// job as it was. When only the save fails, the change stays in memory.
func (s *Store) UpdateJob(id string, fn func(*Job) error) (Job, error) {
	var updated Job
	err := s.f.Update(func(d *storeFile) error {
		j, err := jobList.Get(d.Jobs, id)
		if err != nil {
			return err
		}
		if err := fn(&j); err != nil {
			return err
		}
		updated = j
		return jobList.Replace(&d.Jobs, j)
	})
	return updated, err
}

// updateJobAlways is UpdateJob for a change that must show even when it
// cannot be saved: it is then in memory only. It returns the save's error.
func (s *Store) updateJobAlways(id string, fn func(*Job)) error {
	_, err := s.UpdateJob(id, func(j *Job) error {
		fn(j)
		return nil
	})
	if errors.Is(err, jsonstore.ErrReadOnly) {
		// A read-only file refuses before the change is made.
		s.f.Fix(func(d *storeFile) { _ = jobList.Edit(&d.Jobs, id, fn) })
	}
	return err
}

// addPaused adds ids to the Radiance instances that a job has paused, and
// returns all of them: an earlier run that kept its GPUs can have left some.
func (s *Store) addPaused(jobID string, ids []string) ([]string, error) {
	if len(ids) == 0 {
		job, err := s.Job(jobID)
		return job.SuspendedRadianceIDs, err
	}
	job, err := s.UpdateJob(jobID, func(j *Job) error {
		for _, id := range ids {
			if !slices.Contains(j.SuspendedRadianceIDs, id) {
				j.SuspendedRadianceIDs = append(j.SuspendedRadianceIDs, id)
			}
		}
		return nil
	})
	return job.SuspendedRadianceIDs, err
}

// forgetPaused removes ids from the Radiance instances that a job has
// paused, once they were started again.
func (s *Store) forgetPaused(jobID string, ids []string) error {
	_, err := s.UpdateJob(jobID, func(j *Job) error {
		j.SuspendedRadianceIDs = slices.DeleteFunc(j.SuspendedRadianceIDs, func(id string) bool {
			return slices.Contains(ids, id)
		})
		return nil
	})
	return err
}

// DeleteJob removes a job record by ID.
func (s *Store) DeleteJob(id string) error {
	return s.f.Update(func(d *storeFile) error { return jobList.Delete(&d.Jobs, id) })
}

// Calibrations returns all saved calibration records, newest first.
func (s *Store) Calibrations() (out []CalibrationRecord) {
	s.f.View(func(d *storeFile) { out = newestFirst(calibrationList, d.Calibrations) })
	return out
}

// Calibration returns one saved calibration record by ID.
func (s *Store) Calibration(id string) (rec CalibrationRecord, err error) {
	s.f.View(func(d *storeFile) { rec, err = calibrationList.Get(d.Calibrations, id) })
	return rec, err
}

// UpsertCalibration inserts or replaces a calibration record by ID.
func (s *Store) UpsertCalibration(rec CalibrationRecord) error {
	return s.f.Update(func(d *storeFile) error {
		calibrationList.Put(&d.Calibrations, rec)
		return nil
	})
}

// DeleteCalibration removes a calibration record by ID.
func (s *Store) DeleteCalibration(id string) error {
	return s.f.Update(func(d *storeFile) error { return calibrationList.Delete(&d.Calibrations, id) })
}

// Corpora returns all custom/blended persisted corpora, newest first.
func (s *Store) Corpora() (out []CorpusEntry) {
	s.f.View(func(d *storeFile) { out = newestFirst(corpusList, d.Corpora) })
	return out
}

// Corpus returns one persisted corpus by ID.
func (s *Store) Corpus(id string) (entry CorpusEntry, err error) {
	s.f.View(func(d *storeFile) { entry, err = corpusList.Get(d.Corpora, id) })
	return entry, err
}

// AddCorpus saves a new custom or blended corpus record.
func (s *Store) AddCorpus(entry CorpusEntry) error {
	return s.f.Update(func(d *storeFile) error { return corpusList.Add(&d.Corpora, entry) })
}

// DeleteCorpus removes a corpus record by ID.
func (s *Store) DeleteCorpus(id string) error {
	return s.f.Update(func(d *storeFile) error { return corpusList.Delete(&d.Corpora, id) })
}
