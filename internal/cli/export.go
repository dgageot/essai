package cli

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"strings"

	"essai/internal/eval"
	"essai/internal/results"
)

type testCase struct {
	XMLName xml.Name `xml:"testcase"`
	Name    string   `xml:"name,attr"`
	Class   string   `xml:"classname,attr"`
	Time    string   `xml:"time,attr"`
	Failure *string  `xml:"failure,omitempty"`
	Error   *string  `xml:"error,omitempty"`
}

// writeJUnit streams the finished log, so suite counts are known without retaining
// all responses in memory. A campaign stop is a separate infrastructure error.
func writeJUnit(ctx context.Context, out io.Writer, run *results.Run) error {
	s := run.Summary
	tests, executionErrors := s.Runs, s.Errors

	if !s.Complete {
		tests++
		executionErrors++
	}

	start := xml.StartElement{Name: xml.Name{Local: "testsuite"}}
	attr := func(key string, value any) {
		start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: key}, Value: fmt.Sprint(value)})
	}

	attr("name", run.Metadata().ID)
	attr("tests", tests)
	attr("failures", s.Failed)
	attr("errors", executionErrors)
	attr("time", seconds(s.WallMS))

	enc := xml.NewEncoder(out)
	enc.Indent("", "  ")

	if err := enc.EncodeToken(start); err != nil {
		return err
	}

	err := run.Visit(ctx, func(r eval.Result) error {
		tc := testCase{Name: fmt.Sprintf("%s #%d", r.Scenario, r.Attempt), Class: "essai", Time: seconds(r.DurationMS)}

		if r.Status != eval.StatusPass {
			var buf strings.Builder
			p := printer{w: &buf}
			p.result(r)
			p.printf("  Response: %s", r.Response)
			detail := buf.String()

			if r.Status == eval.StatusError {
				tc.Error = &detail
			} else {
				tc.Failure = &detail
			}
		}

		return enc.Encode(tc)
	})
	if err != nil {
		return err
	}

	if !s.Complete {
		if err := enc.Encode(testCase{Name: "Incomplete campaign", Class: "essai", Time: "0", Error: &s.StopReason}); err != nil {
			return err
		}
	}

	if err := enc.EncodeToken(start.End()); err != nil {
		return err
	}

	return enc.Close()
}

func seconds(ms int64) string { return fmt.Sprintf("%.3f", float64(ms)/1000) }

// Keep names and check output inside one Markdown table cell, even when the
// scenario contains literal pipes, backticks, HTML or newlines.
func cell(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	return strings.NewReplacer("|", "&#124;", "`", "&#96;", "[", "&#91;", "]", "&#93;", "*", "&#42;", "_", "&#95;").Replace(html.EscapeString(text))
}

func writeMarkdown(out io.Writer, run *results.Run) error {
	s := run.Summary
	p := printer{w: out}
	p.printf("## Essai: %s\n\n", cell(run.Metadata().ID))

	if !s.Complete {
		p.printf("**Incomplete:** %s (%d not started)\n\n", cell(s.StopReason), s.NotStarted)
	}

	p.printf("| Passed | Failed | Errors | Median | p95 | Reported cost |\n|---:|---:|---:|---:|---:|---:|\n")

	cost := "n/a"
	if s.TotalCost != nil {
		cost = fmt.Sprintf("$%.6f", *s.TotalCost)
	}

	p.printf("| %d/%d | %d | %d | %dms | %dms | %s |\n", s.Passed, s.Planned, s.Failed, s.Errors, s.MedianMS, s.P95MS, cost)

	if s.K > 1 && s.Complete {
		p.printf("\nPass@%d: %.1f%% · Pass^%d: %.1f%% · %d flaky\n", s.K, s.PassAtK*100, s.K, s.PassAllK*100, s.Flaky)
	}

	if s.JudgeUnanimous+s.JudgeSplit+s.JudgeInconclusive > 0 {
		p.printf("\n")
		p.agreement(s)
	}

	if s.Failed+s.Errors > 0 {
		p.printf("\n| Scenario | Status | Passed | Failed | Errors |\n|---|---|---:|---:|---:|\n")

		for _, item := range s.Scenarios {
			if item.Failed+item.Errors > 0 {
				p.printf("| %s | %s | %d | %d | %d |\n", cell(item.Name), item.Status, item.Passed, item.Failed, item.Errors)
			}
		}
	}

	return p.err
}
