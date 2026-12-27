package ringstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var (
	// ErrNoMemory means the RAM ring could not be mapped.
	ErrNoMemory = errors.New("could not map the ring")
	// ErrNoSpace means the disk ring could not be reserved.
	ErrNoSpace = errors.New("not enough free storage for the ring")
)

// CacheDirName is the directory below the app's cache directory that DISK mode uses.
const CacheDirName = "torrent_stream"

// backing is raw slot memory. Offsets are always inside one slot. Callers guarantee
// that nothing uses the backing after close.
type backing interface {
	readAt(b []byte, slot int, off int64) error
	writeAt(b []byte, slot int, off int64) error
	// release returns the slot's memory or disk blocks to the system. Content is lost.
	release(slot int) error
	close() error
}

func roundToPage(n int64) int64 {
	page := int64(os.Getpagesize())
	return (n + page - 1) / page * page
}

func newBacking(plan Plan, cacheDir string) (backing, error) {
	stride := roundToPage(plan.PieceLength)
	if plan.Mode == ModeDisk {
		return newDiskBacking(cacheDir, stride, plan.Slots, unix.Fallocate)
	}
	return newRAMBacking(stride, plan.Slots)
}

// ramBacking is one anonymous mapping outside the Go heap, so the garbage collector
// neither scans it nor counts it for pacing.
type ramBacking struct {
	mem    []byte
	stride int64
}

func newRAMBacking(stride int64, slots int) (*ramBacking, error) {
	mem, err := unix.Mmap(-1, 0, int(stride*int64(slots)),
		unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoMemory, err)
	}
	return &ramBacking{mem: mem, stride: stride}, nil
}

func (r *ramBacking) at(slot int, off int64) []byte {
	start := int64(slot) * r.stride
	return r.mem[start+off : start+r.stride]
}

func (r *ramBacking) readAt(b []byte, slot int, off int64) error {
	copy(b, r.at(slot, off))
	return nil
}

func (r *ramBacking) writeAt(b []byte, slot int, off int64) error {
	copy(r.at(slot, off), b)
	return nil
}

func (r *ramBacking) release(slot int) error {
	return unix.Madvise(r.at(slot, 0), unix.MADV_DONTNEED)
}

func (r *ramBacking) close() error { return unix.Munmap(r.mem) }

// diskBacking is one fixed-size file that is unlinked as soon as it is open. The
// kernel frees its blocks when the descriptor closes, even if the process is killed.
type diskBacking struct {
	f      *os.File
	stride int64
}

type fallocateFunc func(fd int, mode uint32, off, length int64) error

func newDiskBacking(cacheDir string, stride int64, slots int, fallocate fallocateFunc) (_ *diskBacking, err error) {
	dir := filepath.Join(cacheDir, CacheDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating ring directory: %w", err)
	}
	f, err := os.CreateTemp(dir, "ring-*")
	if err != nil {
		return nil, fmt.Errorf("creating ring file: %w", err)
	}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	if err := os.Remove(f.Name()); err != nil {
		return nil, fmt.Errorf("unlinking ring file: %w", err)
	}
	if err := reserve(f, stride*int64(slots), fallocate); err != nil {
		return nil, err
	}
	return &diskBacking{f: f, stride: stride}, nil
}

// reserve sizes the file without writing to it.
func reserve(f *os.File, size int64, fallocate fallocateFunc) error {
	fd := int(f.Fd())
	err := fallocate(fd, 0, 0, size)
	for errors.Is(err, unix.EINTR) {
		err = fallocate(fd, 0, 0, size)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSPC):
		return fmt.Errorf("%w: %w", ErrNoSpace, err)
	case !errors.Is(err, unix.EOPNOTSUPP) && !errors.Is(err, unix.ENOSYS):
		return fmt.Errorf("reserving ring file: %w", err)
	}
	// A sparse file reserves nothing, so check now rather than fail during playback.
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return fmt.Errorf("checking free space: %w", err)
	}
	if int64(st.Bavail)*int64(st.Bsize) < size {
		return ErrNoSpace
	}
	if err := unix.Ftruncate(fd, size); err != nil {
		return fmt.Errorf("sizing ring file: %w", err)
	}
	return nil
}

func (d *diskBacking) readAt(b []byte, slot int, off int64) error {
	_, err := d.f.ReadAt(b, int64(slot)*d.stride+off)
	return err
}

func (d *diskBacking) writeAt(b []byte, slot int, off int64) error {
	_, err := d.f.WriteAt(b, int64(slot)*d.stride+off)
	return err
}

func (d *diskBacking) release(slot int) error {
	err := unix.Fallocate(int(d.f.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE,
		int64(slot)*d.stride, d.stride)
	if errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS) {
		return nil // The space stays reserved until the ring closes.
	}
	return err
}

func (d *diskBacking) close() error { return d.f.Close() }

// CleanStaleCache removes whatever an earlier process left in the ring directory.
func CleanStaleCache(cacheDir string) error {
	if cacheDir == "" {
		return errors.New("empty cache directory")
	}
	return os.RemoveAll(filepath.Join(cacheDir, CacheDirName))
}
