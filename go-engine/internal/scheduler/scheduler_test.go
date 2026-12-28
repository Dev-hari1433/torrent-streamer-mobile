package scheduler

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/anacrolix/torrent/types"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
)

func count(rs []ringstore.Range) int {
	seen := map[int]bool{}
	for _, r := range rs {
		for p := r.Begin; p < r.End; p++ {
			seen[p] = true
		}
	}
	return len(seen)
}

// The window plus anchor, trailing part and a borrowed piece must always leave the
// spare slot free, or the library requests pieces that have no slot.
func TestArrangeNeverExceedsRing(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 20000 {
		n := ringstore.MinSlots + rng.IntN(60)
		plan := ringstore.Plan{Slots: n, Trailing: max(1, n/8), Anchor: max(1, rng.IntN(n/8+1)), Spare: 1}
		begin := rng.IntN(20)
		file := ringstore.Range{Begin: begin, End: begin + n + rng.IntN(500)}
		pos := file.Begin + rng.IntN(file.End-file.Begin)
		center := file.Begin + rng.IntN(file.End-file.Begin)
		aux := rng.IntN(file.End+20) - 1
		pin := rng.IntN(file.End+1) - 1
		starting := rng.IntN(2) == 0
		l, _ := arrange(plan, file, pos, starting, aux, pin, rng.IntN(plan.Trailing+1), center)
		if got := count(l.keep()); got > n-plan.Spare {
			t.Fatalf("case %d: %d pieces kept in %d slots: %+v", i, got, n, l)
		}
		inside := slices.ContainsFunc(l.keep(), func(r ringstore.Range) bool { return r.Contains(pos) })
		if !inside {
			t.Fatalf("case %d: the piece the player wants is not kept", i)
		}
		if l.forward.End > file.End || l.trailing.Begin < file.Begin {
			t.Fatalf("case %d: window leaves the file", i)
		}
	}
}

func TestArrangeKeepsHeadWhileTailIsRead(t *testing.T) {
	plan := ringstore.Plan{Slots: 16, Trailing: 2, Anchor: 2, Spare: 1}
	file := ringstore.Range{Begin: 0, End: 100}
	l, center := arrange(plan, file, 99, true, -1, -1, 2, 0)
	if center != 0 || !l.forward.Contains(0) || l.blocking != 99 {
		t.Errorf("starting: center %d, %+v", center, l)
	}
	if p := priorities(l, 1<<20, func(int) bool { return false }); p[99] != types.PiecePriorityNow {
		t.Errorf("blocking piece has priority %v", p[99])
	}
	if l, center = arrange(plan, file, 99, false, -1, -1, 2, 0); center != 99 || l.forward != (ringstore.Range{Begin: 99, End: 100}) {
		t.Errorf("after start: center %d, %+v", center, l)
	}
}

func TestPrioritiesFollowTheFirstMissingPiece(t *testing.T) {
	l := layout{forward: ringstore.Range{Begin: 10, End: 30}, blocking: 10}
	got := priorities(l, 16<<20, func(p int) bool { return p < 13 })
	want := map[int]types.PiecePriority{
		10: types.PiecePriorityNormal, 12: types.PiecePriorityNormal,
		13: types.PiecePriorityNow, 14: types.PiecePriorityNext,
		15: types.PiecePriorityReadahead, 16: types.PiecePriorityHigh,
		20: types.PiecePriorityHigh, 21: types.PiecePriorityNormal,
	}
	for p, w := range want {
		if got[p] != w {
			t.Errorf("piece %d: %v, want %v", p, got[p], w)
		}
	}
}

// Late blocks of the next 16 MiB are requested again, but never of more than a quarter of the window.
func TestSmallPiecesGetAWiderUrgentBand(t *testing.T) {
	none := func(int) bool { return false }
	for _, c := range []struct{ window, urgent int }{{132, 17}, {32, 9}} {
		got := 0
		for _, p := range priorities(layout{forward: ringstore.Range{End: c.window}}, 1<<20, none) {
			if p >= types.PiecePriorityReadahead {
				got++
			}
		}
		if got != c.urgent {
			t.Errorf("window of %d: %d urgent pieces, want %d", c.window, got, c.urgent)
		}
	}
}

type fakePieces struct {
	log   []string
	prios map[int]types.PiecePriority
}

func (f *fakePieces) SetPriority(i int, p types.PiecePriority) {
	f.log = append(f.log, fmt.Sprintf("prio %d %d", i, p))
	if f.prios[i] = p; p == types.PiecePriorityNone {
		delete(f.prios, i)
	}
}
func (f *fakePieces) Refresh(i int) { f.log = append(f.log, fmt.Sprintf("refresh %d", i)) }
func (f *fakePieces) Forget(i int)  { f.log = append(f.log, fmt.Sprintf("forget %d", i)) }
func (f *fakePieces) Hold()         {}
func (f *fakePieces) Release()      {}

func newTest(t *testing.T, plan ringstore.Plan, pieces int) (*Scheduler, *fakePieces, *[]Update) {
	t.Helper()
	store := ringstore.New()
	if err := store.Activate(plan, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Deactivate(time.Second) })
	f := &fakePieces{prios: map[int]types.PiecePriority{}}
	var updates []Update
	s := New(Config{Store: store, Pieces: f, Plan: plan, File: ringstore.Range{End: pieces},
		OnUpdate: func(u Update) { updates = append(updates, u) }})
	return s, f, &updates
}

