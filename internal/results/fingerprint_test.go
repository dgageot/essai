package results

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"essai/internal/eval"
)

func TestSavedFingerprintCompatibility(t *testing.T) {
	files := fstest.MapFS{
		"campaign.yaml": {Data: []byte("scenarios: [case.yaml]\nresults: runs\nrun: {command: [cat]}\n")},
		"case.yaml":     {Data: []byte("fixture: fixture\ninput: hi\nexpect: {equals: hi}\n")},
		"fixture":       {Mode: fs.ModeDir | 0o755},
		"fixture/data":  {Mode: 0o644, Data: []byte("hello")},
		"fixture/empty": {Mode: fs.ModeDir | 0o755},
		"fixture/link":  {Mode: fs.ModeSymlink | 0o755, Data: []byte("data")},
	}
	c, err := eval.LoadFS(files, "campaign.yaml")
	require.NoError(t, err)
	delete(files, "case.yaml")
	delete(files, "campaign.yaml")

	campaign, scenarios, err := fingerprints(t.Context(), c)

	// Values recorded by the original v1 filesystem implementation.
	require.NoError(t, err)
	assert.Equal(t, "c849df9f5cdf477715bcd63fa63f906f66af7ca934c44f8ec52a76b0b05c84e0", campaign)
	assert.Equal(t, "0e1b1feac373dadcb02d95331f92827ba9d2839961806ae1df6eee59416766e5", scenarios["case"])
}
