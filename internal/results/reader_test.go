package results

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func file(data string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(data)}
}

func TestOpenFSRejectsInvalidMetadata(t *testing.T) {
	for _, tc := range []struct{ name, metadata, detail string }{
		{"unknown version", `{"version":2}`, "unsupported results version"},
		{"no scenarios", `{"version":1,"repeat":1}`, "invalid saved campaign plan"},
		{"no repeats", `{"version":1,"scenarios":{"case":"abc"}}`, "invalid saved campaign plan"},
		{"wrong count", `{"version":1,"scenarios":{"case":"abc"},"repeat":1,"planned_attempts":2}`, "invalid saved campaign plan"},
		{"running", `{"version":1,"scenarios":{"case":"abc"},"repeat":1,"planned_attempts":1,"status":"running"}`, "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{"metadata.json": file(tc.metadata)}

			_, err := OpenFS(files)

			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestReaderMissingFiles(t *testing.T) {
	files := fstest.MapFS{
		"metadata.json": file(`{"version":1,"id":"first","status":"completed","scenarios":{"case":"abc"},"repeat":1,"planned_attempts":1}`),
	}

	run, err := OpenFS(files)

	require.NoError(t, err)
	assert.Equal(t, "first", run.Metadata().ID)

	_, err = run.Summary()

	require.ErrorIs(t, err, fs.ErrNotExist)

	err = run.Visit(t.Context(), func(eval.Result) error { return nil })

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestRejectDamagedLogs(t *testing.T) {
	const valid = `{"scenario":"case","attempt":1,"status":"pass"}` + "\n"
	for _, tc := range []struct{ name, log, detail string }{
		{"malformed", valid + "not JSON\n", "result line 2"},
		{"truncated", valid + "{", "truncated result at line 2"},
		{"unknown", `{"scenario":"unknown","attempt":1,"status":"pass"}` + "\n", "invalid attempt"},
		{"duplicate", valid + valid, "duplicate attempt"},
		{"incomplete", "", "incomplete results log"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{
				"metadata.json": file(`{"version":1,"status":"completed","scenarios":{"case":"abc"},"repeat":1,"planned_attempts":1}`),
				"results.jsonl": file(tc.log),
			}
			run, err := OpenFS(files)
			require.NoError(t, err)

			err = run.Replay(t.Context(), false, func(eval.Result) error { return nil })

			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestReplayInterruptedRun(t *testing.T) {
	files := fstest.MapFS{
		"metadata.json": file(`{"version":1,"status":"interrupted","scenarios":{"case":"abc"},"repeat":5,"planned_attempts":5}`),
		"results.jsonl": file(`{"scenario":"case","attempt":1,"status":"pass"}
{"scenario":"case","attempt":2,"status":"fail"}
{"scenario":"case","attempt":3,"status":"error"}
{"scenario":"case","attempt":4,"status":"error","interrupted":true}
`),
	}
	run, err := OpenFS(files)
	require.NoError(t, err)
	var attempts []int
	collect := func(r eval.Result) error {
		attempts = append(attempts, r.Attempt)
		return nil
	}

	err = run.Replay(t.Context(), false, collect)

	require.NoError(t, err)
	assert.Equal(t, []int{1, 2, 3}, attempts)

	attempts = nil

	err = run.Replay(t.Context(), true, collect)

	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, attempts)
}
