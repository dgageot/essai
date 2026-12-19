package results

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func BenchmarkSharedFixtures(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "campaign.yaml")
	require.NoError(b, os.WriteFile(path, []byte("scenarios: [case-*.yaml]\nrun: {command: [cat]}\n"), 0o600))
	require.NoError(b, os.Mkdir(filepath.Join(dir, "fixture"), 0o700))
	data := make([]byte, 1024)
	scenario := []byte("input: hi\nfixture: fixture\nexpect: {equals: hi}\n")

	for i := range 100 {
		name := fmt.Sprintf("case-%03d.yaml", i)
		require.NoError(b, os.WriteFile(filepath.Join(dir, name), scenario, 0o600))
		require.NoError(b, os.WriteFile(filepath.Join(dir, "fixture", name), data, 0o600))
	}

	c, err := eval.Load(path)
	require.NoError(b, err)
	b.ReportAllocs()

	for b.Loop() {
		if _, _, err := fingerprints(b.Context(), c); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCampaign(b *testing.B) {
	path := filepath.Join("..", "..", "examples", "parallel.yaml")
	b.ReportAllocs()

	for b.Loop() {
		c, err := eval.Load(path)
		if err != nil {
			b.Fatal(err)
		}

		if _, _, err := fingerprints(b.Context(), c); err != nil {
			b.Fatal(err)
		}
	}
}
