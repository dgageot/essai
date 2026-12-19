package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"

	"essai/internal/eval"
)

// orderedReport spools answers to a private temporary file. A slow first
// scenario must not force the CLI to hold every later answer in memory.
type orderedReport struct {
	file  *os.File
	index map[string][]span
}

type span struct {
	attempt      int
	offset, size int64
}

func newOrderedReport() (*orderedReport, error) {
	f, err := os.CreateTemp("", "essai-report-*")
	if err != nil {
		return nil, err
	}

	return &orderedReport{file: f, index: make(map[string][]span)}, nil
}

func (r *orderedReport) close() error {
	return errors.Join(r.file.Close(), os.Remove(r.file.Name()))
}

func (r *orderedReport) append(result eval.Result) error {
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}

	offset, err := r.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}

	n, err := r.file.Write(data)
	if err != nil {
		return err
	}

	r.index[result.Scenario] = append(r.index[result.Scenario], span{result.Attempt, offset, int64(n)})
	return nil
}

func (r *orderedReport) write(out io.Writer, s eval.Summary) error {
	p := printer{w: out}
	p.printf(`{"results":[`)
	separator := ""

	for _, scenario := range s.Scenarios {
		parts := r.index[scenario.Name]
		slices.SortFunc(parts, func(a, b span) int { return a.attempt - b.attempt })

		for _, part := range parts {
			p.printf("%s", separator)
			if p.err != nil {
				return p.err
			}

			if _, err := io.CopyN(out, io.NewSectionReader(r.file, part.offset, part.size), part.size); err != nil {
				return err
			}

			separator = ",\n"
		}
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
