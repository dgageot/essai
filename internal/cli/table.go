package cli

import (
	"errors"
	"slices"
	"strings"
	"text/tabwriter"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
)

// Keep one unwrapped line per record for pipes. On a narrow terminal show
// labeled fields instead of losing headings or truncating run IDs.
func (p *printer) table(headers []string, rows [][]string, numeric ...int) {
	if p.err != nil {
		return
	}

	for _, row := range rows {
		if len(row) != len(headers) {
			p.err = errors.New("table row does not match headers")
			return
		}
	}

	if !p.interactive {
		writer := tabwriter.NewWriter(p.w, 0, 4, 2, ' ', 0)
		plain := printer{w: writer}
		plain.printf("%s\n", strings.Join(headers, "\t"))

		for _, row := range rows {
			plain.printf("%s\n", strings.Join(row, "\t"))
		}

		p.err = errors.Join(plain.err, writer.Flush())

		return
	}

	heading := lipgloss.NewStyle()
	if p.color {
		heading = heading.Bold(true).Foreground(lipgloss.Cyan)
	}

	// Reserve space for each heading, padding, and column separators.
	minimum := 1
	align := make([]lipgloss.Position, len(headers))

	for i, header := range headers {
		minimum += lipgloss.Width(header) + 3
		if slices.Contains(numeric, i) {
			align[i] = lipgloss.Right
		}
	}

	if p.width > 0 && p.width < minimum {
		for _, row := range rows {
			for i, header := range headers {
				p.printf("%s: %s\n", heading.Render(header), strings.Map(printable, row[i]))
			}

			p.printf("\n")
		}

		return
	}

	t := table.New().Headers(headers...).Border(lipgloss.RoundedBorder()).
		StyleFunc(func(row, col int) lipgloss.Style {
			style := lipgloss.NewStyle().Padding(0, 1)
			if row == table.HeaderRow {
				style = style.Inherit(heading)
			}

			return style.Align(align[col])
		})

	if p.width > 0 {
		t.Width(min(120, p.width))
	}

	for _, row := range rows {
		cells := make([]string, len(headers))

		for i, header := range headers {
			// Prevent the resizer from shrinking a column below its heading.
			cells[i] = lipgloss.PlaceHorizontal(lipgloss.Width(header), align[i], strings.Map(printable, row[i]))
		}

		t.Row(cells...)
	}

	p.printf("%s\n", t.String())
}
