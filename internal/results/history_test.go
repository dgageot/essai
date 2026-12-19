package results

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
	assert.Nil(t, runs[0].Counts)
	assert.Equal(t, "old", runs[1].ID)
	assert.Equal(t, &Counts{Passed: 2, Failed: 1, Errors: 3}, runs[1].Counts)
}

func TestHistoryFSRejectsMismatchedID(t *testing.T) {
	files := fstest.MapFS{"one/metadata.json": file(`{"id":"two"}`)}

	_, err := HistoryFS(files)

	require.ErrorContains(t, err, "unexpected run ID in one")
}
