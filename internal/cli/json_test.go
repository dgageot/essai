package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
	"essai/internal/results"
)

func TestJSONWithoutAttempts(t *testing.T) {
	reader, err := results.OpenFS(fstest.MapFS{
		"metadata.json": {Data: []byte(`{"version":1,"status":"interrupted","scenarios":{"a":"x"},"repeat":1,"planned_attempts":1}`)},
		"results.jsonl": {},
	})
	require.NoError(t, err)
	run := &results.Run{Reader: reader, Summary: eval.Summary{NotStarted: 1}}
	var out bytes.Buffer

	err = writeJSON(t.Context(), &out, run)

	require.NoError(t, err)
	var report eval.Report
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	assert.Equal(t, []eval.Result{}, report.Results)
	assert.Equal(t, 1, report.Summary.NotStarted)
}

func TestJSONWriteError(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "campaign.yaml"), []byte("scenarios: [case.yaml]\nresults: runs\nrun: {command: [cat]}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "case.yaml"), []byte("input: hi\nexpect: {equals: hi}\n"), 0o600))
	c, err := eval.Load(filepath.Join(dir, "campaign.yaml"))
	require.NoError(t, err)
	echo := func(_ context.Context, _ []string, stdin string, _ ...string) (string, error) { return stdin, nil }
	run, err := results.New(c, nil).Run(t.Context(), results.Options{Exec: echo})
	require.NoError(t, err)
	writer := &limitedWriter{remaining: len(`{"results":[`)}

	err = writeJSON(t.Context(), writer, run)

	require.ErrorIs(t, err, io.ErrShortWrite)
}

type limitedWriter struct{ remaining int }

func (w *limitedWriter) Write(data []byte) (int, error) {
	n := min(w.remaining, len(data))
	w.remaining -= n
	if n < len(data) {
		return n, io.ErrShortWrite
	}

	return n, nil
}
