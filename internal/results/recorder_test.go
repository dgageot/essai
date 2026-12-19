package results

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/gofrs/flock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func echo(_ context.Context, _ []string, stdin string, _ ...string) (string, error) {
	return stdin, nil
}

func TestRecorderDefersPersistenceUntilRun(t *testing.T) {
	c := testCampaign(t)

	recorder := New(c, nil)

	assert.NoDirExists(t, c.Results)

	var dir string
	run, err := recorder.Run(t.Context(), Options{
		Exec:  echo,
		OnDir: func(path string) { dir = path },
	})

	require.NoError(t, err)
	assert.Equal(t, run.Dir, dir)
	assert.True(t, run.Summary.Complete)
	assert.Equal(t, 1, run.Summary.Passed)
	assert.Equal(t, StatusCompleted, run.Metadata().Status)
}

func TestRecorderFinalizesAfterOutputFailure(t *testing.T) {
	c := testCampaign(t)
	failure := errors.New("output closed")
	var dir string
	opts := Options{
		Exec:  echo,
		OnDir: func(path string) { dir = path },
		OnEvent: func(e eval.Event) error {
			if e.Result == nil {
				return nil
			}

			data, err := os.ReadFile(filepath.Join(dir, "results.jsonl"))
			require.NoError(t, err)
			assert.Contains(t, string(data), `"scenario":"case"`)
			return failure
		},
	}

	run, err := New(c, nil).Run(t.Context(), opts)

	require.ErrorIs(t, err, failure)
	require.NotNil(t, run)
	assert.False(t, run.Summary.Complete)
	assert.Equal(t, 1, run.Summary.Runs)

	lock := flock.New(filepath.Join(dir, ".lock"))
	acquired, err := lock.TryLock()

	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, lock.Close())

	saved, err := Open(dir)

	require.NoError(t, err)
	assert.Equal(t, StatusInterrupted, saved.Metadata().Status)
	want, err := json.Marshal(run.Summary)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(data))
}

func TestRefuseIncompatibleResume(t *testing.T) {
	for _, file := range []string{"campaign.yaml", "case.yaml", "fixture/data"} {
		t.Run(file, func(t *testing.T) {
			c := testCampaign(t)
			s, err := New(c, nil).Run(t.Context(), Options{Exec: echo})
			require.NoError(t, err)
			previous, err := Open(s.Dir)
			require.NoError(t, err)

			next, err := New(c, previous).Run(t.Context(), Options{Exec: echo})

			require.NoError(t, err)
			assert.Equal(t, s.Dir, next.Metadata().Parent)
			assert.Equal(t, 1, next.Summary.Reused)

			path := filepath.Join(filepath.Dir(c.Path), file)
			original, err := os.ReadFile(path)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, append(original, []byte("\n# changed")...), 0o600))

			changed, err := eval.Load(c.Path)
			require.NoError(t, err)

			run, err := New(changed, previous).Run(t.Context(), Options{Exec: echo})

			require.ErrorContains(t, err, "changed")
			assert.Nil(t, run)
			runs, err := os.ReadDir(c.Results)
			require.NoError(t, err)
			assert.Len(t, runs, 2)
		})
	}
}

func TestRecorderSavesLoadedYAML(t *testing.T) {
	c := testCampaign(t)
	original, err := os.ReadFile(c.Path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(c.Path, []byte("changed after loading"), 0o600))

	s, err := New(c, nil).Run(t.Context(), Options{Exec: echo})

	require.NoError(t, err)
	saved, err := os.ReadFile(filepath.Join(s.Dir, "campaign.yaml"))
	require.NoError(t, err)
	assert.Equal(t, original, saved)
}

func TestRecorderFromSnapshot(t *testing.T) {
	c := testCampaign(t)
	original, err := New(c, nil).Run(t.Context(), Options{Exec: echo})
	require.NoError(t, err)
	files := fstest.MapFS{}
	for _, name := range []string{"metadata.json", "results.jsonl"} {
		data, err := os.ReadFile(filepath.Join(original.Dir, name))
		require.NoError(t, err)
		files[name] = &fstest.MapFile{Data: data}
	}
	require.NoError(t, os.RemoveAll(original.Dir))
	previous, err := OpenFS(files)
	require.NoError(t, err)

	next, err := New(c, previous).Run(t.Context(), Options{Exec: echo})

	require.NoError(t, err)
	assert.Equal(t, original.Metadata().ID, next.Metadata().Parent)
	assert.Equal(t, 1, next.Summary.Reused)
}

func TestRecorderStopsOnReplayFailure(t *testing.T) {
	c := testCampaign(t)
	original, err := New(c, nil).Run(t.Context(), Options{Exec: echo})
	require.NoError(t, err)
	failure := errors.New("output closed during replay")
	var events []eval.Event
	opts := Options{Exec: echo, OnEvent: func(e eval.Event) error {
		events = append(events, e)
		return failure
	}}

	run, err := New(c, original.Reader).Run(t.Context(), opts)

	require.ErrorIs(t, err, failure)
	require.NotNil(t, run)
	require.Len(t, events, 1)
	assert.True(t, events[0].Reused)
	assert.Equal(t, eval.PhaseDone, events[0].Phase)
	assert.Equal(t, 1, run.Summary.Reused)
	assert.False(t, run.Summary.Complete)
	assert.Equal(t, StatusInterrupted, run.Metadata().Status)

	var saved []eval.Result
	err = run.Visit(t.Context(), func(r eval.Result) error {
		saved = append(saved, r)
		return nil
	})

	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, events[0].Key, saved[0].Key())
}
