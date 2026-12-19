package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"essai/internal/eval"
)

// Only the coordinator writes progress. A terminal gets a small live display;
// redirected stderr gets one line per completed attempt, never escape codes.
type progress struct {
	printer

	campaign                              *eval.Campaign
	started                               time.Time
	active                                map[eval.Key]eval.Event
	planned, done, failed, errors, reused int
	cost                                  float64
	known                                 bool
	rows                                  int
}

func newProgress(out io.Writer, c *eval.Campaign) *progress {
	return &progress{
		printer:  newTextPrinter(out),
		campaign: c,
		started:  time.Now(),
		planned:  len(c.Scenarios) * c.Repeat,
		active:   make(map[eval.Key]eval.Event),
	}
}

func (p *progress) header(dir string) {
	c := p.campaign
	p.printf("Campaign %s: %d scenarios × %d, %d attempts, concurrency %d, timeout %s\n", c.Path, len(c.Scenarios), c.Repeat, p.planned, c.Concurrency, c.Timeout)

	if c.Judge != nil {
		p.printf("Judge: %s (batch: %t, repeat: %d, up to %d calls)\n", c.Judge.Command[0], c.Judge.Batch, c.Judge.Rounds(), c.PlannedJudgeCalls())
	}

	p.printf("Results: %s\n", dir)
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

		if e.Reused {
			p.reused++
			return
		}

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
		p.printf("%s%s", ansi.CursorUp(p.rows), ansi.EraseScreenBelow)
		p.rows = 0
	}
}

func (p *progress) line(text string) {
	p.printf("%s\n", ansi.Truncate(text, max(1, p.width-1), ""))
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
	passed := p.done - p.failed - p.errors
	p.line(fmt.Sprintf("%d %s, %d %s, %d %s, %d active", passed, p.countLabel(eval.StatusPass, passed, "passed"),
		p.failed, p.countLabel(eval.StatusFail, p.failed, "failed"), p.errors, p.countLabel(eval.StatusError, p.errors, "errors"), len(p.active)))

	active := slices.Collect(maps.Values(p.active))
	slices.SortFunc(active, func(a, b eval.Event) int { return a.Time.Compare(b.Time) })

	for _, job := range active[:min(8, len(active))] {
		p.line(fmt.Sprintf("  %-10s %6s  %s #%d", job.Phase, time.Since(job.Time).Round(time.Second), strings.Map(printable, job.Scenario), job.Attempt))
	}
}
