package eval

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFixtureIsRelativeToScenario(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "cases")
	fixture := filepath.Join(sub, "files")
	require.NoError(t, os.MkdirAll(fixture, 0o700))
	write(t, fixture, "greeting", "hello")
	write(t, sub, "greet.yaml", `name: Say hello
input: Greet me
fixture: files
expect:
  equals: hello
  checks:
    reply: [grep, -q, '"response":"hello"']
    original: [cmp, greeting, '{config_dir}/files/greeting']
`)
	c, err := Load(write(t, dir, "essai.yaml", `run:
  command: [cat, greeting]
scenarios: [cases/greet.yaml]
`))
	require.NoError(t, err)

	report := c.Run(t.Context(), nil)

	require.Len(t, report.Results, 1)
	assert.Equal(t, StatusPass, report.Results[0].Status)
	assert.Equal(t, "Say hello", report.Results[0].Scenario)
	assert.Equal(t, 3, report.Summary.ChecksPassed)
}

func TestFixtureIsCopiedForEachAttempt(t *testing.T) {
	dir := t.TempDir()
	fixture := filepath.Join(dir, "files")
	require.NoError(t, os.Mkdir(fixture, 0o700))
	original := write(t, fixture, "original", "hello")
	write(t, dir, "case.yaml", "input: hi\nfixture: files\nexpect: {equals: hello}")
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
repeat: 2
run:
  command: [sh, -c, 'cat original && rm original']`))
	require.NoError(t, err)

	// The agent deletes the file. The next attempt and the fixture still have it.
	report := c.Run(t.Context(), nil)

	assert.Equal(t, 2, report.Summary.Passed, "%+v", report.Results)
	assert.FileExists(t, original)
}

func TestFailedFixtureCopySkipsSetupAndTeardown(t *testing.T) {
	dir := t.TempDir()
	fixture := filepath.Join(dir, "files")
	require.NoError(t, os.Mkdir(fixture, 0o700))
	write(t, dir, "case.yaml", "input: hi\nfixture: files\nexpect: {equals: hi}")
	c, err := Load(write(t, dir, "campaign.yaml", `scenarios: [case.yaml]
setup: [[touch, '{config_dir}/setup']]
run: {command: [cat]}
teardown: [[touch, '{config_dir}/teardown']]`))
	require.NoError(t, err)

	// The fixture disappears after the campaign was validated.
	require.NoError(t, os.Remove(fixture))

	report := c.Run(t.Context(), nil)

	require.Len(t, report.Results, 1)
	assert.Equal(t, StatusError, report.Results[0].Status)
	assert.Contains(t, report.Results[0].Error, "copy fixture")
	assert.NoFileExists(t, filepath.Join(dir, "setup"))
	assert.NoFileExists(t, filepath.Join(dir, "teardown"))
}

func TestInvalidFixtures(t *testing.T) {
	for _, tc := range []struct{ name, fixture, detail string }{
		{"missing", "missing", "fixture"},
		{"not a directory", "hi.yaml", "directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := loadInvalid(t, "expect: {equals: hi}\nfixture: "+tc.fixture)

			assert.ErrorContains(t, err, tc.detail)
		})
	}
}
