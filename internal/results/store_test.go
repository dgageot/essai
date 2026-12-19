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
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "fixture"), 0o700))
	for name, data := range map[string]string{
		"campaign.yaml": "scenarios: [case.yaml]\nresults: runs\nrun: {command: [cat]}\n",
		"case.yaml":     "fixture: fixture\ninput: hi\nexpect: {equals: hi}\n",
		"fixture/data":  "hello",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600))
	}
	c, err := eval.Load(filepath.Join(dir, "campaign.yaml"))
	require.NoError(t, err)
	return c
}

func TestLiveRunAndCrashRecovery(t *testing.T) {
	c := testCampaign(t)
	s, err := Create(t.Context(), c, nil)
	require.NoError(t, err)

	_, err = Open(s.Dir)

	require.ErrorContains(t, err, "still running")

	require.NoError(t, s.Append(eval.Result{Scenario: "case", Attempt: 1, Status: eval.StatusPass}))
	_, err = s.log.WriteString(`{"scenario":`)
	require.NoError(t, err)
	require.NoError(t, s.close()) // no Finish: simulate a crash during a write

	old, err := Open(s.Dir)
	require.NoError(t, err)
	var got []eval.Result

	err = old.Replay(t.Context(), false, func(r eval.Result) error { got = append(got, r); return nil })

	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "case", got[0].Scenario)
}

func TestRefuseIncompatibleResume(t *testing.T) {
	for _, file := range []string{"campaign.yaml", "case.yaml", "fixture/data"} {
		t.Run(file, func(t *testing.T) {
			c := testCampaign(t)
			s, err := Create(t.Context(), c, nil)
			require.NoError(t, err)
			require.NoError(t, s.Finish(eval.Summary{}))

			next, err := Create(t.Context(), c, s)

			require.NoError(t, err)
			assert.Equal(t, s.Dir, next.meta.Parent)
			require.NoError(t, next.Finish(eval.Summary{}))

			path := filepath.Join(filepath.Dir(c.Path), file)
			original, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, append(original, []byte("\n# changed")...), 0o600))

			changed, err := eval.Load(c.Path)
			require.NoError(t, err)

			_, err = Create(t.Context(), changed, s)

			require.ErrorContains(t, err, "changed")
			runs, err := os.ReadDir(c.Results)
			require.NoError(t, err)
			assert.Len(t, runs, 2)
		})
	}
}

func TestRejectDamagedLogs(t *testing.T) {
	for _, tc := range []struct{ name, extra, detail string }{
		{"malformed", "not JSON\n", "result line"},
		{"truncated", "{", "truncated"},
		{"unknown", `{"scenario":"unknown","attempt":1,"status":"pass"}` + "\n", "invalid attempt"},
		{"duplicate", `{"scenario":"case","attempt":1,"status":"pass"}` + "\n", "duplicate attempt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testCampaign(t)
			s, err := Create(t.Context(), c, nil)
			require.NoError(t, err)
			require.NoError(t, s.Append(eval.Result{Scenario: "case", Attempt: 1, Status: eval.StatusPass}))
			_, err = s.log.WriteString(tc.extra)
			require.NoError(t, err)
			require.NoError(t, s.Finish(eval.Summary{Complete: true}))

			err = s.Replay(t.Context(), false, func(eval.Result) error { return nil })

			require.ErrorContains(t, err, tc.detail)
		})
	}
}

func TestCompareSkipsChangedAndInconclusive(t *testing.T) {
	c := testCampaign(t)
	dir := filepath.Dir(c.Path)
	for _, name := range []string{"other", "broken"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name+".yaml"), []byte("input: hi\nexpect: {equals: hi}"), 0o600))
	}
	require.NoError(t, os.WriteFile(c.Path, []byte("run: {command: [cat]}\nscenarios: [case.yaml, other.yaml, broken.yaml]\nresults: runs"), 0o600))
	save := func(broken bool) string {
		campaign, err := eval.Load(c.Path)
		require.NoError(t, err)
		store, err := Create(t.Context(), campaign, nil)
		require.NoError(t, err)
		summary := eval.Summary{Complete: true, Runs: 3, Planned: 3}
		for _, item := range campaign.Scenarios {
			r := eval.Result{Scenario: item.Name, Attempt: 1, Status: eval.StatusPass}
			s := eval.ScenarioSummary{Name: item.Name, Passed: 1, Runs: 1}
			if item.Name == "broken" && broken {
				r.Status = eval.StatusError
				s.Errors = 1
				s.Passed = 0
			}
			summary.Scenarios = append(summary.Scenarios, s)
			require.NoError(t, store.Append(r))
		}
		require.NoError(t, store.Finish(summary))
		return store.Dir
	}

	a := save(false)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fixture", "data"), []byte("changed"), 0o600))
	b := save(true)

	comparison, err := Compare(t.Context(), a, b)

	require.NoError(t, err)
	assert.Contains(t, comparison.Details, "case: changed definition or fixture")
	assert.Contains(t, comparison.Details, "broken: inconclusive (execution errors)")
	assert.Equal(t, 1, comparison.Matched)
	assert.Equal(t, 1, comparison.Unchanged)
}

func TestCreateSavesLoadedYAML(t *testing.T) {
	c := testCampaign(t)
	original, err := os.ReadFile(c.Path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(c.Path, []byte("changed after loading"), 0o600))

	s, err := Create(t.Context(), c, nil)

	require.NoError(t, err)
	require.NoError(t, s.Finish(eval.Summary{}))
	saved, err := os.ReadFile(filepath.Join(s.Dir, "campaign.yaml"))
	require.NoError(t, err)
	assert.Equal(t, original, saved)
}
