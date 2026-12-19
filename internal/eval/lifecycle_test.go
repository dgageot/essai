package eval

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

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
	synctest.Test(t, func(t *testing.T) {
		c := campaignForTest(t, `timeout: 100ms
run: {command: [wait]}
teardown: [[cleanup]]`, "case")
		cleaned := false
		exec := func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
			if command[0] == "cleanup" {
				cleaned = ctx.Err() == nil
				return "", ctx.Err()
			}
			return fakeExec(ctx, command, stdin, env...)
		}

		report, err := c.Execute(t.Context(), Options{Exec: exec, Collect: true})

		require.NoError(t, err)
		require.Len(t, report.Results, 1)
		r := report.Results[0]
		assert.Equal(t, StatusError, r.Status)
		assert.Contains(t, r.Error, "deadline exceeded")
		assert.Equal(t, int64(100), r.Timings[PhaseRun])
		assert.True(t, cleaned)
	})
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
	synctest.Test(t, func(t *testing.T) {
		c := campaignForTest(t, `repeat: 2
run: {command: [wait]}
teardown: [[cleanup]]`, "case")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var commands []string
		exec := func(ctx context.Context, command []string, stdin string, env ...string) (string, error) {
			commands = append(commands, command[0])
			if command[0] == "cleanup" {
				return "", ctx.Err()
			}
			return fakeExec(ctx, command, stdin, env...)
		}
		var report Report
		var err error

		go func() { report, err = c.Execute(ctx, Options{Exec: exec, Collect: true}) }()
		synctest.Wait()

		require.Equal(t, []string{"wait"}, commands)

		cancel()
		synctest.Wait()

		require.ErrorIs(t, err, context.Canceled)
		require.Len(t, report.Results, 1)
		assert.Contains(t, report.Results[0].Error, "context canceled")
		assert.Equal(t, 1, report.Summary.Errors)
		assert.Equal(t, []string{"wait", "cleanup"}, commands)
	})
}
