package fingerprint

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func BenchmarkTree(b *testing.B) {
	for _, tc := range []struct {
		name               string
		count, size, depth int
	}{
		{"SmallFiles", 1000, 1 << 10, 0},
		{"LargeFiles", 10, 10 << 20, 0},
		{"DeepTree", 100, 1 << 10, 32},
	} {
		b.Run(tc.name, func(b *testing.B) {
			dir := b.TempDir()
			sub := filepath.Join(dir, strings.Repeat("sub/", tc.depth))
			require.NoError(b, os.MkdirAll(sub, 0o700))
			data := make([]byte, tc.size)

			for i := range tc.count {
				require.NoError(b, os.WriteFile(filepath.Join(sub, fmt.Sprintf("%04d", i)), data, 0o600))
			}

			files := os.DirFS(dir)
			b.SetBytes(int64(tc.count * tc.size))
			b.ReportAllocs()

			for b.Loop() {
				if _, err := Tree(b.Context(), files); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkBytes(b *testing.B) {
	for _, size := range []int{1024, 10 << 20} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			data := make([]byte, size)
			b.SetBytes(int64(size))
			b.ReportAllocs()

			for b.Loop() {
				Bytes(data)
			}
		})
	}
}
