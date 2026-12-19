package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func TestScopedEnvironments(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("ESSAI_ROLE", "parent")
	// Only a local stand-in for 1Password is on PATH. It verifies argv and
	// receives the references, not a secret, in the judge's environment.
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin:/bin")
	require.NoError(t, os.WriteFile("op", []byte(`#!/bin/sh
set -eu
touch "$ESSAI_TEST_MARKER"
test "$1" = run
test "$2" = --
shift 2
test "$1" = sh
test "$ESSAI_TEST_KEY" = 'op://Testing/My Item/key'
test "$ESSAI_TEST_OTHER" = 'op://Testing/Item/Section/field'
export ESSAI_TEST_KEY=resolved-by-stub
exec "$@"
`), 0o700))
	t.Setenv("ESSAI_TEST_MARKER", filepath.Join(dir, "invoked"))
	require.NoError(t, os.WriteFile("case.yaml", []byte(`input: hi
expect:
  equals: hi
  checks:
    isolated: [sh, -ec, 'test "$ESSAI_ROLE" = parent && test -z "${ESSAI_TEST_KEY:-}"']
  criteria: [correct]`), 0o600))
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`scenarios: [case.yaml]
output: jsonl
repeat: 4
concurrency: 4
setup: [[sh, -ec, 'test "$ESSAI_ROLE" = parent']]
run:
  command: [sh, -ec, 'test "$ESSAI_ROLE" = agent && test "$ESSAI_TEST_COPY" = "$ESSAI_TEST_VALUE" && test -z "${ESSAI_TEST_KEY:-}" && cat']
  env:
    ESSAI_ROLE: agent
    ESSAI_TEST_COPY: env://ESSAI_TEST_VALUE
judge:
  env:
    ESSAI_ROLE: judge
    ESSAI_TEST_KEY: op://Testing/My Item/key
    ESSAI_TEST_OTHER: op://Testing/Item/Section/field
  command:
    - sh
    - -ec
    - |
      test "$ESSAI_ROLE" = judge
      test "${ESSAI_TEST_KEY#resolved-}" = by-stub
      test -z "${ESSAI_TEST_COPY:-}"
      grep -q '"response":"hi"'
      echo '{"passed":true,"reason":"ok"}'
teardown: [[sh, -ec, 'test "$ESSAI_ROLE" = parent && test -z "${ESSAI_TEST_KEY:-}"']]`), 0o600))

	commandOutput(t, "run", "--validate")
	commandOutput(t, "list")

	assert.NoFileExists(t, "invoked")

	t.Setenv("ESSAI_TEST_VALUE", "resolved-from-parent")

	attempts, run := saved(t, nil, "run")

	assert.Len(t, attempts, 4)
	assert.FileExists(t, "invoked")
	assert.Equal(t, "parent", os.Getenv("ESSAI_ROLE"))
	for _, file := range []string{"campaign.yaml", "metadata.json", "results.jsonl", "summary.json"} {
		data, err := os.ReadFile(filepath.Join(run, file))
		require.NoError(t, err)
		assert.NotContains(t, string(data), "resolved-from-parent")
		assert.NotContains(t, string(data), "resolved-by-stub")
	}
}

func TestMissingEnvironmentReference(t *testing.T) {
	t.Chdir(t.TempDir())
	writeScenarios(t, ".", "a")
	require.NoError(t, os.WriteFile("essai.yaml", []byte(`scenarios: [case-a.yaml]
output: jsonl
run:
  command: [touch, '{config_dir}/ran']
  env: {KEY: 'env://ESSAI_TEST_MISSING_7B99CA'}
teardown: [[touch, '{config_dir}/cleaned']]`), 0o600))

	commandOutput(t, "run", "--validate")
	attempts, _ := saved(t, ErrExecution, "run")

	require.Len(t, attempts, 1)
	assert.Equal(t, eval.StatusError, attempts[0].Status)
	assert.Contains(t, attempts[0].Error, "ESSAI_TEST_MISSING_7B99CA is not set")
	assert.NoFileExists(t, "ran")
	assert.FileExists(t, "cleaned")
}
