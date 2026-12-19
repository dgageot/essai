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
		p := signTest(tc.up, tc.down)
		reversed := signTest(tc.down, tc.up)

		assert.InDelta(t, tc.p, p, 1e-12)
		assert.InDelta(t, tc.p, reversed, 1e-12)
	}

	p := signTest(1251, 1249)

	assert.InDelta(t, 0.984, p, 0.001)
}
