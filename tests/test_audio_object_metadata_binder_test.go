package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-av-03"
)

func bedConfig() impl.BedConfig {
	return impl.BedConfig{Channels: 8, MaxObjects: 0, MinPosition: -100, MaxPosition: 100}
}

func newBinder(t *testing.T, cfg impl.BedConfig) *impl.AudioObjectMetadataBinder {
	t.Helper()
	binder, err := impl.NewAudioObjectMetadataBinder(cfg)
	if err != nil {
		t.Fatalf("NewAudioObjectMetadataBinder() failed: %v", err)
	}
	return binder
}

func mustBind(t *testing.T, binder *impl.AudioObjectMetadataBinder, meta impl.ObjectMetadata) impl.Binding {
	t.Helper()
	binding, err := binder.Bind(meta)
	if err != nil {
		t.Fatalf("Bind(%+v) failed: %v", meta, err)
	}
	return binding
}

func TestAudioBinderValidatesConfig(t *testing.T) {
	bad := []impl.BedConfig{
		{Channels: 0, MinPosition: -100, MaxPosition: 100},
		{Channels: 8, MinPosition: 100, MaxPosition: 100},
		{Channels: 8, MinPosition: 100, MaxPosition: -100},
	}
	for _, cfg := range bad {
		if _, err := impl.NewAudioObjectMetadataBinder(cfg); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("config %+v error = %v, want ErrInvalidRequest", cfg, err)
		}
	}
	binder := newBinder(t, bedConfig())
	if got := binder.Config(); got != bedConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, bedConfig())
	}
}

func TestBindRejectsEmptyIdentifierAndBadGain(t *testing.T) {
	binder := newBinder(t, bedConfig())
	if _, err := binder.Bind(impl.ObjectMetadata{X: 0, Gain: 500}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty object id error = %v, want ErrInvalidRequest", err)
	}
	if _, err := binder.Bind(impl.ObjectMetadata{ObjectID: "obj", X: 0, Gain: 1001}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("gain over 1000 error = %v, want ErrInvalidRequest", err)
	}
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 0, Gain: 1000})
	if got := binder.Stats().Bound; got != 1 {
		t.Fatalf("Bound = %d, want 1", got)
	}
}

func TestBindAssignsChannelFromPosition(t *testing.T) {
	binder := newBinder(t, bedConfig())
	cases := []struct {
		id      string
		x       int
		channel int
	}{
		{"left", -100, 0},
		{"center", 0, 3},
		{"right", 100, 7},
		{"mid-left", -50, 1},
	}
	for _, item := range cases {
		binding := mustBind(t, binder, impl.ObjectMetadata{ObjectID: item.id, X: item.x, Y: 0, Gain: 800})
		if binding.Channel != item.channel {
			t.Fatalf("Bind(%s at %d) channel = %d, want %d", item.id, item.x, binding.Channel, item.channel)
		}
		if binding.X != item.x || binding.Gain != 800 {
			t.Fatalf("binding %+v did not keep the in-range metadata", binding)
		}
	}
}

func TestDuplicateBindIsIdempotent(t *testing.T) {
	binder := newBinder(t, bedConfig())
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: -100, Y: -20, Priority: 5, Gain: 800})
	second := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 100, Y: 30, Priority: 1, Gain: 100})
	if second.Sequence != first.Sequence || second.X != first.X || second.Y != first.Y || second.Priority != 5 || second.Gain != 800 {
		t.Fatalf("rebind = %+v, want the original %+v", second, first)
	}
	if got := binder.Stats().Bound; got != 1 {
		t.Fatalf("Bound after rebind = %d, want 1", got)
	}
}

func TestUpdateChangesMetadataAndKeepsSequence(t *testing.T) {
	binder := newBinder(t, bedConfig())
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: -100, Priority: 5, Gain: 800})
	updated, err := binder.Update(impl.ObjectMetadata{ObjectID: "obj", X: 100, Priority: 9, Gain: 400})
	if err != nil {
		t.Fatalf("Update() failed: %v", err)
	}
	if updated.Sequence != first.Sequence {
		t.Fatalf("sequence after update = %d, want %d", updated.Sequence, first.Sequence)
	}
	if updated.X != 100 || updated.Channel != 7 || updated.Priority != 9 || updated.Gain != 400 {
		t.Fatalf("updated binding = %+v, want x 100 channel 7 priority 9 gain 400", updated)
	}
	if got := binder.Stats().Bound; got != 1 {
		t.Fatalf("Bound after update = %d, want 1", got)
	}
}

