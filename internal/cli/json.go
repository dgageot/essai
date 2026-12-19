package cli

import (
	"context"
	"encoding/json"
	"io"

	"essai/internal/eval"
	"essai/internal/results"
)

// writeJSON streams the saved records without re-encoding their contents.
func writeJSON(ctx context.Context, out io.Writer, run *results.Reader, s eval.Summary) error {
	const header = `{"results":[`
	prefix := header
	err := run.VisitOrderedJSON(ctx, s.Scenarios, func(record *io.SectionReader) error {
		if _, err := io.WriteString(out, prefix); err != nil {
			return err
		}
		prefix = ",\n"

		_, err := io.CopyN(out, record, record.Size())
		return err
	})
	if err != nil {
		return err
	}

	p := printer{w: out}
	if prefix == header {
		p.printf(header)
	}

	p.printf(`],"summary":`)
	if p.err != nil {
		return p.err
	}

	if err := json.NewEncoder(out).Encode(s); err != nil {
		return err
	}

	p.printf("}\n")
	return p.err
}
