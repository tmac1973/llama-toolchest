package radconvert

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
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
	return &Store{
		f: jsonstore.Open(
			StorePath(dataDir),
			"Radiance converter",
			SchemaVersion,
			storeFile{SchemaVersion: SchemaVersion},
		),
	}
}

// ReadOnlyReason returns "" when writable, or the reason the store is read-only.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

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

// Jobs returns deep copies of all jobs, newest first.
func (s *Store) Jobs() []Job {
	var out []Job
	s.f.View(func(d *storeFile) {
		out = make([]Job, len(d.Jobs))
		for i, j := range d.Jobs {
			out[len(d.Jobs)-1-i] = cloneValue(j)
		}
	})
	return out
}

// Job returns a deep copy of one job by ID.
func (s *Store) Job(id string) (Job, error) {
	var out Job
	var found bool
	s.f.View(func(d *storeFile) {
		for _, j := range d.Jobs {
			if j.ID == id {
				out = cloneValue(j)
				found = true
				return
			}
		}
	})
	if !found {
		return Job{}, ErrNotFound
	}
	return out, nil
}

// AddJob persists a new job.
func (s *Store) AddJob(job Job) error {
	return s.f.Update(func(d *storeFile) error {
		for _, j := range d.Jobs {
			if j.ID == job.ID {
				return ErrIDTaken
			}
		}
		d.Jobs = append(d.Jobs, cloneValue(job))
		return nil
	})
}

// UpdateJob mutates an existing job atomically.
func (s *Store) UpdateJob(id string, fn func(*Job) error) (Job, error) {
	var updated Job
	err := s.f.Update(func(d *storeFile) error {
		for i := range d.Jobs {
			if d.Jobs[i].ID == id {
				j := cloneValue(d.Jobs[i])
				if err := fn(&j); err != nil {
					return err
				}
				d.Jobs[i] = j
				updated = cloneValue(j)
				return nil
			}
		}
		return ErrNotFound
	})
	return updated, err
}

// DeleteJob removes a job record by ID.
func (s *Store) DeleteJob(id string) error {
	return s.f.Update(func(d *storeFile) error {
		for i := range d.Jobs {
			if d.Jobs[i].ID == id {
				d.Jobs = append(d.Jobs[:i], d.Jobs[i+1:]...)
				return nil
			}
		}
		return ErrNotFound
	})
}

// Calibrations returns all saved calibration records, newest first.
func (s *Store) Calibrations() []CalibrationRecord {
	var out []CalibrationRecord
	s.f.View(func(d *storeFile) {
		out = make([]CalibrationRecord, len(d.Calibrations))
		for i, c := range d.Calibrations {
			out[len(d.Calibrations)-1-i] = cloneValue(c)
		}
	})
	return out
}

// Calibration returns one saved calibration record by ID.
func (s *Store) Calibration(id string) (CalibrationRecord, error) {
	var out CalibrationRecord
	var found bool
	s.f.View(func(d *storeFile) {
		for _, c := range d.Calibrations {
			if c.ID == id {
				out = cloneValue(c)
				found = true
				return
			}
		}
	})
	if !found {
		return CalibrationRecord{}, ErrNotFound
	}
	return out, nil
}

// UpsertCalibration inserts or replaces a calibration record by ID.
func (s *Store) UpsertCalibration(rec CalibrationRecord) error {
	return s.f.Update(func(d *storeFile) error {
		for i := range d.Calibrations {
			if d.Calibrations[i].ID == rec.ID {
				d.Calibrations[i] = cloneValue(rec)
				return nil
			}
		}
		d.Calibrations = append(d.Calibrations, cloneValue(rec))
		return nil
	})
}

// DeleteCalibration removes a calibration record by ID.
func (s *Store) DeleteCalibration(id string) error {
	return s.f.Update(func(d *storeFile) error {
		for i := range d.Calibrations {
			if d.Calibrations[i].ID == id {
				d.Calibrations = append(d.Calibrations[:i], d.Calibrations[i+1:]...)
				return nil
			}
		}
		return ErrNotFound
	})
}

// Corpora returns all custom/blended persisted corpora.
func (s *Store) Corpora() []CorpusEntry {
	var out []CorpusEntry
	s.f.View(func(d *storeFile) {
		out = make([]CorpusEntry, len(d.Corpora))
		for i, c := range d.Corpora {
			out[len(d.Corpora)-1-i] = cloneValue(c)
		}
	})
	return out
}

// Corpus returns one persisted corpus by ID.
func (s *Store) Corpus(id string) (CorpusEntry, error) {
	var out CorpusEntry
	var found bool
	s.f.View(func(d *storeFile) {
		for _, c := range d.Corpora {
			if c.ID == id {
				out = cloneValue(c)
				found = true
				return
			}
		}
	})
	if !found {
		return CorpusEntry{}, ErrNotFound
	}
	return out, nil
}

// AddCorpus saves a new custom or blended corpus record.
func (s *Store) AddCorpus(entry CorpusEntry) error {
	return s.f.Update(func(d *storeFile) error {
		for _, c := range d.Corpora {
			if c.ID == entry.ID {
				return ErrIDTaken
			}
		}
		d.Corpora = append(d.Corpora, cloneValue(entry))
		return nil
	})
}

// DeleteCorpus removes a corpus record by ID.
func (s *Store) DeleteCorpus(id string) error {
	return s.f.Update(func(d *storeFile) error {
		for i := range d.Corpora {
			if d.Corpora[i].ID == id {
				d.Corpora = append(d.Corpora[:i], d.Corpora[i+1:]...)
				return nil
			}
		}
		return ErrNotFound
	})
}