func TestPassMovesPriorities(t *testing.T) {
	plan := ringstore.Plan{Mode: ringstore.ModeRAM, PieceLength: 16 << 10, Slots: 10, Trailing: 1, Anchor: 1, Spare: 1}
	s, f, updates := newTest(t, plan, 100)
	s.pass()
	if len(f.prios) != 8 || f.prios[0] != types.PiecePriorityNow || f.prios[99] == 0 {
		t.Fatalf("first pass: %v", f.prios)
	}
	f.log = nil
	s.pass()
	if len(f.log) != 0 {
		t.Errorf("an unchanged window caused %v", f.log)
	}
	s.SetPosition(50)
	s.ReleaseAnchor()
	s.pass()
	if len(f.prios) != 8 || f.prios[50] != types.PiecePriorityNow || f.prios[0] != 0 || f.prios[99] != 0 {
		t.Errorf("after a jump: %v", f.prios)
	}
	if u := (*updates)[len(*updates)-1]; u.Piece != 50 || u.Blocking != 50 || u.Starting || u.Window != (ringstore.Range{Begin: 49, End: 58}) {
		t.Errorf("%+v", u)
	}
	s.Shrink(5)
	s.pass()
	if len(f.prios) != 3 {
		t.Errorf("after shrinking: %v", f.prios)
	}
}

// The player gets the index at the end of the file again at every jump.
func TestIndexPieceIsKept(t *testing.T) {
	plan := ringstore.Plan{Mode: ringstore.ModeRAM, PieceLength: 16 << 10, Slots: 12, Trailing: 1, Anchor: 2, Spare: 1}
	s, f, _ := newTest(t, plan, 100)
	s.pass()
	s.SetPosition(98)
	s.pass()
	s.SetPosition(0)
	s.ReleaseAnchor()
	s.pass()
	s.SetPosition(50)
	f.log = nil
	s.pass()
	if f.prios[98] == 0 || f.prios[99] != 0 || len(f.prios) != 10 {
		t.Errorf("after a jump: %v", f.prios)
	}
	if !slices.Contains(f.log, "forget 50") || slices.Contains(f.log, "forget 98") {
		t.Errorf("only new pieces may lose their blocks: %v", f.log)
	}
	s.Shrink(ringstore.MinSlots)
	s.pass()
	if f.prios[98] != 0 || f.prios[50] == 0 {
		t.Errorf("a small ring has no room for it: %v", f.prios)
	}
}

func TestPositionIsClampedAndCoalesced(t *testing.T) {
	plan := ringstore.Plan{Mode: ringstore.ModeRAM, PieceLength: 16 << 10, Slots: 10, Trailing: 1, Anchor: 1, Spare: 1}
	s, _, updates := newTest(t, plan, 100)
	s.ReleaseAnchor()
	for i := range 1000 {
		s.SetPosition(i)
	}
	if len(s.wake) != 1 {
		t.Errorf("%d wakes queued", len(s.wake))
	}
	s.pass()
	if u := (*updates)[0]; u.Piece != 99 {
		t.Errorf("%+v", u)
	}
}

// On a phone that changes networks, everything stops for a moment.
func TestSilentPeers(t *testing.T) {
	for name, tc := range map[string]struct {
		speed   int64 // of the other peer
		latency time.Duration
		held    time.Duration
		want    int
	}{
		"silent while another delivers":   {100, 0, 800 * time.Millisecond, 1},
		"silent like the other":           {0, 0, 800 * time.Millisecond, 0},
		"asked a moment ago":              {100, 0, 600 * time.Millisecond, 0},
		"far away, so it needs more time": {100, 400 * time.Millisecond, 800 * time.Millisecond, 0},
	} {
		t.Run(name, func(t *testing.T) {
			var s SlowPeers[string]
			now := time.Now()
			var got []string
			for i := range int64(5) {
				got = s.Check(now.Add(time.Duration(i)*200*time.Millisecond), []Peer[string]{
					{"good", 50 + tc.speed*i, tc.held, 0}, {"dead", 0, tc.held, tc.latency},
				})
			}
			if len(got) != tc.want {
				t.Errorf("closed %v", got)
			}
		})
	}
}

func TestSlowPeers(t *testing.T) {
	const long = 10 * time.Second
	type peers = []Peer[string]
	for name, tc := range map[string]struct {
		at   func(sec int64) peers
		want []string // closed at second 3
	}{
		"never delivered":               {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"dead", 0, long, 0}} }, []string{"dead"}},
		"delivered once, then stopped":  {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"dead", 50, long, 0}} }, []string{"dead"}},
		"far slower than the best":      {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"slow", 10 * s, long, 0}} }, []string{"slow"}},
		"about as fast":                 {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"ok", 40 * s, long, 0}} }, nil},
		"owes nothing":                  {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"idle", 0, 0, 0}} }, nil},
		"owes since a moment":           {func(s int64) peers { return peers{{"good", 100 * s, 0, 0}, {"new", 0, time.Second / 2, 0}} }, nil},
		"nobody has delivered":          {func(s int64) peers { return peers{{"a", 0, long, 0}, {"b", 0, long, 0}} }, nil},
		"the only one that ever worked": {func(s int64) peers { return peers{{"a", 70, long, 0}, {"b", 0, 0, 0}} }, nil},
		"keeps one of two stopped":      {func(s int64) peers { return peers{{"a", 70, long, 0}, {"b", 90, long, 0}} }, []string{"a"}},
		"two at most": {func(s int64) peers {
			return peers{{"good", 9 * s, 0, 0}, {"a", 0, long, 0}, {"b", 0, long, 0}, {"c", 0, long, 0}}
		}, []string{"a", "b"}},
	} {
		t.Run(name, func(t *testing.T) {
			var s SlowPeers[string]
			now := time.Now()
			var got []string
			for sec := range int64(4) {
				got = s.Check(now.Add(time.Duration(sec)*time.Second), tc.at(sec+1))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("closed %v, want %v", got, tc.want)
			}
		})
	}
}
