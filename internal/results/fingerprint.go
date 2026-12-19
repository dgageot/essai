package results

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"essai/internal/eval"
)

// Hash the literal YAML and fixture trees. Reuse a digest when many scenarios
// share one fixture. The executable and external model are not snapshotted.
func fingerprints(ctx context.Context, c *eval.Campaign) (string, map[string]string, error) {
	campaign, err := fileHash(c.Path)
	if err != nil {
		return "", nil, err
	}

	fixtures := map[eval.Fixture]string{"": ""}
	scenarios := make(map[string]string, len(c.Scenarios))

	for _, s := range c.Scenarios {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}

		fixture, ok := fixtures[s.Fixture]
		if !ok {
			fixture, err = treeHash(ctx, string(s.Fixture))
			if err != nil {
				return "", nil, err
			}

			fixtures[s.Fixture] = fixture
		}

		file, err := fileHash(s.Path)
		if err != nil {
			return "", nil, err
		}

		scenarios[s.Name] = digest(file + fixture)
	}

	data, err := json.Marshal(scenarios)
	if err != nil {
		return "", nil, err
	}

	return digest(campaign + string(data)), scenarios, nil
}

func digest(data string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(data))) }

func fileHash(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: campaign inputs.
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func treeHash(ctx context.Context, dir string) (string, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}

	h := sha256.New()

	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		var content string
		switch {
		case entry.IsDir():
		case info.Mode().IsRegular():
			content, err = fileHash(path)
		case info.Mode()&fs.ModeSymlink != 0:
			content, err = os.Readlink(path)
		default:
			return fmt.Errorf("unsupported fixture file: %s", path)
		}
		if err != nil {
			return err
		}

		_, err = fmt.Fprintf(h, "%q %d %q\n", filepath.ToSlash(rel), info.Mode(), content)
		return err
	})

	return hex.EncodeToString(h.Sum(nil)), err
}
