package results

import (
	"context"
	"encoding/json"
	"fmt"

	"essai/internal/eval"
	"essai/internal/fingerprint"
)

// Hash the literal YAML and fixture trees. Reuse a digest when many scenarios
// share one fixture. The executable and external model are not snapshotted.
func fingerprints(ctx context.Context, c *eval.Campaign) (string, map[string]string, error) {
	fixtures := map[eval.Fixture]string{"": ""}
	scenarios := make(map[string]string, len(c.Scenarios))

	for _, s := range c.Scenarios {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}

		fixture, ok := fixtures[s.Fixture]
		if !ok {
			var err error
			fixture, err = fingerprint.Tree(ctx, s.FixtureFS())
			if err != nil {
				return "", nil, fmt.Errorf("fixture %s: %w", s.Fixture, err)
			}

			fixtures[s.Fixture] = fixture
		}

		scenarios[s.Name] = fingerprint.Bytes([]byte(s.YAMLHash() + fixture))
	}

	data, err := json.Marshal(scenarios)
	if err != nil {
		return "", nil, err
	}

	campaign := fingerprint.Bytes(c.Source())
	return fingerprint.Bytes(append([]byte(campaign), data...)), scenarios, nil
}
