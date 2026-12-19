// Package fingerprint computes the SHA-256 digests used by saved runs.
package fingerprint

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"sync"
)

// Bytes returns the lowercase hexadecimal SHA-256 digest of data.
func Bytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// File hashes a file without loading it all into memory.
func File(ctx context.Context, fsys fs.FS, name string) (string, error) {
	var w worker
	return w.file(ctx, fsys, name)
}

// Each worker reuses its own hash and read buffer across files and batches.
type worker struct {
	h   hash.Hash
	buf []byte
}

func (w *worker) file(ctx context.Context, fsys fs.FS, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	f, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()

	if w.h == nil {
		w.h = sha256.New()
		w.buf = make([]byte, 32<<10)
	}

	w.h.Reset()

	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		n, err := f.Read(w.buf)
		w.h.Write(w.buf[:n])

		if errors.Is(err, io.EOF) {
			return hex.EncodeToString(w.h.Sum(nil)), nil
		}

		if err != nil {
			return "", err
		}
	}
}

type record struct {
	name    string
	mode    fs.FileMode
	content string
	err     error
}

// Tree includes the root, empty directories, modes and literal link targets.
// Read files concurrently in bounded batches, then hash in fs.WalkDir order.
// The filesystem must support concurrent reads and remain stable during the walk.
func Tree(ctx context.Context, fsys fs.FS) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	h := sha256.New()
	workers := make([]worker, min(4, runtime.GOMAXPROCS(0)))
	batch := make([]record, 0, 128)

	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		if name == "." && !info.IsDir() {
			return errors.New("fixture root must be a directory")
		}

		r := record{name: name, mode: info.Mode()}
		switch {
		case entry.IsDir(), r.mode.IsRegular():
		case r.mode&fs.ModeSymlink != 0:
			r.content, err = fs.ReadLink(fsys, name)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported fixture file: %s", name)
		}

		batch = append(batch, r)
		if len(batch) == cap(batch) {
			err := hashBatch(ctx, fsys, workers, batch, h)
			batch = batch[:0]
			return err
		}

		return nil
	})
	if err != nil {
		return "", err
	}

	if err := hashBatch(ctx, fsys, workers, batch, h); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashBatch(ctx context.Context, fsys fs.FS, workers []worker, batch []record, h hash.Hash) error {
	var wg sync.WaitGroup

	for i := range min(len(workers), len(batch)) {
		wg.Go(func() {
			for j := i; j < len(batch); j += len(workers) {
				r := &batch[j]
				if !r.mode.IsRegular() {
					continue
				}

				r.content, r.err = workers[i].file(ctx, fsys, r.name)
				if r.err != nil {
					return
				}
			}
		})
	}

	wg.Wait()

	if err := ctx.Err(); err != nil {
		return err
	}

	// Saved runs use the exact bytes of fmt.Sprintf("%q %d %q\n", ...).
	var line []byte

	for _, r := range batch {
		if r.err != nil {
			return r.err
		}

		line = strconv.AppendQuote(line[:0], r.name)
		line = strconv.AppendUint(append(line, ' '), uint64(r.mode), 10)
		line = strconv.AppendQuote(append(line, ' '), r.content)
		line = append(line, '\n')
		h.Write(line)
	}

	return nil
}
