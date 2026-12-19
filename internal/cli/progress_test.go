package cli

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"essai/internal/agent"
	"essai/internal/eval"
)

func TestProgressHeader(t *testing.T) {
	var out bytes.Buffer
	c := &eval.Campaign{
		Path:        "campaign.yaml",
		Scenarios:   []eval.Scenario{{Expect: eval.Expectations{Criteria: []string{"clear"}}}, {Name: "other"}},
		Repeat:      3,
		Concurrency: 2,
		Timeout:     time.Minute,
		Judge:       &agent.Config{Command: []string{"judge"}},
	}

	p := newProgress(&out, c)

	assert.Empty(t, out.String())

	p.header("runs/one")

	assert.Equal(t, `Campaign campaign.yaml: 2 scenarios × 3, 6 attempts, concurrency 2, timeout 1m0s
Judge: judge (batch: false, repeat: 1, up to 3 calls)
Results: runs/one
`, out.String())
}

func TestProgressCountsReusedResultsSilently(t *testing.T) {
	var out bytes.Buffer
	p := newProgress(&out, &eval.Campaign{Scenarios: []eval.Scenario{{Name: "one"}}, Repeat: 2})
	result := eval.Result{Scenario: "one", Attempt: 1, Status: eval.StatusFail}

	p.event(eval.Event{Key: result.Key(), Phase: eval.PhaseDone, Reused: true, Result: &result})

	assert.Empty(t, out.String())
	assert.Equal(t, 1, p.done)
	assert.Equal(t, 1, p.reused)
	assert.Equal(t, 1, p.failed)
}
