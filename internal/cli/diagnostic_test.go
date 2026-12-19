package cli

import (
	"io"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func TestYAMLDiagnostic(t *testing.T) {
	files := fstest.MapFS{
		"essai.yaml": {Data: []byte("run: {command: [cat]}\nscenarios: [case.yaml]")},
		"case.yaml":  {Data: []byte("input: private\nexpect:\n  equal: hi\n  other: 1")},
	}
	_, err := eval.LoadFS(files, "essai.yaml")
	var input *eval.YAMLError
	require.ErrorAs(t, err, &input)

	plain := FormatError(io.Discard, err)

	assert.Contains(t, plain, "case.yaml: [3:3]")
	assert.Contains(t, plain, "[4:3]")
	assert.NotContains(t, plain, "equal: hi")
	assert.NotContains(t, plain, "\x1b")

	for _, color := range []bool{true, false} {
		text := yamlDiagnostic(input, true, color)

		assert.Contains(t, text, "equal: hi")
		assert.Contains(t, text, "^")
		assert.NotContains(t, text, "private")
		if color {
			assert.Contains(t, text, "\x1b[")
		} else {
			assert.NotContains(t, text, "\x1b")
		}
	}
}

func TestYAMLSyntaxDiagnostic(t *testing.T) {
	files := fstest.MapFS{"bad.yaml": {Data: []byte("run: {command: [cat]")}}
	_, err := eval.LoadFS(files, "bad.yaml")
	var input *eval.YAMLError
	require.ErrorAs(t, err, &input)

	text := yamlDiagnostic(input, true, false)

	assert.Contains(t, text, "bad.yaml: [1:6]")
	assert.Contains(t, text, "run: {command: [cat]")
	assert.Contains(t, text, "^")
}
