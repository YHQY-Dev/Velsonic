package velsonic_test

import (
	"sync"
	"testing"

	"github.com/YHQY-Dev/velsonic"
)

func prepared(t *testing.T, e *velsonic.Engine, data ...float32) *velsonic.Player {
	t.Helper()
	s := &seekable{memory{[][]float32{data}, 100}}
	p, err := e.NewPlayer(s, velsonic.Options{})
	check(t, err)
	check(t, p.Prepare())
	loaded(t, p)
	return p
}

func TestChainSameBlock(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		e, d := engine(t, stereo, 8)
		a, b := prepared(t, e, 1, 2), prepared(t, e, 3, 4)
		if reverse {
			a, b = b, a
		}
		empty := prepared(t, e)
		c := prepared(t, e, 5, 6)
		check(t, a.Chain(empty))
		check(t, empty.Chain(b))
		check(t, b.Chain(c))
		check(t, a.Play())
		var block [8]float32
		check(t, d.Pull(block[:]))
		want := [8]float32{1, 2, 3, 4, 5, 6}
		if reverse {
			want = [8]float32{3, 4, 1, 2, 5, 6}
		}
		if block != want || a.Status().State == velsonic.Ended || empty.Status().State == velsonic.Ended || c.Status().Position != 0 {
			t.Fatal(block, a.Status(), c.Status())
		}
		if a.Chain(nil) != velsonic.ErrChain {
			t.Fatal("already consumed")
		}
		for i, p := range []*velsonic.Player{a, b, c} {
			if p.Status().State != velsonic.Playing {
				t.Fatal(i, p.Status())
			}
			check(t, d.Advance(1))
			if empty.Status().State != velsonic.Ended || p.Status().State != velsonic.Ended || p.Status().Position != 1 {
				t.Fatal(i, p.Status())
			}
		}
	}
}

func TestChainCancellation(t *testing.T) {
	for _, action := range []string{"disarm", "pause", "seek", "source seek", "stop", "replace", "error"} {
		t.Run(action, func(t *testing.T) {
			e, d := engine(t, stereo, 8)
			a, b, c := prepared(t, e, 1, 2), prepared(t, e, 3, 4), prepared(t, e, 5, 6)
			if action == "error" {
				a = prepared(t, e, 1, 2, 3)
			}
			check(t, a.Chain(b))
			check(t, a.Play())
			want := [4]float32{1, 2}
			switch action {
			case "disarm":
				check(t, a.Chain(nil))
			case "pause":
				check(t, b.Pause())
			case "seek":
				check(t, b.SeekFrame(8))
				loaded(t, b)
			case "source seek":
				check(t, a.SeekFrame(7))
				loaded(t, a)
				want = [4]float32{7, 9}
			case "stop":
				check(t, b.Stop())
			case "replace":
				check(t, a.Chain(c))
				want = [4]float32{1, 2, 5, 6}
			}
			var block [4]float32
			check(t, d.Pull(block[:]))
			check(t, d.Advance(2))
			if block != want || (b.Status().State != velsonic.Paused && b.Status().State != velsonic.Stopped) {
				t.Fatal(block, b.Status())
			}
			if action == "error" && a.Status().State != velsonic.Failed {
				t.Fatal(a.Status())
			}
		})
	}
}

// Queue edits racing the final submission may win or lose, but must never
// duplicate the successor, resume a stopped cursor, or affect the old tail.
func TestChainEditDuringOutput(t *testing.T) {
	e, d := engine(t, stereo, 2)
	for i := 0; i < 100; i++ {
		a, b := prepared(t, e, 1, 2), prepared(t, e, 3, 4)
		check(t, a.Chain(b))
		check(t, a.Play())
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); a.Chain(nil); a.Chain(b) }()
		go func() { defer wg.Done(); b.Pause(); b.Stop() }()
		var block [4]float32
		check(t, d.Pull(block[:]))
		wg.Wait()
		if block != [4]float32{1, 2, 3, 4} && block != [4]float32{1, 2} {
			t.Fatal(block)
		}
		check(t, d.Advance(2))
		check(t, a.Stop())
		if b.Status().State != velsonic.Stopped {
			t.Fatal(b.Status())
		}
	}
}

func TestPrepareAndChainValidation(t *testing.T) {
	e, d := engine(t, stereo, 8)
	other, _ := engine(t, stereo, 8)
	a, b := prepared(t, e, 1, 2), prepared(t, e, 3, 4)
	if a.Chain(a) != velsonic.ErrChain || a.Chain(prepared(t, other)) != velsonic.ErrChain || a.Prepare() != velsonic.ErrChain {
		t.Fatal("invalid transition accepted")
	}
	check(t, a.Play())
	if b.Chain(a) != velsonic.ErrChain {
		t.Fatal("running target")
	}
	check(t, a.Chain(b))
	var pair [2]float32
	check(t, d.Pull(pair[:]))
	check(t, d.Pull(pair[:]))
	if pair != [2]float32{3, 4} {
		t.Fatal(pair)
	}
	check(t, b.Stop())
	if b.Prepare() != velsonic.ErrStopped || b.Chain(nil) != velsonic.ErrStopped {
		t.Fatal("stopped player")
	}
	if _, err := e.NewPlayer(&memory{}, velsonic.Options{Quality: 255}); err != velsonic.ErrFormat {
		t.Fatal(err)
	}
}
