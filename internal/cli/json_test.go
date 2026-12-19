package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
	"essai/internal/results"
)

func TestJSONUsesSavedRecordsInCampaignOrder(t *testing.T) {
	// The log is in completion order. An interrupted run can have gaps.
	first := `{"scenario":"z","attempt":1,"status":"pass","response":"` + strings.Repeat("é", 40000) + `"}`
	third := `{"scenario":"z","attempt":3,"status":"error","interrupted":true}`
	last := `{"scenario":"a","attempt":1,"status":"pass","extra":"preserve me"}`
	reader, err := results.OpenFS(fstest.MapFS{
		"metadata.json": {Data: []byte(`{"version":1,"status":"interrupted","scenarios":{"a":"x","z":"y"},"repeat":3,"planned_attempts":6}`)},
		"results.jsonl": {Data: []byte(third + "\n" + first + "\n" + last + "\n")},
	})
	require.NoError(t, err)
	summary := eval.Summary{Runs: 3, Scenarios: []eval.ScenarioSummary{{Name: "z"}, {Name: "a"}}}
	run := &results.Run{Reader: reader, Summary: summary}
	var out bytes.Buffer

	err = writeJSON(t.Context(), &out, run)

	require.NoError(t, err)
	var report struct {
		Results []json.RawMessage `json:"results"`
		Summary eval.Summary      `json:"summary"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	assert.Equal(t, []json.RawMessage{json.RawMessage(first), json.RawMessage(third), json.RawMessage(last)}, report.Results)
	assert.Equal(t, summary, report.Summary)
}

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

func TestJSONRejectsDamagedLogBeforeWriting(t *testing.T) {
	reader, err := results.OpenFS(fstest.MapFS{
		"metadata.json": {Data: []byte(`{"version":1,"status":"interrupted","scenarios":{"a":"x"},"repeat":2,"planned_attempts":2}`)},
		"results.jsonl": {Data: []byte(`{"scenario":"a","attempt":1,"status":"pass"}` + "\n{")},
	})
	require.NoError(t, err)
	summary := eval.Summary{Scenarios: []eval.ScenarioSummary{{Name: "a"}}}
	run := &results.Run{Reader: reader, Summary: summary}
	var out bytes.Buffer

	err = writeJSON(t.Context(), &out, run)

	require.ErrorContains(t, err, "truncated result at line 2")
	assert.Empty(t, out.String())
}

func TestJSONWriteError(t *testing.T) {
	reader, err := results.OpenFS(fstest.MapFS{
		"metadata.json": {Data: []byte(`{"version":1,"status":"completed","scenarios":{"a":"x"},"repeat":1,"planned_attempts":1}`)},
		"results.jsonl": {Data: []byte(`{"scenario":"a","attempt":1,"status":"pass"}` + "\n")},
	})
	require.NoError(t, err)
	summary := eval.Summary{Scenarios: []eval.ScenarioSummary{{Name: "a"}}}
	run := &results.Run{Reader: reader, Summary: summary}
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
