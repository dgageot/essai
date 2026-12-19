package results

import (
	"testing"

	"github.com/stretchr/testify/assert"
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
		assert.InDelta(t, tc.p, signTest(tc.up, tc.down), 1e-12)
		assert.InDelta(t, tc.p, signTest(tc.down, tc.up), 1e-12)
	}
	assert.InDelta(t, 0.984, signTest(1251, 1249), 0.001)
}
