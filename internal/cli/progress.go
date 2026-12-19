package cli

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"essai/internal/eval"
)

// Only the coordinator writes progress. A terminal gets a small live display;
// redirected stderr gets one line per completed attempt, never escape codes.
type progress struct {
	printer

	started                               time.Time
	active                                map[eval.Key]eval.Event
	planned, done, failed, errors, reused int
	cost                                  float64
	known                                 bool
	width, rows                           int
}

func newProgress(out io.Writer, c *eval.Campaign) *progress {
	p := &progress{printer: printer{w: out}, started: time.Now(), planned: len(c.Scenarios) * c.Repeat, active: make(map[eval.Key]eval.Event)}

	if file, ok := out.(*os.File); ok && os.Getenv("CI") == "" && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(file.Fd())) {
		p.width, _, _ = term.GetSize(int(file.Fd()))
	}

	p.printf("Campaign %s: %d scenarios × %d, %d attempts, concurrency %d, timeout %s\n", c.Path, len(c.Scenarios), c.Repeat, p.planned, c.Concurrency, c.Timeout)
	if c.Judge != nil {
		p.printf("Judge: %s (batch: %t, repeat: %d, up to %d calls)\n", c.Judge.Command[0], c.Judge.Batch, c.Judge.Rounds(), c.PlannedJudgeCalls())
	}

	return p
}

func (p *progress) record(r eval.Result) {
	p.done++

	switch r.Status {
	case eval.StatusFail:
		p.failed++
	case eval.StatusError:
		p.errors++
	}

	for _, cost := range []*float64{r.Cost, r.JudgeUsage.Cost} {
		if cost != nil {
			p.known = true
			p.cost += *cost
		}
	}
}

func (p *progress) event(e eval.Event) {
	if e.Result != nil {
		r := e.Result
		delete(p.active, e.Key)
		p.record(*r)

		if p.width == 0 {
			p.printf("[%d/%d] %-5s %s #%d (%dms)\n", p.done, p.planned, strings.ToUpper(string(r.Status)), r.Scenario, r.Attempt, r.DurationMS)
		}
	} else if e.Phase != "" {
		p.active[e.Key] = e
	}

	if p.width > 0 && (e.Result != nil || e.Phase == "" || e.Phase == eval.PhaseFixture) {
		p.draw()
	}
}

func (p *progress) clear() {
	if p.rows > 0 {
		p.printf("\033[%dA\033[J", p.rows)
		p.rows = 0
	}
}

func (p *progress) line(text string) {
	text = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}

		return r
	}, text)

	p.printf("%.*s\n", max(1, p.width-1), text)
	p.rows++
}

func (p *progress) draw() {
	p.clear()

	elapsed := time.Since(p.started)
	fraction := float64(p.done) / float64(p.planned)
	filled := int(20 * fraction)
	bar := strings.Repeat("=", filled) + strings.Repeat("-", 20-filled)
	status := fmt.Sprintf("[%d/%d] %s %3.0f%%  %s", p.done, p.planned, bar, 100*fraction, elapsed.Round(time.Second))

	if p.done > p.reused {
		status += fmt.Sprintf(" ETA %s", (elapsed / time.Duration(p.done-p.reused) * time.Duration(p.planned-p.done)).Round(time.Second))
	}

	if p.known {
		status += fmt.Sprintf(" $%.4f", p.cost)
	}

	p.line(status)
	p.line(fmt.Sprintf("%d passed, %d failed, %d errors, %d active", p.done-p.failed-p.errors, p.failed, p.errors, len(p.active)))

	active := slices.Collect(maps.Values(p.active))
	slices.SortFunc(active, func(a, b eval.Event) int { return a.Time.Compare(b.Time) })

	for _, job := range active[:min(8, len(active))] {
		p.line(fmt.Sprintf("  %-10s %6s  %s #%d", job.Phase, time.Since(job.Time).Round(time.Second), job.Scenario, job.Attempt))
	}
}
