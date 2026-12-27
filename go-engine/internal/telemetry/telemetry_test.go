package telemetry

import (
	"strings"
	"testing"
	"time"

	"github.com/dev-hari1433/torrent-streamer-mobile/go-engine/internal/ringstore"
)

func TestRate(t *testing.T) {
	var r Rate
	t0 := time.Now()
	if got := r.Add(t0, 500); got != 0 {
		t.Errorf("first sample %v", got)
	}
	var got float64
	for i := 1; i <= 10; i++ {
		got = r.Add(t0.Add(time.Duration(i)*time.Second), 500+int64(i)*1000)
	}
	if got != 1000 {
		t.Errorf("steady rate %v", got)
	}
	for i := 11; i <= 14; i++ {
		got = r.Add(t0.Add(time.Duration(i)*time.Second), 10500)
	}
	if got != 0 {
		t.Errorf("rate after stopping %v", got)
	}
}

func TestMap(t *testing.T) {
	v, f, none := ringstore.PieceStatus{Present: true, Verified: true}, ringstore.PieceStatus{Present: true}, ringstore.PieceStatus{}
	w := ringstore.Range{Begin: 10, End: 17}
	if m := Map(w, 12, []ringstore.PieceStatus{none, v, v, v, f, none, none}); m.First != 10 || m.States != ".VPVFWW" {
		t.Errorf("%+v", m)
	}
	big := make([]ringstore.PieceStatus, 1000)
	for i := range 500 {
		big[i] = v
	}
	m := Map(ringstore.Range{Begin: 0, End: 1000}, 0, big)
	if len(m.States) != 256 || m.States[0] != 'P' || strings.Count(m.States, "V") != 127 || strings.Count(m.States, "W") != 128 {
		t.Errorf("%d %s", len(m.States), m.States)
	}
	if m := Map(ringstore.Range{}, 0, nil); m.States != "" {
		t.Errorf("%+v", m)
	}
}

func TestMB(t *testing.T) {
	if MB(1_550_000) != 1.6 || MB(0) != 0 {
		t.Error(MB(1_550_000))
	}
}