func TestUpdateRejectsUnknownObjectAndBadGain(t *testing.T) {
	binder := newBinder(t, bedConfig())
	if _, err := binder.Update(impl.ObjectMetadata{ObjectID: "ghost", X: 0, Gain: 500}); !errors.Is(err, impl.ErrObjectUnknown) {
		t.Fatalf("unknown update error = %v, want ErrObjectUnknown", err)
	}
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 0, Priority: 5, Gain: 800})
	if _, err := binder.Update(impl.ObjectMetadata{ObjectID: "obj", X: 50, Priority: 1, Gain: 2000}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad gain update error = %v, want ErrInvalidRequest", err)
	}
	got, ok := binder.Binding("obj")
	if !ok || got.Sequence != first.Sequence || got.X != first.X || got.Gain != 800 {
		t.Fatalf("binding after rejected update = %+v/%v, want the original", got, ok)
	}
}

func TestReleaseRemovesBindingAndRejectsRepeat(t *testing.T) {
	binder := newBinder(t, bedConfig())
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 0, Gain: 800})
	if err := binder.Release("obj"); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	if _, ok := binder.Binding("obj"); ok {
		t.Fatal("released object still reports a binding")
	}
	if err := binder.Release("obj"); !errors.Is(err, impl.ErrObjectReleased) {
		t.Fatalf("second release error = %v, want ErrObjectReleased", err)
	}
	if err := binder.Release("ghost"); !errors.Is(err, impl.ErrObjectUnknown) {
		t.Fatalf("unknown release error = %v, want ErrObjectUnknown", err)
	}
	stats := binder.Stats()
	if stats.Bound != 0 || stats.Released != 1 {
		t.Fatalf("stats after release = %+v, want zero bound and one released", stats)
	}
}

func TestBindAfterReleaseAllocatesNewSequence(t *testing.T) {
	binder := newBinder(t, bedConfig())
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 0, Gain: 800})
	if err := binder.Release("obj"); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	second := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 50, Gain: 600})
	if second.Sequence <= first.Sequence {
		t.Fatalf("sequence after rebind = %d, want greater than %d", second.Sequence, first.Sequence)
	}
	if second.Channel != 5 {
		t.Fatalf("channel after rebind = %d, want 5", second.Channel)
	}
	stats := binder.Stats()
	if stats.Bound != 1 || stats.Released != 0 {
		t.Fatalf("stats after rebind = %+v, want one bound and no released objects", stats)
	}
}

func TestBindingsOrderByChannelThenPriority(t *testing.T) {
	binder := newBinder(t, bedConfig())
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "beta", X: -100, Priority: 1, Gain: 500})
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "alpha", X: -99, Priority: 5, Gain: 500})
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "gamma", X: 100, Priority: 100, Gain: 500})
	all := binder.Bindings()
	if len(all) != 3 {
		t.Fatalf("Bindings() length = %d, want 3", len(all))
	}
	want := []string{"alpha", "beta", "gamma"}
	for i, id := range want {
		if all[i].ObjectID != id {
			t.Fatalf("Bindings()[%d] = %q, want %q", i, all[i].ObjectID, id)
		}
	}
}

func TestChannelAccessorValidatesIndex(t *testing.T) {
	binder := newBinder(t, bedConfig())
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "beta", X: -100, Priority: 1, Gain: 500})
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "alpha", X: -99, Priority: 5, Gain: 500})
	channel, err := binder.Channel(0)
	if err != nil {
		t.Fatalf("Channel(0) failed: %v", err)
	}
	if len(channel) != 2 || channel[0].ObjectID != "alpha" || channel[1].ObjectID != "beta" {
		t.Fatalf("Channel(0) = %+v, want alpha then beta", channel)
	}
	if _, err := binder.Channel(-1); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("negative channel error = %v, want ErrChannelUnknown", err)
	}
	if _, err := binder.Channel(8); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("channel over the bed error = %v, want ErrChannelUnknown", err)
	}
	empty, err := binder.Channel(7)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty Channel(7) = %+v/%v, want no bindings", empty, err)
	}
}

