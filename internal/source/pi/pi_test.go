package pi

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/billyham07/harness-observer/internal/model"
	"github.com/billyham07/harness-observer/internal/source"
)

func TestOMPCollectsNormalizedUsageAndDeduplicatesResponse(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"session","id":"s1","cwd":"C:/work/demo"}
{"type":"message","id":"m1","parentId":"u1","timestamp":"2026-08-20T10:00:00Z","message":{"role":"assistant","model":"claude-opus-4-1","provider":"anthropic","responseId":"r1","usage":{"input":100,"output":20,"cacheRead":80,"cacheWrite":5,"totalTokens":205,"cost":{"total":0.0123}},"content":[{"type":"toolCall","name":"bash"}]}}
{"type":"message","id":"m2","parentId":"u1","timestamp":"2026-08-20T10:00:01Z","message":{"role":"assistant","model":"claude-opus-4-1","provider":"anthropic","responseId":"r1","usage":{"input":100,"output":20,"cacheRead":80,"cacheWrite":5,"totalTokens":205,"cost":{"total":0.0123}},"content":[]}}
`
	if err := os.WriteFile(filepath.Join(project, "s1.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := New("omp", root).Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Harness != "omp" || r.Provider != "anthropic" || r.Model != "claude-opus-4-1" {
		t.Fatalf("unexpected identity: %+v", r)
	}
	if r.Usage.InputTokens != 100 || r.Usage.OutputTokens != 20 || r.Usage.CacheReadTokens != 80 || r.Usage.CacheWriteTokens != 5 || r.Usage.PromptTokens != 185 {
		t.Fatalf("unexpected usage: %+v", r.Usage)
	}
	if r.Usage.Semantics != model.UsageSplitCache || r.Usage.NativeTotalTokens == nil || *r.Usage.NativeTotalTokens != 205 {
		t.Fatalf("native semantics missing: %+v", r.Usage)
	}
	if r.ToolCalls != 1 || r.EventKind != "assistant" {
		t.Fatalf("unexpected event: %+v", r)
	}
	if r.CostUSD == nil || *r.CostUSD != 0.0123 {
		t.Fatalf("native cost missing: %+v", r)
	}
}

func TestPiIncludesNestedToolAndCompactionUsage(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"session","id":"s1","cwd":"/work/demo"}
{"type":"model_change","id":"mc1","timestamp":"2026-08-20T09:59:00Z","provider":"anthropic","modelId":"claude-opus-4-1"}
{"type":"message","id":"tool1","parentId":"a1","timestamp":"2026-08-20T10:00:00Z","message":{"role":"toolResult","isError":false,"usage":{"input":10,"output":2,"cacheRead":8,"cacheWrite":0,"totalTokens":20,"cost":{"total":0.001}}}}
{"type":"compaction","id":"c1","parentId":"tool1","timestamp":"2026-08-20T10:01:00Z","usage":{"input":20,"output":4,"cacheRead":15,"cacheWrite":1,"totalTokens":40,"cost":{"total":0.002}}}
{"type":"branch_summary","id":"b1","parentId":"c1","timestamp":"2026-08-20T10:02:00Z","usage":{"input":30,"output":6,"cacheRead":20,"cacheWrite":2,"totalTokens":58,"cost":{"total":0.003}}}
`
	if err := os.WriteFile(filepath.Join(project, "s1.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := New("pi", root).Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want nested tool + compaction + branch summary", len(rows))
	}
	wantKinds := []string{"tool-llm", "compaction", "branch-summary"}
	for i, want := range wantKinds {
		if rows[i].EventKind != want {
			t.Fatalf("row %d kind=%q want=%q", i, rows[i].EventKind, want)
		}
		if rows[i].Provider != "anthropic" || rows[i].Model != "claude-opus-4-1" {
			t.Fatalf("row %d lost current model attribution: %+v", i, rows[i])
		}
	}
}

