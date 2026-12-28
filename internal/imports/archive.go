package imports

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"math"
	"strings"
)

// Limits for archives. Real exports with ten years of data stay far below.
const (
	MaxUpload     = 4 << 30 // in the browser, the command has no limit
	maxUnpacked   = 100 << 30
	maxRatio      = 100
	maxEntries    = 150_000
	maxDirectory  = 32 << 20 // the list of entries, which has to fit into memory
	alwaysAllowed = 64 << 20 // unpacked, for small archives that pack very well
)

// Reasons to refuse a file. Their texts are for the person who chose it.
var (
	ErrNotZip  = errors.New("this is not a complete ZIP file")
	ErrTooMuch = errors.New("this file unpacks to more than an export of health data would")
	ErrPath    = errors.New("this file has entries with names that point outside of it")
	ErrFormat  = errors.New("this file does not look like one of the exports on this page")
)

// open checks an archive from outside and returns its files. Nothing is ever unpacked to disk.
func open(r io.ReaderAt, size int64) (fs.FS, error) {
	// The reader keeps every entry in memory and does not limit their number.
	guard := &budget{r: r, left: maxDirectory}
	z, err := zip.NewReader(guard, size)
	if errors.Is(err, errBudget) {
		return nil, ErrTooMuch
	}
	if errors.Is(err, zip.ErrInsecurePath) {
		return nil, ErrPath
	}
	if err != nil {
		return nil, ErrNotZip
	}
	if len(z.File) > maxEntries {
		return nil, ErrTooMuch
	}
	limit := uint64(maxUnpacked)
	if size < maxUnpacked/maxRatio {
		limit = max(uint64(size)*maxRatio, alwaysAllowed) //nolint:gosec // a file size is not negative
	}
	var sum uint64
	for _, f := range z.File {
		// Go stops reading an entry at the size that it claims, so the claims are enough.
		if f.UncompressedSize64 > math.MaxInt64 || sum+f.UncompressedSize64 > limit {
			return nil, ErrTooMuch
		}
		sum += f.UncompressedSize64
		// Some programs on Windows write the wrong slash. Names with it could not be found.
		if name := strings.TrimSuffix(f.Name, "/"); !fs.ValidPath(name) || strings.Contains(name, `\`) {
			return nil, ErrPath
		}
	}
	guard.left = math.MaxInt64
	return z, nil
}

var errBudget = errors.New("too much to read")

// budget limits how much is read.
type budget struct {
	r    io.ReaderAt
	left int64
}

func (b *budget) ReadAt(p []byte, off int64) (int, error) {
	if b.left < math.MaxInt64 {
		if b.left -= int64(len(p)); b.left < 0 {
			return 0, errBudget
		}
	}
	return b.r.ReadAt(p, off)
}
