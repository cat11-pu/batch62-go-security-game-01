package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch62-go-game-dev-17"
)

func newShardBalancer(cap, budget int) *impl.ZoneShardBalancer {
	return impl.NewZoneShardBalancer(impl.ShardConfig{MaxPlayersPerShard: cap, MaxMigrationsPerFrame: budget})
}

func mustShard(t *testing.T, b *impl.ZoneShardBalancer, shardID string) {
	t.Helper()
	if err := b.AddShard(shardID); err != nil {
		t.Fatalf("AddShard(%q) failed: %v", shardID, err)
	}
}

func mustJoin(t *testing.T, b *impl.ZoneShardBalancer, playerID string, frame int64) impl.Assignment {
	t.Helper()
	assignment, err := b.Join(playerID, frame)
	if err != nil {
		t.Fatalf("Join(%q) failed: %v", playerID, err)
	}
	return assignment
}

func TestAddShardValidatesAndRejectsDuplicates(t *testing.T) {
	b := newShardBalancer(4, 2)
	if err := b.AddShard(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank shard error = %v, want ErrInvalidRequest", err)
	}
	mustShard(t, b, "zone-a")
	if err := b.AddShard("zone-a"); !errors.Is(err, impl.ErrShardExists) {
		t.Fatalf("duplicate shard error = %v, want ErrShardExists", err)
	}
	view, ok := b.Shard("zone-a")
	if !ok || view.Players != 0 || view.Reserved != 0 || !view.Open || view.Offline {
		t.Fatalf("shard view = %+v/%v, want a fresh open shard", view, ok)
	}
	if _, ok := b.Shard("zone-ghost"); ok {
		t.Fatal("unknown shard reported as present")
	}
}

func TestJoinAssignsLeastLoadedShard(t *testing.T) {
	b := newShardBalancer(5, 2)
	mustShard(t, b, "zone-a")
	first := mustJoin(t, b, "player-1", 10)
	if first.ShardID != "zone-a" || first.State != impl.PlayerStateAssigned || first.Frame != 10 {
		t.Fatalf("first assignment = %+v, want zone-a", first)
	}
	mustShard(t, b, "zone-b")
	second := mustJoin(t, b, "player-2", 11)
	if second.ShardID != "zone-b" {
		t.Fatalf("second assignment = %+v, want zone-b", second)
	}
	view, ok := b.Player("player-2")
	if !ok || view.ShardID != "zone-b" {
		t.Fatalf("player view = %+v/%v, want zone-b", view, ok)
	}
	if _, ok := b.Player("player-ghost"); ok {
		t.Fatal("unknown player reported as present")
	}
}

