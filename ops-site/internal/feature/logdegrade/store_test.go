package logdegrade

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// newLogdegradeTestDB 复用 newTestDB：内存库 + 全量 Migrations（幂等）。
func newLogdegradeTestDB(t *testing.T) *sql.DB {
	return newTestDB(t)
}

func TestStore_RuleCRUD(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	id, err := s.CreateRule(ctx, Rule{
		Name: "R1", Type: TypeConsecutiveFail, ChannelID: 0, FailCount: 3, Action: ActionDisable, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRule(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "R1" || got.FailCount != 3 || !got.Enabled {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}

	got.Enabled = false
	got.FailCount = 5
	if err := s.UpdateRule(ctx, got); err != nil {
		t.Fatal(err)
	}
	enabled, _ := s.ListEnabledRules(ctx)
	if len(enabled) != 0 {
		t.Fatalf("want 0 enabled after disable, got %d", len(enabled))
	}
	all, _ := s.ListAllRules(ctx)
	if len(all) != 1 || all[0].FailCount != 5 {
		t.Fatalf("list all mismatch: %+v", all)
	}

	if err := s.DeleteRule(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetRule(ctx, id); err != sql.ErrNoRows {
		t.Fatalf("want ErrNoRows, got %v", err)
	}
}

func TestStore_EventAndDedup(t *testing.T) {
	s := NewStore(newTestDB(t))
	ctx := context.Background()
	e := Event{RuleID: 1, RuleName: "R1", ChannelID: 42, Action: ActionDisable, Threshold: 3, ActualValue: 3, CreatedAt: 1000}
	if _, err := s.InsertEvent(ctx, e); err != nil {
		t.Fatal(err)
	}

	// 去重：1000 之后有事件
	has, _ := s.HasRecentEvent(ctx, 1, "", 42, 900)
	if !has {
		t.Fatal("want recent event found")
	}
	// 冷却期外：since=1500 之后无事件
	has, _ = s.HasRecentEvent(ctx, 1, "", 42, 1500)
	if has {
		t.Fatal("want no event after cooldown")
	}
	// 不同渠道不串
	has, _ = s.HasRecentEvent(ctx, 1, "", 99, 900)
	if has {
		t.Fatal("different channel must not dedup")
	}

	events, _ := s.ListEvents(ctx, 10)
	if len(events) != 1 || events[0].ChannelID != 42 {
		t.Fatalf("list events mismatch: %+v", events)
	}
}

func TestDegradeStateLifecycle(t *testing.T) {
	db := newLogdegradeTestDB(t)
	s := NewStore(db)
	ctx := context.Background()

	require.NoError(t, s.UpsertState(ctx, DegradeState{
		RuleID: 1, StationID: "cn", ChannelID: 12, State: "degraded",
		HealthyWindows: 0, DegradedAt: 100, UpdatedAt: 100}))
	// 再次 upsert 更新 healthy_windows
	require.NoError(t, s.UpsertState(ctx, DegradeState{
		RuleID: 1, StationID: "cn", ChannelID: 12, State: "recovering",
		HealthyWindows: 2, DegradedAt: 100, UpdatedAt: 200}))

	states, err := s.ListStates(ctx)
	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, 2, states[0].HealthyWindows)
	assert.Equal(t, "recovering", states[0].State)

	require.NoError(t, s.DeleteState(ctx, 1, "cn", 12))
	states, err = s.ListStates(ctx)
	require.NoError(t, err)
	assert.Empty(t, states)
}

func TestHasRecentEventStationScoped(t *testing.T) {
	db := newLogdegradeTestDB(t)
	s := NewStore(db)
	ctx := context.Background()
	_, err := s.InsertEvent(ctx, Event{RuleID: 1, RuleName: "r", StationID: "cn",
		ChannelID: 12, Action: ActionDisable, Kind: EventKindDegrade, CreatedAt: 100})
	require.NoError(t, err)

	has, err := s.HasRecentEvent(ctx, 1, "cn", 12, 50)
	require.NoError(t, err)
	assert.True(t, has)
	// 不同站点不算命中
	has, err = s.HasRecentEvent(ctx, 1, "us", 12, 50)
	require.NoError(t, err)
	assert.False(t, has)
}
