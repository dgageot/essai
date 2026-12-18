package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSandboxLifecycle(t *testing.T) {
	log := filepath.Join(t.TempDir(), "removed")
	box := Config{
		Create: []string{"sh", "-c", `printf '%s' "$1" > id`, "create", "{name}"},
		Exec:   []string{"sh", "-c", `test "$(cat id)" = "$1" && shift && exec "$@"`, "exec", "{name}"},
		Remove: []string{"sh", "-c", `test "$(cat id)" = "$1" && printf '%s' "$2" > "$3"`, "remove", "{name}", "{workspace}", log},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := box.Run(ctx, "", func(run Exec) error {
		out, err := run(ctx, []string{"cat"}, "multi\nline")
		require.NoError(t, err)
		assert.Equal(t, "multi\nline", out)
		cancel()
		return ctx.Err()
	})
	require.ErrorIs(t, err, context.Canceled)
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Contains(t, string(data), "essai-")
	assert.NoDirExists(t, string(data))
}

func TestFailedStartAndCleanup(t *testing.T) {
	box := Config{Create: []string{"false", "{name}"}, Exec: []string{"env"}, Remove: []string{"sh", "-c", "echo cleanup >&2; exit 3", "{name}"}}
	err := box.Run(t.Context(), "", func(Exec) error { return errors.New("unexpected call") })
	require.ErrorContains(t, err, "create essai-")
	assert.ErrorContains(t, err, "remove essai-")
	assert.ErrorContains(t, err, "cleanup")
}

func TestWorkspaceCopy(t *testing.T) {
	fixture := t.TempDir()
	path := filepath.Join(fixture, "original")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0o600))
	var prev string
	for range 2 {
		err := (Config{}).Run(t.Context(), fixture, func(run Exec) error {
			out, err := run(t.Context(), []string{"sh", "-c", `test "$(cat original)" = hello && rm original && pwd`}, "")
			if err != nil {
				return err
			}
			dir := strings.TrimSpace(out)
			assert.NotEqual(t, prev, dir)
			prev = dir
			return nil
		})
		require.NoError(t, err)
		assert.NoDirExists(t, prev)
		assert.FileExists(t, path)
	}
}

func TestTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Local(t.TempDir())(ctx, []string{"sh", "-c", "sleep 30; echo done"}, "")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestFailedCreateDoesNotRemoveExistingResource(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "removed")
	box := Config{Create: []string{"false"}, Exec: []string{"env"}, Remove: []string{"touch", marker}}
	err := box.Run(t.Context(), "", func(Exec) error { return errors.New("unexpected call") })
	require.ErrorContains(t, err, "create essai-")
	assert.NoFileExists(t, marker)
}
