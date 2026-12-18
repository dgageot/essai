package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceCopy(t *testing.T) {
	fixture := t.TempDir()
	path := filepath.Join(fixture, "original")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0o600))
	var prev string
	for range 2 {
		err := With(t.Context(), fixture, func(w Workspace) error {
			out, err := w.Exec(t.Context(), []string{"sh", "-c", `test "$(cat original)" = hello && rm original && pwd`}, "")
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
