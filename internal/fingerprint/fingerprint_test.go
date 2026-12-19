package fingerprint

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFile(t *testing.T) {
	data := bytes.Repeat([]byte("abcd"), 25000)
	files := fstest.MapFS{"data": {Data: data}}

	got, err := File(t.Context(), files, "data")

	require.NoError(t, err)
	assert.Equal(t, Bytes(data), got)

	_, err = File(t.Context(), files, "missing")

	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestTreeWalkOrder(t *testing.T) {
	files := fstest.MapFS{".": {Mode: fs.ModeDir | 0o755}}
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "%q %d %q\n", ".", files["."].Mode, "")

	// Cross several batch boundaries, including names requiring quoting.
	for i := range 300 {
		name := fmt.Sprintf("%03d-\"café\"", i)
		data := bytes.Repeat([]byte(name), i)
		files[name] = &fstest.MapFile{Mode: 0o644, Data: data}
		fmt.Fprintf(&manifest, "%q %d %q\n", name, files[name].Mode, Bytes(data))
	}

	got, err := Tree(t.Context(), files)

	require.NoError(t, err)
	assert.Equal(t, Bytes([]byte(manifest.String())), got)
}

func TestTreeMetadata(t *testing.T) {
	files := fstest.MapFS{
		"empty":  {Mode: fs.ModeDir | 0o755},
		"script": {Mode: 0o644, Data: []byte("exit 0")},
		"link":   {Mode: fs.ModeSymlink, Data: []byte("missing")},
	}
	original, err := Tree(t.Context(), files)
	require.NoError(t, err)

	files["script"].Mode = 0o755

	changed, err := Tree(t.Context(), files)

	require.NoError(t, err)
	assert.NotEqual(t, original, changed)

	files["script"].Mode = 0o644
	files["link"].Data = []byte("other")

	changed, err = Tree(t.Context(), files)

	require.NoError(t, err)
	assert.NotEqual(t, original, changed)

	files["link"].Data = []byte("missing")
	delete(files, "empty")

	changed, err = Tree(t.Context(), files)

	require.NoError(t, err)
	assert.NotEqual(t, original, changed)
}

func TestTreeErrors(t *testing.T) {
	files := fstest.MapFS{"pipe": {Mode: fs.ModeNamedPipe}}

	_, err := Tree(t.Context(), files)

	require.ErrorContains(t, err, "unsupported fixture file: pipe")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err = Tree(ctx, files)

	require.ErrorIs(t, err, context.Canceled)
}

// Override reads of a single file while retaining MapFS directory entries.
type readFS struct {
	fstest.MapFS

	read io.Reader
}

func (f readFS) Open(name string) (fs.File, error) {
	file, err := f.MapFS.Open(name)
	if err != nil || name != "data" {
		return file, err
	}

	return readFile{File: file, read: f.read}, nil
}

type readFile struct {
	fs.File

	read io.Reader
}

func (f readFile) Read(p []byte) (int, error) { return f.read.Read(p) }

func TestTreeReadFailure(t *testing.T) {
	files := readFS{MapFS: fstest.MapFS{"data": {}}, read: iotest.ErrReader(fs.ErrPermission)}

	digest, err := Tree(t.Context(), files)

	require.ErrorIs(t, err, fs.ErrPermission)
	assert.Empty(t, digest)
}

func TestFileCanceledDuringRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	files := readFS{MapFS: fstest.MapFS{"data": {}}, read: &cancelReader{cancel}}

	digest, err := File(ctx, files, "data")

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, digest)
}

type cancelReader struct{ cancel context.CancelFunc }

func (r *cancelReader) Read(p []byte) (int, error) {
	if r.cancel == nil {
		return 0, io.EOF
	}

	r.cancel()
	r.cancel = nil
	return copy(p, "partial"), nil
}
