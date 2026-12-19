package eval

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestYAMLScalars(t *testing.T) {
	files := fstest.MapFS{
		"essai.yaml": file("run: {command: [echo, 001]}\nscenarios: [case.yaml]\njudge: {command: [cat], batch: yes}\ntimeout: 5s"),
		"case.yaml":  file("input: 002\nexpect: {equals: 001}"),
	}

	c, err := LoadFS(files, "essai.yaml")

	require.NoError(t, err)
	assert.Equal(t, []string{"echo", "001"}, c.Runner.Command)
	assert.Equal(t, "002", c.Scenarios[0].Input)
	assert.True(t, c.Judge.Batch)
	assert.Equal(t, 5*time.Second, c.Timeout)
}

func TestYAMLRejectsAmbiguousInput(t *testing.T) {
	for _, extra := range []string{"repeat: 1\nrepeat: 2", "---\nrepeat: 2"} {
		files := fstest.MapFS{
			"essai.yaml": file("run: {command: [cat]}\nscenarios: [case.yaml]\n" + extra),
			"case.yaml":  file("input: hi\nexpect: {equals: hi}"),
		}

		_, err := LoadFS(files, "essai.yaml")

		var input *YAMLError
		require.ErrorAs(t, err, &input)
		assert.Equal(t, "essai.yaml", input.Path)
	}
}
