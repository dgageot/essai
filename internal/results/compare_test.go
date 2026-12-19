package results

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignTest(t *testing.T) {
	for _, tc := range []struct {
		up, down int
		p        float64
	}{
		{0, 0, 1},
		{5, 5, 1},
		{0, 6, 0.03125},
		{9, 1, 0.021484375},
		{8, 2, 0.109375},
	} {
		p := signTest(tc.up, tc.down)
		reversed := signTest(tc.down, tc.up)

		assert.InDelta(t, tc.p, p, 1e-12)
		assert.InDelta(t, tc.p, reversed, 1e-12)
	}

	p := signTest(1251, 1249)

	assert.InDelta(t, 0.984, p, 0.001)
}

func TestCompareSkipsChangedAndInconclusive(t *testing.T) {
	baseline, err := OpenFS(fstest.MapFS{
		"metadata.json": file(`{"version":1,"id":"before","status":"completed","repeat":1,"planned_attempts":3,
"scenarios":{"case":"original","other":"same","broken":"same"}}`),
		"summary.json": file(`{"complete":true,"scenarios":[
{"name":"case","runs":1,"passed":1},{"name":"other","runs":1,"passed":1},{"name":"broken","runs":1,"passed":1}]}`),
		"results.jsonl": file(`{"scenario":"case","attempt":1,"status":"pass"}
{"scenario":"other","attempt":1,"status":"pass"}
{"scenario":"broken","attempt":1,"status":"pass"}
`),
	})
	require.NoError(t, err)
	candidate, err := OpenFS(fstest.MapFS{
		"metadata.json": file(`{"version":1,"id":"after","status":"completed","repeat":1,"planned_attempts":3,
"scenarios":{"case":"changed","other":"same","broken":"same"}}`),
		"summary.json": file(`{"complete":true,"scenarios":[
{"name":"case","runs":1,"passed":1},{"name":"other","runs":1,"passed":1},{"name":"broken","runs":1,"errors":1}]}`),
		"results.jsonl": file(`{"scenario":"case","attempt":1,"status":"pass"}
{"scenario":"other","attempt":1,"status":"pass"}
{"scenario":"broken","attempt":1,"status":"error"}
`),
	})
	require.NoError(t, err)

	comparison, err := CompareReaders(t.Context(), baseline, candidate)

	require.NoError(t, err)
	assert.Contains(t, comparison.Details, "case: changed definition or fixture")
	assert.Contains(t, comparison.Details, "broken: inconclusive (execution errors)")
	assert.Equal(t, 1, comparison.Matched)
	assert.Equal(t, 1, comparison.Unchanged)
}
