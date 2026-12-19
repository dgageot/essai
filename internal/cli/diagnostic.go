package cli

import (
	"errors"
	"io"
	"strings"

	goccy "github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/token"
	"go.yaml.in/yaml/v4"

	"essai/internal/eval"
)

// FormatError renders diagnostics only at the point of display. Never echo
// YAML source into redirected stderr or CI logs.
func FormatError(out io.Writer, err error) string {
	t := terminalFor(out)
	var input *eval.YAMLError
	if errors.As(err, &input) {
		return yamlDiagnostic(input, t.interactive, t.color)
	}

	if t.color {
		return t.status(eval.StatusError) + ": " + err.Error()
	}

	return err.Error()
}

// Keep v4's strict decoding and scalar semantics. Use goccy's diagnostic
// printer on just the offending line, not surrounding environment values.
func yamlDiagnostic(input *eval.YAMLError, source, color bool) string {
	var many *yaml.LoadErrors
	var single *yaml.LoadError
	var issues []*yaml.LoadError

	switch {
	case errors.As(input, &many):
		issues = many.Errors
	case errors.As(input, &single):
		issues = []*yaml.LoadError{single}
	default:
		return input.Path + ": " + input.Error()
	}

	var lines []string
	if source {
		lines = strings.Split(string(input.Source), "\n")
	}

	var messages []string
	for _, issue := range issues {
		mark := issue.Mark
		if issue.ContextMark.Line > 0 && (mark.Line == 0 || (source && mark.Line > len(lines))) {
			mark = issue.ContextMark
		}

		var tk *token.Token
		showLine := mark.Line > 0 && mark.Line <= len(lines) && len(lines[mark.Line-1]) <= 1024
		if mark.Line > 0 {
			var line string
			if showLine {
				line = strings.Map(printable, lines[mark.Line-1])
			}

			tk = token.String(line, line, &token.Position{Line: mark.Line, Column: max(1, mark.Column)})
		}

		msg := goccy.FormatErrorWithToken(issue.Message, tk, color, showLine)
		messages = append(messages, input.Path+": "+strings.TrimRight(msg, "\n"))
	}

	return strings.Join(messages, "\n")
}
