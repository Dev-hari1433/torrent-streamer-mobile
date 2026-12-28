package ringstore

import (
	"errors"
	"testing"
)

const kib = int64(1) << 10

func span(size, pl int64) int { return int((size + pl - 1) / pl) }

// The examples table in ARCHITECTURE section 5.2.
func TestPlanExamples(t *testing.T) {
	big := Memory{AvailBytes: 3 * gib}
	low := Memory{AvailBytes: gib}
	flagship := Memory{AvailBytes: 4 * gib, TotalBytes: 7_600_000_000}
	for _, c := range []struct {
		name          string
		size, pl      int64
		mem           Memory
		mode          Mode
		n, trail, fwd int
		whole         bool
	}{
		{"2 MB clip", 2_000_000, 32 * kib, big, ModeRAM, 63, 0, 62, true},
		{"700 MB", 700_000_000, mib, big, ModeRAM, 64, 8, 55, false},
		{"4 GiB", 4 * gib, 4 * mib, big, ModeRAM, 24, 3, 20, false},
		{"20 GiB", 20 * gib, 16 * mib, big, ModeRAM, 15, 2, 12, false},
		{"80 GiB, 16 MiB", 80 * gib, 16 * mib, big, ModeRAM, 21, 3, 17, false},
		{"80 GiB, 32 MiB", 80 * gib, 32 * mib, big, ModeRAM, 10, 1, 8, false},
		{"100 GiB", 100 * gib, 16 * mib, big, ModeRAM, 21, 3, 17, false},
		{"low RAM", 80 * gib, 32 * mib, low, ModeDisk, 7, 1, 5, false},
		{"64 MiB pieces", 80 * gib, 64 * mib, big, ModeRAM, 5, 1, 3, false},
		{"8 GB phone, 30 GB", 30e9, 16 * mib, flagship, ModeRAM, 32, 4, 27, false},
		{"8 GB phone, 120 GB", 120e9, 32 * mib, flagship, ModeRAM, 16, 2, 13, false},
		{"8 GB phone, 1 TB", 1000e9, 64 * mib, flagship, ModeRAM, 8, 1, 6, false},
		{"8 GB phone, 10 GiB", 10 * gib, 4 * mib, flagship, ModeRAM, 38, 5, 32, false},
		{"8 GB phone, little free", 30e9, 16 * mib, Memory{AvailBytes: 2 * gib, TotalBytes: 7_600_000_000}, ModeRAM, 16, 2, 13, false},
		{"128 MiB pieces", 200 * gib, 128 * mib, flagship, ModeRAM, 5, 1, 3, false},
		{"128 MiB pieces, little free", 200 * gib, 128 * mib, Memory{AvailBytes: 2 * gib}, ModeDisk, 5, 1, 3, false},
		{"64 MiB pieces, low RAM", 80 * gib, 64 * mib, low, ModeDisk, 5, 1, 3, false},
	} {
		p, err := NewPlan(c.size, c.pl, span(c.size, c.pl), c.mem)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if p.Mode != c.mode || p.Slots != c.n || p.Trailing != c.trail || p.Forward(0) != c.fwd || p.WholeFile != c.whole {
			t.Errorf("%s: got %+v forward %d", c.name, p, p.Forward(0))
		}
		if limit := map[Mode]int64{ModeRAM: bigRAMRing, ModeDisk: maxDiskRing}[p.Mode]; p.RingBytes() > max(limit, MinSlots*c.pl) {
			t.Errorf("%s: ring %d over limit", c.name, p.RingBytes())
		}
		if used := p.Trailing + p.Anchor + p.Spare + p.Forward(p.Anchor); used > p.Slots {
			t.Errorf("%s: %d slots used of %d", c.name, used, p.Slots)
		}
	}
}

func TestPlanRefusals(t *testing.T) {
	for _, mode := range []Mode{"", ModeRAM, ModeDisk} {
		if _, err := NewPlan(80*gib, gib, 80, Memory{AvailBytes: 64 * gib, Force: mode}); !errors.Is(err, ErrPieceTooLarge) {
			t.Errorf("1 GiB pieces, %q: %v", mode, err)
		}
	}
	if _, err := NewPlan(0, mib, 0, Memory{}); err == nil {
		t.Error("empty file accepted")
	}
}

func TestSlotsUnderPressure(t *testing.T) {
	for _, c := range []struct {
		name           string
		plan           Plan
		high, critical int
	}{
		{"usual ring", Plan{Mode: ModeRAM, PieceLength: 16 * mib, Slots: 21}, 21, 5},
		{"big ring", Plan{Mode: ModeRAM, PieceLength: 16 * mib, Slots: 32}, 21, 5},
		{"huge pieces", Plan{Mode: ModeRAM, PieceLength: 128 * mib, Slots: 5}, 5, 5},
		{"on disk", Plan{Mode: ModeDisk, PieceLength: 32 * mib, Slots: 7}, 7, 5},
	} {
		if h, x := c.plan.SlotsUnder(false), c.plan.SlotsUnder(true); h != c.high || x != c.critical {
			t.Errorf("%s: %d and %d", c.name, h, x)
		}
	}
}

func TestModeChoice(t *testing.T) {
	ok := Memory{AvailBytes: 3 * gib / 2}
	for _, c := range []struct {
		name string
		edit func(*Memory)
		want Mode
	}{
		{"enough", func(*Memory) {}, ModeRAM},
		{"just under", func(m *Memory) { m.AvailBytes-- }, ModeDisk},
		{"low memory", func(m *Memory) { m.LowMemory = true }, ModeDisk},
		{"low RAM device", func(m *Memory) { m.LowRAMDevice = true }, ModeDisk},
		{"killed before", func(m *Memory) { m.LastExitWasMemory = true }, ModeDisk},
		{"forced", func(m *Memory) { m.AvailBytes, m.Force = 0, ModeRAM }, ModeRAM},
	} {
		m := ok
		c.edit(&m)
		if p, err := NewPlan(4*gib, mib, 4096, m); err != nil || p.Mode != c.want {
			t.Errorf("%s: %v %v", c.name, p.Mode, err)
		}
	}
}
