package results

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func TestHistoryFS(t *testing.T) {
	files := fstest.MapFS{
		"old/metadata.json": file(`{"id":"old","started_at":"2025-04-01T09:00:00Z","status":"completed"}`),
		"old/summary.json":  file(`{"passed":2,"failed":1,"errors":3}`),
		"new/metadata.json": file(`{"id":"new","started_at":"2025-04-02T09:00:00Z","status":"running"}`),
		"unrelated/file":    file("ignored"),
	}

	runs, err := HistoryFS(files)

	require.NoError(t, err)
	require.Len(t, runs, 2)
	assert.Equal(t, "new", runs[0].ID)
	assert.Equal(t, StatusRunning, runs[0].Status)
	assert.Nil(t, runs[0].Counts)
	assert.Equal(t, "old", runs[1].ID)
	assert.Equal(t, StatusCompleted, runs[1].Status)
	assert.Equal(t, &Counts{Passed: 2, Failed: 1, Errors: 3}, runs[1].Counts)
}

func TestHistoryFSRejectsMismatchedID(t *testing.T) {
	files := fstest.MapFS{"one/metadata.json": file(`{"id":"two"}`)}

	_, err := HistoryFS(files)

	require.ErrorContains(t, err, "unexpected run ID in one")
}

func TestOpenRefRestoresCampaignOverrides(t *testing.T) {
	original := testCampaign(t)
	overrides := eval.Overrides{Cases: []string{"case"}, Repeat: 2, Concurrency: 3, Output: eval.OutputJSON}
	c, err := eval.LoadWithOverrides(original.Path, overrides)
	require.NoError(t, err)
	run, err := New(c, nil).Run(t.Context(), Options{Exec: echo})
	require.NoError(t, err)

	for _, ref := range []string{run.Dir, run.Metadata().ID, "latest"} {
		previous, err := OpenRef(c.Results, ref)

		require.NoError(t, err)
		assert.Equal(t, run.Dir, previous.Dir)

		restored, err := previous.LoadCampaign()

		require.NoError(t, err)
		assert.Equal(t, overrides, restored.Overrides)
		assert.Equal(t, 2, restored.PlannedAttempts())
		assert.Equal(t, 3, restored.Concurrency)
		assert.Equal(t, eval.OutputJSON, restored.Output)
	}
}
