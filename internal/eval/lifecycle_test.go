package eval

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

func TestLifecyclePerAttempt(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "case.yaml", `input: '{workspace}'
args: ['{name}']
expect:
  equals: '{workspace}'
  checks:
    finished: [sh, -c, 'test -f ran && touch checked']`)
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
repeat: 2
setup:
  - [sh, -c, 'echo "$1" > id', setup, '{name}']
  - [test, -f, '{workspace}/id']
run:
  command: [sh, -c, 'test "$(cat id)" = "$1" && test "$1" != "$2" && touch ran && cat', run, '{name}', '{args}']
teardown:
  - [test, -f, checked]
  - [sh, -c, 'echo "$1 $2" >> "$3"', cleanup, '{name}', '{workspace}', '{config_dir}/log']`))
	require.NoError(t, err)

	report := c.Run(t.Context(), nil)

	require.Equal(t, 2, report.Summary.Passed, "%+v", report.Results)
	data, err := os.ReadFile(filepath.Join(dir, "log"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, lines, 2)
	var firstName, firstDir string
	for _, line := range lines {
		name, workspace, ok := strings.Cut(line, " ")
		require.True(t, ok)
		assert.True(t, strings.HasPrefix(name, "essai-"))
		assert.NotEqual(t, firstName, name)
		assert.NotEqual(t, firstDir, workspace)
		assert.NoDirExists(t, workspace)
		firstName, firstDir = name, workspace
	}
}

func TestSetupFailureStillRunsTeardown(t *testing.T) {
	dir := t.TempDir()

	r := run(t, `setup:
  - [touch, partial]
  - [false]
  - [touch, '`+dir+`/skipped']
run:
  command: [touch, '`+dir+`/ran']
teardown:
  - [sh, -c, 'echo cleanup >&2; exit 3']
  - [mv, partial, '`+dir+`/cleaned']`, `input: hi
expect: {equals: hi}`)

	assert.Equal(t, StatusError, r.Status)
	assert.Contains(t, r.Error, "setup step 2")
	assert.Contains(t, r.Error, "teardown step 1")
	assert.Contains(t, r.Error, "cleanup")
	assert.NoFileExists(t, filepath.Join(dir, "skipped"))
	assert.NoFileExists(t, filepath.Join(dir, "ran"))
	assert.FileExists(t, filepath.Join(dir, "cleaned"))
}

func TestTeardownAfterTimeout(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "cleaned")

	r := run(t, `timeout: 100ms
run:
  command: [sleep, '30']
teardown:
  - [touch, '`+marker+`']`, `input: hi
expect: {equals: hi}`)

	assert.Equal(t, StatusError, r.Status)
	assert.Contains(t, r.Error, "deadline exceeded")
	assert.FileExists(t, marker)
}

func TestTeardownFailureDoesNotDiscardChecks(t *testing.T) {
	r := run(t, `run: {command: [cat]}
teardown: [[false]]`, `input: hello
expect: {equals: hello}`)

	assert.Equal(t, StatusError, r.Status)
	assert.Contains(t, r.Error, "teardown step 1")
	require.Len(t, r.Checks, 1)
	assert.True(t, r.Checks[0].Passed)
}

func TestCancellationDuringRun(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "case.yaml", "input: hi\nexpect: {equals: hi}")
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
repeat: 2
run:
  command: [sh, -c, 'touch "$1"; sleep 30', run, '{config_dir}/started']
teardown:
  - [touch, '{config_dir}/cleaned']`))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Report, 1)

	go func() { done <- c.Run(ctx, nil) }()
	require.Eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(dir, "started"))
		return err == nil
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	report := <-done

	require.Len(t, report.Results, 1)
	assert.Contains(t, report.Results[0].Error, "context canceled")
	assert.Equal(t, 1, report.Summary.Errors)
	assert.FileExists(t, filepath.Join(dir, "cleaned"))
}
