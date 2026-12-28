// Package ringstore implements a fixed-size, piece-granular torrent storage.
//
// See docs/ARCHITECTURE.md section 5. Comments of the form "S1" to "S9" refer to
// the storage rules in section 5.5.
package ringstore

import (
	"errors"
	"math"
)

// Mode says where ring slots live.
type Mode string

const (
	ModeRAM  Mode = "RAM"
	ModeDisk Mode = "DISK"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30

	// MinSlots is the smallest ring that can stream: one behind, the playhead, two
	// ahead and one spare.
	MinSlots = 5

	minAvailForRAM = 3 * gib / 2
	maxRAMRing     = 350 * mib
	// On phones with plenty of memory, for films from bigFile on.
	bigRAMRing    = 512 * mib
	bigFile       = int64(25_000_000_000)
	bigTotal      = int64(7_000_000_000) // What a phone sold with 8 GB reports.
	bigAvail      = 3 * gib
	smallDiskRing = 200 * mib
	maxDiskRing   = 250 * mib
	// Torrents with huge pieces need MinSlots of them, whatever that takes. They stay in memory
	// only if this many such rings would fit.
	hugeRingShare = 4
	hugeRing      = 4 * gib
)

var (
	// ErrPieceTooLarge means that MinSlots pieces would take more than hugeRing.
	ErrPieceTooLarge = errors.New("piece length too large for the ring")
	errBadPlanInput  = errors.New("file size and piece length must be positive")
)

// Memory is what the platform measured before the stream starts.
type Memory struct {
	AvailBytes        int64
	TotalBytes        int64 // 0 if unknown
	LowMemory         bool
	LowRAMDevice      bool
	LastExitWasMemory bool
	// Force overrides the automatic choice when not empty.
	Force Mode
}

// Plan is the division of the ring for one file.
type Plan struct {
	Mode        Mode
	PieceLength int64
	Slots       int // N
	Trailing    int // T
	Anchor      int // A, while starting
	Spare       int // E
	// WholeFile is set when every piece of the file fits, so nothing is ever evicted.
	WholeFile bool
}

// RingBytes is the size of the ring.
func (p Plan) RingBytes() int64 { return int64(p.Slots) * p.PieceLength }

// Forward is the number of pieces from the playhead onwards that fit beside the
// trailing window and `anchor` anchored pieces.
func (p Plan) Forward(anchor int) int {
	return max(1, p.Slots-p.Trailing-anchor-p.Spare)
}

// WithSlots returns the plan after the ring has shrunk to n slots.
func (p Plan) WithSlots(n int) Plan {
	if n >= p.Slots {
		return p
	}
	p.Slots = n
	p.WholeFile = false
	p.Trailing = trailingFor(n)
	p.Anchor = min(p.Anchor, 1)
	return p
}

// SlotsUnder returns how many slots to keep when the system runs short of memory. Rings on disk
// do not take any.
func (p Plan) SlotsUnder(critical bool) int {
	switch {
	case critical:
		return min(p.Slots, MinSlots)
	case p.Mode == ModeRAM && p.RingBytes() > maxRAMRing:
		return max(MinSlots, int(maxRAMRing/p.PieceLength))
	}
	return p.Slots
}

// NewPlan sizes the ring. spanPieces is the number of torrent pieces that the file
// touches, which can exceed fileBytes/pieceLength when the file starts mid-piece.
func NewPlan(fileBytes, pieceLength int64, spanPieces int, mem Memory) (Plan, error) {
	if fileBytes <= 0 || pieceLength <= 0 || spanPieces <= 0 {
		return Plan{}, errBadPlanInput
	}
	mode := mem.Force
	if mode == "" {
		mode = ModeDisk
		if mem.AvailBytes >= minAvailForRAM && !mem.LowMemory && !mem.LowRAMDevice && !mem.LastExitWasMemory {
			mode = ModeRAM
		}
	}
	least := MinSlots * pieceLength
	if least > hugeRing {
		return Plan{}, ErrPieceTooLarge
	}
	if mode == ModeRAM && least > maxRAMRing && mem.AvailBytes < hugeRingShare*least {
		mode = ModeDisk
	}
	target := ramTarget(fileBytes)
	if fileBytes >= bigFile && mem.TotalBytes >= bigTotal && mem.AvailBytes >= bigAvail {
		target = bigRAMRing
	}
	if mode == ModeDisk {
		target = smallDiskRing
		if fileBytes >= 20*gib {
			target = maxDiskRing
		}
	}
	if whole := int64(spanPieces + 1); whole <= target/pieceLength {
		return Plan{
			Mode: mode, PieceLength: pieceLength, Slots: int(whole),
			Spare: 1, WholeFile: true,
		}, nil
	}
	n := int(max(target, least) / pieceLength)
	tail := int(math.Ceil(0.02 * float64(fileBytes) / float64(pieceLength)))
	return Plan{
		Mode: mode, PieceLength: pieceLength, Slots: n,
		Trailing: trailingFor(n),
		Anchor:   max(1, min(tail, n/8)),
		Spare:    1,
	}, nil
}

func trailingFor(n int) int { return max(1, int(math.Round(0.125*float64(n)))) }

func ramTarget(size int64) int64 {
	lerp := func(lo, hi, from, to int64) int64 {
		f := float64(size-lo) / float64(hi-lo)
		return from + int64(f*float64(to-from))
	}
	switch {
	case size < gib:
		return 64 * mib
	case size < 4*gib:
		return lerp(gib, 4*gib, 64*mib, 96*mib)
	case size < 20*gib:
		return lerp(4*gib, 20*gib, 96*mib, 250*mib)
	case size <= 80*gib:
		return lerp(20*gib, 80*gib, 250*mib, 350*mib)
	default:
		return maxRAMRing
	}
}
