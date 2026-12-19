package results

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func testCampaign(t *testing.T) *eval.Campaign {
	t.Helper()
	return loadCampaign(t, map[string]string{
		"campaign.yaml": "scenarios: [case.yaml]\nresults: runs\nrun: {command: [cat]}\n",
		"case.yaml":     "fixture: fixture\ninput: hi\nexpect: {equals: hi}\n",
		"fixture/data":  "hello",
	})
}

func loadCampaign(t *testing.T, files map[string]string) *eval.Campaign {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
	}
	c, err := eval.Load(filepath.Join(dir, "campaign.yaml"))
	require.NoError(t, err)
	return c
}

func TestLiveRunAndCrashRecovery(t *testing.T) {
	c := testCampaign(t)
	s, err := createStore(t.Context(), c, nil)
	require.NoError(t, err)

	_, err = Open(s.Dir)

	require.ErrorContains(t, err, "still running")

	require.NoError(t, s.append(eval.Result{Scenario: "case", Attempt: 1, Status: eval.StatusPass}))
	_, err = s.log.WriteString(`{"scenario":`)
	require.NoError(t, err)
	require.NoError(t, s.close()) // no final metadata: simulate a crash during a write

	old, err := Open(s.Dir)
	require.NoError(t, err)
	var got []eval.Result

	err = old.Replay(t.Context(), false, func(r eval.Result) error { got = append(got, r); return nil })

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "case", got[0].Scenario)
}

func TestFailedAppendIsNotRecorded(t *testing.T) {
	c := testCampaign(t)
	s, err := createStore(t.Context(), c, nil)
	require.NoError(t, err)
	require.NoError(t, s.append(eval.Result{Scenario: "case", Attempt: 1, Status: eval.StatusPass}))
	require.NoError(t, s.log.Close())
	s.log, err = os.Open(filepath.Join(s.Dir, "results.jsonl")) // read-only: the next write fails
	require.NoError(t, err)

	err = s.append(eval.Result{Scenario: "case", Attempt: 2, Status: eval.StatusPass})

	require.Error(t, err)
	require.Len(t, s.records, 1)
	assert.Equal(t, eval.Key{Scenario: "case", Attempt: 1}, s.records[0].Key)
	require.NoError(t, s.close())
}