func TestBindingBudgetCapsObjects(t *testing.T) {
	cfg := bedConfig()
	cfg.MaxObjects = 1
	binder := newBinder(t, cfg)
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "first", X: 0, Gain: 500})
	if _, err := binder.Bind(impl.ObjectMetadata{ObjectID: "second", X: 50, Gain: 500}); !errors.Is(err, impl.ErrBindingBudget) {
		t.Fatalf("budget error = %v, want ErrBindingBudget", err)
	}
	if _, ok := binder.Binding("second"); ok {
		t.Fatal("budget rejection still created a binding")
	}
	stats := binder.Stats()
	if stats.Bound != 1 || stats.Rejected != 1 {
		t.Fatalf("stats at budget = %+v, want one bound and one rejection", stats)
	}
}

func TestBinderStatsTrackBindAndRelease(t *testing.T) {
	binder := newBinder(t, bedConfig())
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "first", X: -100, Gain: 500})
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "second", X: 100, Gain: 500})
	if err := binder.Release("second"); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	stats := binder.Stats()
	if stats.Bound != 1 || stats.Released != 1 || stats.Clamped != 0 {
		t.Fatalf("stats = %+v, want one bound, one released and no clamps", stats)
	}
}

func TestConcurrentBindCreatesOneBinding(t *testing.T) {
	binder := newBinder(t, bedConfig())
	const workers = 32
	var wg sync.WaitGroup
	results := make(chan impl.Binding, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			binding, err := binder.Bind(impl.ObjectMetadata{ObjectID: "obj", X: index - 16, Y: 0, Priority: index, Gain: 700})
			if err != nil {
				errs <- err
				return
			}
			results <- binding
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent bind error = %v, want nil", err)
	}
	var sequence int
	for binding := range results {
		if sequence == 0 {
			sequence = binding.Sequence
		}
		if binding.Sequence != sequence {
			t.Fatalf("sequences diverged: %d vs %d", binding.Sequence, sequence)
		}
	}
	if got := binder.Stats().Bound; got != 1 {
		t.Fatalf("Bound after concurrent bind = %d, want 1", got)
	}
}

func TestSnapshotRestorePreservesBindingsAndReleasedMarks(t *testing.T) {
	binder := newBinder(t, bedConfig())
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "first", X: -100, Priority: 5, Gain: 700})
	mustBind(t, binder, impl.ObjectMetadata{ObjectID: "second", X: 100, Priority: 2, Gain: 600})
	if err := binder.Release("second"); err != nil {
		t.Fatalf("Release() failed: %v", err)
	}
	data, err := binder.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newBinder(t, bedConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if restored.Stats() != binder.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), binder.Stats())
	}
	all := restored.Bindings()
	if len(all) != 1 || all[0].ObjectID != "first" || all[0].Sequence != first.Sequence {
		t.Fatalf("restored bindings = %+v, want the first binding", all)
	}
	if err := restored.Release("second"); !errors.Is(err, impl.ErrObjectReleased) {
		t.Fatalf("restored released mark error = %v, want ErrObjectReleased", err)
	}
	third := mustBind(t, restored, impl.ObjectMetadata{ObjectID: "third", X: 0, Gain: 500})
	if third.Sequence <= first.Sequence+1 {
		t.Fatalf("third sequence = %d, want beyond the restored counter", third.Sequence)
	}
}

func TestRestoreRejectsMalformedSnapshotAndKeepsState(t *testing.T) {
	binder := newBinder(t, bedConfig())
	first := mustBind(t, binder, impl.ObjectMetadata{ObjectID: "obj", X: 0, Priority: 5, Gain: 700})
	before := binder.Stats()
	if err := binder.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := binder.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if binder.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", binder.Stats(), before)
	}
	got, ok := binder.Binding("obj")
	if !ok || got.Sequence != first.Sequence {
		t.Fatalf("binding after bad restore = %+v/%v, want the original", got, ok)
	}
}
