package query

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/billyham07/harness-observer/internal/model"
	"github.com/billyham07/harness-observer/internal/store"
)

func TestQuerySessionsAggregationSearchPagingAndCost(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "sessions.duckdb"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	base := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	turns := []model.Turn{
		{
			Timestamp: base, Harness: "pi", Client: "pi", Provider: "openai", Model: "priced-a",
			ReasoningEffort: "high", Project: "alpha", CWD: `C:\work\alpha`, SessionID: "pi-sess-1",
			RecordID: "pi:1", EventKind: "assistant", ToolCalls: 2, ToolErrors: 0,
			Usage:      model.NewSplitUsage(100, 40, 200, 0, 10, nil, model.UsageObserved),
			SourceFile: `C:\sessions\pi-1.jsonl`, SourceLine: 1,
		},
		{
			Timestamp: base.Add(2 * time.Minute), Harness: "pi", Client: "pi", Provider: "openai", Model: "priced-a",
			ReasoningEffort: "high", Project: "alpha", CWD: `C:\work\alpha`, SessionID: "pi-sess-1",
			SessionTitle: "重构 WAL 增量同步",
			RecordID:     "pi:2", EventKind: "assistant", ToolCalls: 1, ToolErrors: 1,
			Usage:      model.NewSplitUsage(50, 20, 300, 0, 5, nil, model.UsageObserved),
			SourceFile: `C:\sessions\pi-1.jsonl`, SourceLine: 2,
		},
		{
			Timestamp: base.Add(5 * time.Minute), Harness: "antigravity-cli", Client: "Antigravity CLI",
			Provider: "google", Model: "unpriced-z", ReasoningEffort: "low",
			Project: "beta", CWD: `C:\work\beta`, GitBranch: "feat/sessions", SessionID: "ag-sess-2",
			SessionTitle: "排查模型广场总数",
			RecordID:     "ag:1", EventKind: "assistant", ToolCalls: 3, ToolErrors: 0,
			Usage:      model.NewSplitUsage(500, 100, 1000, 0, 20, nil, model.UsageObserved),
			SourceFile: `C:\agy\ag-sess-2.db`, SourceLine: 3,
		},
		{
			Timestamp: base.Add(time.Minute), Harness: "codex-cli", Client: "codex_cli_rs",
			Provider: "openai", Model: "priced-a", Project: "gamma", CWD: `C:\work\gamma`,
			SessionID: "codex-untitled", RecordID: "cx:1", EventKind: "assistant",
			Usage:      model.NewSplitUsage(10, 5, 0, 0, 0, nil, model.UsageObserved),
			SourceFile: `C:\codex\cx.jsonl`, SourceLine: 1,
		},
	}
	if _, err := db.InsertTurns(context.Background(), turns); err != nil {
		t.Fatal(err)
	}

	page, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{PageSize: 10}, testPricer(t))
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Rows) != 3 {
		t.Fatalf("got total=%d len=%d, want 3", page.Total, len(page.Rows))
	}
	// Default sort is most recent first.
	if page.Rows[0].SessionID != "ag-sess-2" || page.Rows[1].SessionID != "pi-sess-1" || page.Rows[2].SessionID != "codex-untitled" {
		t.Fatalf("unexpected order: %+v", page.Rows)
	}
	// Pi session should aggregate both turns and carry the title from turn 2.
	piRow := page.Rows[1]
	if piRow.Turns != 2 || piRow.ObservedTokens != 710 || piRow.ToolCalls != 3 || piRow.ToolErrors == nil || *piRow.ToolErrors != 1 {
		t.Fatalf("unexpected pi session aggregation: %+v", piRow)
	}
	if piRow.SessionTitle == nil || *piRow.SessionTitle != "重构 WAL 增量同步" {
		t.Fatalf("expected title from turn 2 / agent_sessions, got %+v", piRow.SessionTitle)
	}
	if piRow.EstimatedCostUSD == nil || *piRow.EstimatedCostUSD <= 0 {
		t.Fatalf("expected priced pi session cost, got %+v", piRow.EstimatedCostUSD)
	}
	// Unpriced session keeps EstimatedCostUSD nil (never 0).
	if page.Rows[0].EstimatedCostUSD != nil {
		t.Fatalf("unpriced session must keep cost nil, got %v", *page.Rows[0].EstimatedCostUSD)
	}
	// Search by Chinese title, cwd path, git branch, and session ID.
	for _, term := range []string{"WAL 增量", `work\alpha`, "pi-sess-1"} {
		res, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{Filter: Filter{Search: term}}, nil)
		if err != nil || res.Total != 1 || res.Rows[0].SessionID != "pi-sess-1" {
			t.Fatalf("search %q failed: err=%v total=%d", term, err, res.Total)
		}
	}
	brRes, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{Filter: Filter{Search: "feat/sessions"}}, nil)
	if err != nil || brRes.Total != 1 || brRes.Rows[0].SessionID != "ag-sess-2" {
		t.Fatalf("branch search failed: err=%v total=%d", err, brRes.Total)
	}
	// TitledOnly excludes codex-untitled.
	titled, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{TitledOnly: true}, nil)
	if err != nil || titled.Total != 2 {
		t.Fatalf("titled_only got %d, want 2 (err=%v)", titled.Total, err)
	}
	// Sort by tokens puts ag-sess-2 (1600) first.
	byTok, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{Sort: SessionSortTokens}, nil)
	if err != nil || byTok.Rows[0].SessionID != "ag-sess-2" {
		t.Fatalf("sort by tokens failed: %v %+v", err, byTok.Rows)
	}
	// Correlated hierarchy filter still applies cleanly, while HarnessCounts
	// preserves full counts across all harnesses under the rest of the filter.
	effort := "high"
	hier, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{
		Filter: Filter{Selection: []Tuple{{Harness: "pi", Effort: &effort}}},
	}, nil)
	if err != nil || hier.Total != 1 || hier.Rows[0].SessionID != "pi-sess-1" {
		t.Fatalf("hierarchy filter on sessions failed: err=%v total=%d", err, hier.Total)
	}
	if len(hier.HarnessCounts) != 3 {
		t.Fatalf("expected all 3 harnesses in HarnessCounts under selection, got %+v", hier.HarnessCounts)
	}

	// Pagination returns 1 row per page, yet HarnessCounts spans all pages.
	paged, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{Page: 1, PageSize: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if paged.Total != 3 || paged.Pages != 3 || len(paged.Rows) != 1 {
		t.Fatalf("unexpected paginated sessions: total=%d pages=%d rows=%d", paged.Total, paged.Pages, len(paged.Rows))
	}
	if len(paged.HarnessCounts) != 3 {
		t.Fatalf("expected HarnessCounts across all pages, got %+v", paged.HarnessCounts)
	}
	var sum int64
	for _, hc := range paged.HarnessCounts {
		sum += hc.Sessions
	}
	if sum != paged.Total {
		t.Fatalf("HarnessCounts sum=%d != total=%d (%+v)", sum, paged.Total, paged.HarnessCounts)
	}

	// TitledOnly + Selection narrows HarnessCounts by TitledOnly (2 harnesses)
	// while still ignoring Selection even when the selected harness has 0 rows.
	stale, err := QuerySessions(context.Background(), db.SQL(), SessionQuery{
		TitledOnly: true,
		Filter:     Filter{Selection: []Tuple{{Harness: "codex-cli"}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stale.Total != 0 || stale.Empty == nil {
		t.Fatalf("expected 0 titled codex-cli sessions, got total=%d empty=%+v", stale.Total, stale.Empty)
	}
	if len(stale.HarnessCounts) != 2 {
		t.Fatalf("expected 2 titled harnesses in HarnessCounts despite 0-row selection, got %+v", stale.HarnessCounts)
	}
}
