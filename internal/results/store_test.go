package results

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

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
			previous, err := Open(s.Dir)
			require.NoError(t, err)

			next, err := Create(t.Context(), c, previous)

			require.NoError(t, err)
			assert.Equal(t, s.Dir, next.meta.Parent)
			require.NoError(t, next.Finish(eval.Summary{}))

			path := filepath.Join(filepath.Dir(c.Path), file)
			original, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, append(original, []byte("\n# changed")...), 0o600))

			changed, err := eval.Load(c.Path)
			require.NoError(t, err)

			_, err = Create(t.Context(), changed, previous)

			require.ErrorContains(t, err, "changed")
			runs, err := os.ReadDir(c.Results)
			require.NoError(t, err)
			assert.Len(t, runs, 2)
		})
	}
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

func TestCreateFromSnapshot(t *testing.T) {
	c := testCampaign(t)
	original, err := Create(t.Context(), c, nil)
	require.NoError(t, err)
	require.NoError(t, original.Finish(eval.Summary{}))
	data, err := os.ReadFile(filepath.Join(original.Dir, "metadata.json"))
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(original.Dir))
	previous, err := OpenFS(fstest.MapFS{"metadata.json": {Data: data}})
	require.NoError(t, err)

	next, err := Create(t.Context(), c, previous)

	require.NoError(t, err)
	require.NoError(t, next.Finish(eval.Summary{}))
	assert.Equal(t, original.Metadata().ID, next.Metadata().Parent)
}
