package workspace

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFreshDirectory(t *testing.T) {
	var previous string

	for range 2 {
		err := With(t.Context(), nil, func(w Workspace) error {
			assert.NotEqual(t, previous, w.Dir)
			previous = w.Dir

			// Commands run in the directory, which starts empty.
			out, err := w.Exec(t.Context(), []string{"sh", "-c", "pwd -P && ls -A"}, "")

			require.NoError(t, err)
			dir, err := filepath.EvalSymlinks(w.Dir)
			require.NoError(t, err)
			assert.Equal(t, dir+"\n", out)
			return nil
		})

		require.NoError(t, err)
		assert.NoDirExists(t, previous)
	}
}

func TestTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()

	_, err := NewLocal(t.TempDir())(ctx, []string{"sh", "-c", "sleep 30; echo done"}, "")

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 2*time.Second)
}

func TestStdoutLimit(t *testing.T) {
	run := NewLocal(t.TempDir())

	out, err := run(t.Context(), []string{"head", "-c", strconv.Itoa(maxStdout), "/dev/zero"}, "")

	require.NoError(t, err)
	assert.Len(t, out, maxStdout)

	_, err = run(t.Context(), []string{"head", "-c", strconv.Itoa(maxStdout + 1), "/dev/zero"}, "")

	require.ErrorContains(t, err, "stdout exceeded")
}

func TestStderrIsTruncated(t *testing.T) {
	script := "head -c 10000 /dev/zero | tr '\\0' z >&2; exit 3"

	_, err := NewLocal(t.TempDir())(t.Context(), []string{"sh", "-c", script}, "")

	require.ErrorContains(t, err, "exit status 3")
	assert.Equal(t, maxStderr, strings.Count(err.Error(), "z"))
}
