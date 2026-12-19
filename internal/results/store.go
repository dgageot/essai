// Package results persists completed attempts independently of terminal output.
package results

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"essai/internal/eval"
)

const version = 1

type store struct {
	Reader

	log     *os.File
	lock    *flock.Flock
	records []record
}

// record locates the JSON of one saved attempt in results.jsonl.
type record struct {
	eval.Key

	offset, size int64
}

// Check recovery against the fingerprints we will save before creating files.
func createStore(ctx context.Context, c *eval.Campaign, previous *Reader) (*store, error) {
	fingerprint, scenarios, err := fingerprints(ctx, c)
	if err != nil {
		return nil, err
	}

	var parent string
	if previous != nil {
		m := previous.meta
		if fingerprint != m.Fingerprint || c.Repeat != m.Repeat || c.Concurrency != m.Concurrency {
			return nil, errors.New("campaign, scenarios or fixtures changed since the original run")
		}

		parent = previous.reference()
	}

	if err := os.MkdirAll(c.Results, 0o700); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	name := strings.TrimSuffix(filepath.Base(c.Path), filepath.Ext(c.Path))
	dir, err := os.MkdirTemp(c.Results, now.Format("20060102T150405Z-")+name+"-")
	if err != nil {
		return nil, err
	}

	meta := Metadata{
		Version: version, Overrides: c.Overrides, ID: filepath.Base(dir), Parent: parent, Campaign: c.Path,
		Fingerprint: fingerprint, Scenarios: scenarios, Started: now, Status: StatusRunning,
		Planned: c.PlannedAttempts(), Repeat: c.Repeat, Concurrency: c.Concurrency,
	}

	if info, ok := debug.ReadBuildInfo(); ok {
		meta.EssaiVersion = info.Main.Version

		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				meta.Revision = setting.Value
			}
		}
	}

	s := &store{Dir: dir, fsys: os.DirFS(dir), meta: meta, lock: flock.New(filepath.Join(dir, ".lock"))}
	if err := s.writeCampaign(c.Source()); err != nil {
		return nil, errors.Join(err, s.close(), os.RemoveAll(dir))
	}

	return s, nil
}

func (s *store) writeCampaign(data []byte) error {
	if err := s.lock.Lock(); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(s.Dir, "campaign.yaml"), data, 0o600); err != nil {
		return err
	}

	var err error
	s.log, err = os.OpenFile(filepath.Join(s.Dir, "results.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	return writeJSON(s.Dir, "metadata.json", s.meta)
}

func (s *store) close() error {
	var err error
	if s.log != nil {
		err = s.log.Close()
	}

	return errors.Join(err, s.lock.Close())
}

// append writes a single recoverable record. Only the coordinator calls it.
// It notes the position of the record once the record is safely on disk. A
// failed write can leave a partial line, which the report must never reach.
func (s *store) append(r eval.Result) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}

	offset, err := s.log.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}

	if _, err := s.log.Write(append(data, '\n')); err != nil {
		return err
	}

	if err := s.log.Sync(); err != nil {
		return err
	}

	s.records = append(s.records, record{r.Key(), offset, int64(len(data))})
	return nil
}

func (s *store) finish(summary eval.Summary) error {
	s.meta.Finished = new(time.Now().UTC())
	s.meta.Status = StatusInterrupted

	if summary.Complete {
		s.meta.Status = StatusCompleted
	}

	return errors.Join(writeJSON(s.Dir, "summary.json", summary), writeJSON(s.Dir, "metadata.json", s.meta))
}

func writeJSON(dir, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o600); err != nil {
		return err
	}

	return os.Rename(path+".tmp", path)
}
