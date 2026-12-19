package main

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runAsCommand makes the test binary behave like the essai command.
const runAsCommand = "ESSAI_TEST_RUN_AS_COMMAND"

func TestMain(m *testing.M) {
	if os.Getenv(runAsCommand) != "" {
		main()
	}
	os.Exit(m.Run())
}

func TestNoCommandPrintsTheHelp(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), runAsCommand+"=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()

	// No campaign ran: a script must not read this as a pass.
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, exitError, exit.ExitCode())
	assert.Empty(t, stdout.String())
	assert.True(t, strings.HasPrefix(stderr.String(), "Essai evaluates"), stderr.String())
	assert.Contains(t, stderr.String(), "essai run ")
	// The help is the whole message.
	assert.True(t, strings.HasSuffix(stderr.String(), "execution error\n"), stderr.String())
}

func TestClosedReportStillTearsDown(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	for _, input := range []string{"first", "hang", "late"} {
		write(input+".yaml", "input: "+input+"\nexpect: {equals: "+input+"}")
	}
	// "late" answers once the reader is gone. "hang" is still running then.
	write("campaign.yaml", `scenarios: [first.yaml, hang.yaml, late.yaml]
concurrency: 2
output: jsonl
setup:
  - [sh, -c, 'echo setup >> "$1"', setup, '{config_dir}/log']
run:
  command:
    - sh
    - -c
    - |
      input=$(cat)
      case "$input" in
        hang) sleep 60 ;;
        late) while [ ! -f "$1" ]; do sleep 0.05; done ;;
      esac
      echo "$input"
    - run
    - '{config_dir}/reader-closed'
teardown:
  - [sh, -c, 'echo teardown >> "$1"', teardown, '{config_dir}/log']`)

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "run", filepath.Join(dir, "campaign.yaml"))
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), runAsCommand+"=1")
	report, stdout, err := os.Pipe()
	require.NoError(t, err)
	var diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &diagnostics

	require.NoError(t, cmd.Start())
	require.NoError(t, stdout.Close())

	// Read one result, like `essai run campaign.yaml | head -1`.
	line, err := bufio.NewReader(report).ReadString('\n')

	require.NoError(t, err)
	assert.Contains(t, line, `"scenario":"first"`)

	require.NoError(t, report.Close())
	write("reader-closed", "")
	err = cmd.Wait()

	// The command reports the failed write. No signal kills it.
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, diagnostics.String())
	assert.Equal(t, 2, exit.ExitCode(), diagnostics.String())
	assert.Contains(t, diagnostics.String(), "broken pipe")

	log, err := os.ReadFile(filepath.Join(dir, "log"))
	require.NoError(t, err)
	assert.Equal(t, 3, strings.Count(string(log), "setup"))
	assert.Equal(t, 3, strings.Count(string(log), "teardown"))
}
