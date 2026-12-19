package results

import (
	"io/fs"
	"time"

	"essai/internal/eval"
	"essai/internal/workspace"
)

// Reader reads a single saved run without accessing the original campaign.
type Reader struct {
	Dir  string // Host directory for disk runs; empty for OpenFS.
	fsys fs.FS
	meta Metadata
}

// Recorder runs a campaign and saves its results, optionally reusing a previous run.
type Recorder struct {
	campaign *eval.Campaign
	previous *Reader
}

// Options controls one recording. Callbacks run serially on the coordinator.
type Options struct {
	Retry   bool                   // Rerun execution errors instead of reusing them.
	Live    bool                   // Request periodic refresh events.
	Exec    workspace.Exec         // Override local command execution.
	OnDir   func(string)           // Called once the new run directory is ready.
	OnEvent func(eval.Event) error // Results are saved before delivery.
}

// Run provides the saved attempts and the summary, even after interruption.
type Run struct {
	*Reader

	Summary eval.Summary
	records []record // The attempts that this run saved, in completion order.
}

// Status is the persisted state of a run, independent of its check results.
type Status string

const (
	StatusRunning     Status = "running"
	StatusCompleted   Status = "completed"
	StatusInterrupted Status = "interrupted"
)

// Metadata records the plan, inputs and execution state of a saved run.
type Metadata struct {
	Version      int               `json:"version"`
	Overrides    eval.Overrides    `json:"overrides,omitzero"`
	ID           string            `json:"id"`
	Parent       string            `json:"parent,omitempty"`
	Campaign     string            `json:"campaign"`
	Fingerprint  string            `json:"fingerprint"`
	Scenarios    map[string]string `json:"scenarios"`
	Started      time.Time         `json:"started_at"`
	Finished     *time.Time        `json:"finished_at,omitempty"`
	Planned      int               `json:"planned_attempts"`
	Repeat       int               `json:"repeat"`
	Concurrency  int               `json:"concurrency"`
	Status       Status            `json:"status"`
	EssaiVersion string            `json:"essai_version,omitempty"`
	Revision     string            `json:"revision,omitempty"`
}

// Entry keeps history independent of the size of individual evidence logs.
type Entry struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started_at"`
	Campaign string    `json:"campaign"`
	Status   Status    `json:"status"`
	Counts   *Counts   `json:"-"`
}

// Counts holds the outcome totals shown in the run history.
type Counts struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
}

// Comparison covers only matched scenarios, but records why others were skipped.
type Comparison struct {
	Baseline, Candidate                     string
	Matched, Improved, Regressed, Unchanged int
	Details                                 []string
	Metrics                                 [][4]string
	Delta                                   float64 // Candidate minus baseline pass rate, as a fraction.
	PValue                                  float64
}