func TestJoinRespectsCapacity(t *testing.T) {
	b := newShardBalancer(1, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	mustJoin(t, b, "player-2", 11)
	if _, err := b.Join("player-3", 12); !errors.Is(err, impl.ErrNoCapacity) {
		t.Fatalf("join beyond capacity error = %v, want ErrNoCapacity", err)
	}
	if stats := b.Stats(); stats.Players != 2 || stats.Shards != 2 {
		t.Fatalf("stats = %+v, want two shards and two players", stats)
	}
}

func TestClosedShardIsNotSelected(t *testing.T) {
	b := newShardBalancer(5, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	if err := b.SetShardOpen("zone-a", false); err != nil {
		t.Fatalf("SetShardOpen failed: %v", err)
	}
	second := mustJoin(t, b, "player-2", 11)
	if second.ShardID != "zone-b" {
		t.Fatalf("assignment = %+v, want zone-b with zone-a closed", second)
	}
	if err := b.SetShardOpen("zone-ghost", true); !errors.Is(err, impl.ErrShardNotFound) {
		t.Fatalf("unknown shard open error = %v, want ErrShardNotFound", err)
	}
	if err := b.SetShardOpen("zone-b", false); err != nil {
		t.Fatalf("closing zone-b failed: %v", err)
	}
	if _, err := b.Join("player-3", 12); !errors.Is(err, impl.ErrNoCapacity) {
		t.Fatalf("join with all shards closed error = %v, want ErrNoCapacity", err)
	}
}

func TestBeginAndCommitMigration(t *testing.T) {
	b := newShardBalancer(5, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	migration, err := b.BeginMigration("player-1", "zone-b", 20)
	if err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if migration.ReservationID == "" || migration.PlayerID != "player-1" || migration.FromShard != "zone-a" || migration.ToShard != "zone-b" || migration.State != impl.PlayerStateMigrating {
		t.Fatalf("migration = %+v, want an open zone-a to zone-b reservation", migration)
	}
	player, ok := b.Player("player-1")
	if !ok || player.State != impl.PlayerStateMigrating || player.ShardID != "zone-a" {
		t.Fatalf("player during migration = %+v/%v, want migrating on zone-a", player, ok)
	}
	target, ok := b.Shard("zone-b")
	if !ok || target.Reserved != 1 || target.Players != 0 {
		t.Fatalf("target during migration = %+v/%v, want one reservation", target, ok)
	}
	assignment, err := b.CommitMigration(migration.ReservationID, 21)
	if err != nil {
		t.Fatalf("CommitMigration failed: %v", err)
	}
	if assignment.PlayerID != "player-1" || assignment.ShardID != "zone-b" || assignment.State != impl.PlayerStateAssigned {
		t.Fatalf("committed assignment = %+v, want zone-b", assignment)
	}
	source, _ := b.Shard("zone-a")
	target, _ = b.Shard("zone-b")
	if source.Players != 0 || target.Players != 1 || target.Reserved != 0 {
		t.Fatalf("shards after commit = %+v/%+v, want empty source and one target player", source, target)
	}
	if stats := b.Stats(); stats.Migrating != 0 {
		t.Fatalf("migrating = %d, want 0", stats.Migrating)
	}
}

func TestCommitAndCancelRequireReservation(t *testing.T) {
	b := newShardBalancer(4, 2)
	mustShard(t, b, "zone-a")
	if _, err := b.CommitMigration("migration-ghost", 10); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("unknown commit error = %v, want ErrReservationNotFound", err)
	}
	if err := b.CancelMigration("migration-ghost", 11); !errors.Is(err, impl.ErrReservationNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrReservationNotFound", err)
	}
	if _, err := b.BeginMigration("player-ghost", "zone-a", 12); !errors.Is(err, impl.ErrPlayerNotFound) {
		t.Fatalf("unknown player migration error = %v, want ErrPlayerNotFound", err)
	}
}

func TestMigrateTargetFullKeepsOriginal(t *testing.T) {
	b := newShardBalancer(1, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	mustJoin(t, b, "player-2", 11)
	if _, err := b.Migrate("player-1", "zone-b", 12); !errors.Is(err, impl.ErrShardFull) {
		t.Fatalf("migration to full shard error = %v, want ErrShardFull", err)
	}
	player, ok := b.Player("player-1")
	if !ok || player.ShardID != "zone-a" || player.State != impl.PlayerStateAssigned {
		t.Fatalf("player after rejected migration = %+v/%v, want zone-a", player, ok)
	}
	source, _ := b.Shard("zone-a")
	target, _ := b.Shard("zone-b")
	if source.Players != 1 || target.Players != 1 || target.Reserved != 0 {
		t.Fatalf("shards after rejected migration = %+v/%+v, want unchanged counts", source, target)
	}
}

func TestMigrateMovesPlayerAtomically(t *testing.T) {
	b := newShardBalancer(3, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustJoin(t, b, "player-2", 11)
	mustShard(t, b, "zone-b")
	assignment, err := b.Migrate("player-1", "zone-b", 20)
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if assignment.ShardID != "zone-b" || assignment.State != impl.PlayerStateAssigned {
		t.Fatalf("assignment = %+v, want zone-b", assignment)
	}
	source, _ := b.Shard("zone-a")
	target, _ := b.Shard("zone-b")
	if source.Players != 1 || target.Players != 1 || target.Reserved != 0 {
		t.Fatalf("shards after migration = %+v/%+v, want one player each", source, target)
	}
	if player, ok := b.Player("player-2"); !ok || player.ShardID != "zone-a" {
		t.Fatalf("second player = %+v/%v, want zone-a", player, ok)
	}
}

func TestCancelMigrationKeepsOwnership(t *testing.T) {
	b := newShardBalancer(4, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	migration, err := b.BeginMigration("player-1", "zone-b", 20)
	if err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	if err := b.CancelMigration(migration.ReservationID, 21); err != nil {
		t.Fatalf("CancelMigration failed: %v", err)
	}
	player, ok := b.Player("player-1")
	if !ok || player.ShardID != "zone-a" || player.State != impl.PlayerStateAssigned {
		t.Fatalf("player after cancel = %+v/%v, want zone-a", player, ok)
	}
	target, _ := b.Shard("zone-b")
	if target.Players != 0 || target.Reserved != 0 {
		t.Fatalf("target after cancel = %+v, want no reservation", target)
	}
	if _, err := b.Migrate("player-1", "zone-b", 22); err != nil {
		t.Fatalf("migration after cancel failed: %v", err)
	}
}

func TestMergeMigratesWithinPerFrameBudget(t *testing.T) {
	b := newShardBalancer(10, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 1)
	mustJoin(t, b, "player-2", 2)
	mustJoin(t, b, "player-3", 3)
	mustShard(t, b, "zone-b")
	first, err := b.Merge("zone-a", "zone-b", 100)
	if err != nil {
		t.Fatalf("first Merge failed: %v", err)
	}
	if first.Migrated != 2 || first.Remaining != 1 || first.Done {
		t.Fatalf("first merge = %+v, want two migrated and one remaining", first)
	}
	source, _ := b.Shard("zone-a")
	if source.Players != 1 || source.Open {
		t.Fatalf("source after first merge = %+v, want closed with one player", source)
	}
	if _, err := b.Merge("zone-a", "zone-b", 100); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("same frame merge error = %v, want ErrFrameOrder", err)
	}
	second, err := b.Merge("zone-a", "zone-b", 101)
	if err != nil {
		t.Fatalf("second Merge failed: %v", err)
	}
	if second.Migrated != 1 || second.Remaining != 0 || !second.Done {
		t.Fatalf("second merge = %+v, want one migrated and done", second)
	}
	source, _ = b.Shard("zone-a")
	if !source.Offline || source.Players != 0 {
		t.Fatalf("source after merge = %+v, want offline and empty", source)
	}
	for _, playerID := range []string{"player-1", "player-2", "player-3"} {
		player, ok := b.Player(playerID)
		if !ok || player.ShardID != "zone-b" {
			t.Fatalf("player %q = %+v/%v, want zone-b", playerID, player, ok)
		}
	}
}

func TestMergeStopsWhenTargetIsFull(t *testing.T) {
	b := newShardBalancer(2, 10)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 1)
	mustJoin(t, b, "player-2", 2)
	mustShard(t, b, "zone-b")
	mustJoin(t, b, "player-3", 3)
	progress, err := b.Merge("zone-a", "zone-b", 100)
	if err != nil {
		t.Fatalf("Merge failed: %v", err)
	}
	if progress.Migrated != 1 || progress.Remaining != 1 || progress.Done {
		t.Fatalf("merge = %+v, want one migrated and one remaining", progress)
	}
	target, _ := b.Shard("zone-b")
	// zone-b was opened before player-3 joined, so it held a different player.
	if target.Players != 2 {
		t.Fatalf("target players = %d, want 2 (full)", target.Players)
	}
	source, _ := b.Shard("zone-a")
	if source.Players != 1 || source.Open {
		t.Fatalf("source = %+v, want closed with one player", source)
	}
}

func TestConcurrentJoinRespectsCapacity(t *testing.T) {
	b := newShardBalancer(1, 2)
	mustShard(t, b, "zone-a")
	mustShard(t, b, "zone-b")

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			playerID := "player-" + string(rune('a'+index))
			_, err := b.Join(playerID, 10)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	joined := 0
	full := 0
	for err := range errs {
		switch {
		case err == nil:
			joined++
		case errors.Is(err, impl.ErrNoCapacity):
			full++
		default:
			t.Fatalf("unexpected join error = %v", err)
		}
	}
	if joined != 2 || full != workers-2 {
		t.Fatalf("joined/no-capacity = %d/%d, want 2/%d", joined, full, workers-2)
	}
	total := 0
	for _, shardID := range []string{"zone-a", "zone-b"} {
		view, ok := b.Shard(shardID)
		if !ok {
			t.Fatalf("shard %q missing", shardID)
		}
		if view.Players > 1 {
			t.Fatalf("shard %q players = %d, want at most 1", shardID, view.Players)
		}
		total += view.Players
	}
	if total != 2 {
		t.Fatalf("total players = %d, want 2", total)
	}
}

func TestStatsCounters(t *testing.T) {
	b := newShardBalancer(5, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustShard(t, b, "zone-b")
	if _, err := b.Migrate("player-1", "zone-b", 20); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	mustJoin(t, b, "player-2", 21)
	if _, err := b.BeginMigration("player-2", "zone-b", 30); err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	mustShard(t, b, "zone-c")
	if _, err := b.Merge("zone-c", "zone-b", 40); err != nil {
		t.Fatalf("Merge failed: %v", err)
	}
	stats := b.Stats()
	if stats.Shards != 3 || stats.Players != 2 || stats.Migrating != 1 || stats.Merges != 1 {
		t.Fatalf("stats = %+v, want 3 shards, 2 players, 1 migrating, 1 merge", stats)
	}
}

func TestSnapshotRestorePreservesReservation(t *testing.T) {
	b := newShardBalancer(4, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	mustJoin(t, b, "player-2", 11)
	mustShard(t, b, "zone-b")
	migration, err := b.BeginMigration("player-2", "zone-b", 20)
	if err != nil {
		t.Fatalf("BeginMigration failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newShardBalancer(4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	player, ok := restored.Player("player-2")
	if !ok || player.State != impl.PlayerStateMigrating || player.ShardID != "zone-a" {
		t.Fatalf("restored player = %+v/%v, want migrating on zone-a", player, ok)
	}
	target, ok := restored.Shard("zone-b")
	if !ok || target.Reserved != 1 {
		t.Fatalf("restored target = %+v/%v, want one reservation", target, ok)
	}
	assignment, err := restored.CommitMigration(migration.ReservationID, 21)
	if err != nil {
		t.Fatalf("commit after restore failed: %v", err)
	}
	if assignment.ShardID != "zone-b" {
		t.Fatalf("assignment after restore = %+v, want zone-b", assignment)
	}
}

func TestRestoreRejectsMalformedAndStaleFrame(t *testing.T) {
	b := newShardBalancer(4, 2)
	mustShard(t, b, "zone-a")
	mustJoin(t, b, "player-1", 10)
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if player, ok := b.Player("player-1"); !ok || player.ShardID != "zone-a" {
		t.Fatalf("player after bad restore = %+v/%v, want zone-a", player, ok)
	}
	if _, err := b.Join("player-2", 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale join error = %v, want ErrFrameOrder", err)
	}
}