func TestPiDeduplicatesAcrossForkedSessions(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}

	parentPath := filepath.Join(project, "2026-08-20T10-00-00-000Z_s-parent.jsonl")
	childPath := filepath.Join(project, "2026-08-20T11-00-00-000Z_s-child.jsonl")

	parentBody := `{"type":"session","id":"s-parent","cwd":"/work/demo","timestamp":"2026-08-20T10:00:00Z"}
{"type":"message","id":"m1","parentId":"u1","timestamp":"2026-08-20T10:00:10Z","message":{"role":"assistant","model":"glm-5.3","provider":"aigw","responseId":"resp-1","usage":{"input":100,"output":20,"cacheRead":50,"totalTokens":170}}}
{"type":"message","id":"m2","parentId":"u2","timestamp":"2026-08-20T10:01:00Z","message":{"role":"assistant","model":"glm-5.3","provider":"aigw","usage":{"input":200,"output":30,"cacheRead":80,"totalTokens":310}}}
`
	// Child session replicates m1 and m2 from parent session, and appends fresh turn m3.
	childBody := `{"type":"session","id":"s-child","cwd":"/work/demo","timestamp":"2026-08-20T11:00:00Z","parentSession":"` + filepath.ToSlash(parentPath) + `"}
{"type":"message","id":"m1","parentId":"u1","timestamp":"2026-08-20T10:00:10Z","message":{"role":"assistant","model":"glm-5.3","provider":"aigw","responseId":"resp-1","usage":{"input":100,"output":20,"cacheRead":50,"totalTokens":170}}}
{"type":"message","id":"m2","parentId":"u2","timestamp":"2026-08-20T10:01:00Z","message":{"role":"assistant","model":"glm-5.3","provider":"aigw","usage":{"input":200,"output":30,"cacheRead":80,"totalTokens":310}}}
{"type":"message","id":"m3","parentId":"u3","timestamp":"2026-08-20T11:00:10Z","message":{"role":"assistant","model":"glm-5.3","provider":"aigw","responseId":"resp-3","usage":{"input":300,"output":40,"cacheRead":100,"totalTokens":440}}}
`

	if err := os.WriteFile(parentPath, []byte(parentBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childPath, []byte(childBody), 0o644); err != nil {
		t.Fatal(err)
	}

	rows, err := New("pi", root).Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}

	// Must deduplicate m1 and m2 so that exactly 3 unique turns are collected.
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3 (replicated turns m1 and m2 must not be double-counted)", len(rows))
	}

	byRecordID := make(map[string]model.Turn, len(rows))
	for _, row := range rows {
		byRecordID[row.RecordID] = row
	}

	wantM1 := "pi:assistant:resp:resp-1"
	wantM2 := "pi:assistant:entry:m2@2026-08-20T10:01:00Z"
	wantM3 := "pi:assistant:resp:resp-3"

	if _, ok := byRecordID[wantM1]; !ok {
		t.Fatalf("missing record id %q in %+v", wantM1, byRecordID)
	}
	if _, ok := byRecordID[wantM2]; !ok {
		t.Fatalf("missing record id %q in %+v", wantM2, byRecordID)
	}
	if _, ok := byRecordID[wantM3]; !ok {
		t.Fatalf("missing record id %q in %+v", wantM3, byRecordID)
	}
}

func TestCollectSessionTitlePiAndOMP(t *testing.T) {
	root := t.TempDir()
	piPath := filepath.Join(root, "pi-session.jsonl")
	piBody := `{"type":"session","id":"s-pi","timestamp":"2026-11-30T09:00:00Z","cwd":"C:\\work\\demo"}
{"type":"message","id":"m1","parentId":"u1","timestamp":"2026-11-30T09:00:10Z","message":{"role":"assistant","model":"gpt-5","provider":"openai","responseId":"pi-r1","usage":{"input":100,"output":20,"cacheRead":0,"totalTokens":120}}}
{"type":"session_info","id":"si1","parentId":"m1","timestamp":"2026-11-30T09:01:00Z","name":"盘点 Pi 扩展来源"}
`
	if err := os.WriteFile(piPath, []byte(piBody), 0o644); err != nil {
		t.Fatal(err)
	}
	rows, err := New("pi", root).Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SessionTitle != "盘点 Pi 扩展来源" {
		t.Fatalf("pi title backfill failed: %+v", rows)
	}

	ompRoot := t.TempDir()
	ompPath := filepath.Join(ompRoot, "omp-session.jsonl")
	ompBody := `{"type":"session","id":"s-omp","timestamp":"2026-11-30T09:00:00Z","cwd":"/work/omp","title":"Initial Title"}
{"type":"message","id":"m1","parentId":"u1","timestamp":"2026-11-30T09:00:10Z","message":{"role":"assistant","model":"gpt-5","provider":"openai","responseId":"omp-r1","usage":{"input":50,"output":10,"cacheRead":0,"totalTokens":60}}}
{"type":"title_change","id":"tc1","parentId":"m1","timestamp":"2026-11-30T09:02:00Z","title":"Final Replanned Title"}
`
	if err := os.WriteFile(ompPath, []byte(ompBody), 0o644); err != nil {
		t.Fatal(err)
	}
	ompRows, err := New("omp", ompRoot).Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ompRows) != 1 || ompRows[0].SessionTitle != "Final Replanned Title" {
		t.Fatalf("omp title_change failed: %+v", ompRows)
	}
}
