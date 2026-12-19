package cli

import (
	"encoding/xml"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJUnit(t *testing.T) {
	out, err := invoke(t, "run --format junit", `run: {command: [sh, -c, 'input=$(cat); if [ "$input" = broken ]; then exit 3; fi; echo "$input"']}
repeat: 2`,
		"name: 'case <&>'\ninput: hi\nexpect: {equals: '<expected>'}",
		"input: good\nexpect: {equals: good}",
		"input: broken\nexpect: {equals: broken}")

	require.ErrorIs(t, err, ErrExecution)
	var suite struct {
		XMLName  xml.Name   `xml:"testsuite"`
		Tests    int        `xml:"tests,attr"`
		Failures int        `xml:"failures,attr"`
		Errors   int        `xml:"errors,attr"`
		Cases    []testCase `xml:"testcase"`
	}
	require.NoError(t, xml.Unmarshal([]byte(out), &suite))
	assert.Equal(t, 6, suite.Tests)
	assert.Equal(t, 2, suite.Failures)
	assert.Equal(t, 2, suite.Errors)
	require.Len(t, suite.Cases, 6)
	assert.Equal(t, "case <&> #1", suite.Cases[0].Name)
	require.NotNil(t, suite.Cases[0].Failure)
	assert.Contains(t, *suite.Cases[0].Failure, "<expected>")
	assert.Nil(t, suite.Cases[1].Failure)
	assert.Nil(t, suite.Cases[1].Error)
	require.NotNil(t, suite.Cases[2].Error)
	assert.Contains(t, *suite.Cases[2].Error, "exit status 3")
}

func TestIncompleteJUnit(t *testing.T) {
	out, err := invoke(t, "run", "output: junit\nbefore: [[false]]\nrun: {command: [cat]}", "input: hi\nexpect: {equals: hi}")

	require.Error(t, err)
	assert.Contains(t, out, `errors="1"`)
	assert.Contains(t, out, "Incomplete campaign")
	assert.Contains(t, out, "<error>")
}

func TestMarkdown(t *testing.T) {
	out, err := invoke(t, "run", "output: markdown\nrun: {command: [cat]}", "name: 'a|b <c>'\ninput: hi\nexpect: {equals: hello}")

	require.ErrorIs(t, err, ErrChecksFailed)
	assert.Contains(t, out, "| Passed | Failed | Errors |")
	assert.Contains(t, out, "| 0/1 | 1 | 0 |")
	assert.Contains(t, out, "| a&#124;b &lt;c&gt; | failed |")
	assert.NotContains(t, out, "FAIL  ")
}
