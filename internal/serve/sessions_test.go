package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/billyham07/harness-observer/internal/model"
	"github.com/billyham07/harness-observer/internal/store"
	"github.com/billyham07/harness-observer/internal/transcript"
)

func TestSessionTranscriptEndpoint(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "serve.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	srcPath := filepath.Join(dir, "claude-session.jsonl")
	body := "" +
		`{"type":"user","uuid":"u1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":"Hello"}}` + "\n" +
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-30T10:00:01Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-4","content":[{"type":"text","text":"Hi there!"}]}}` + "\n"
	if err := os.WriteFile(srcPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	turns := []model.Turn{{
		Timestamp:    time.Date(2026, 11, 30, 10, 0, 1, 0, time.UTC),
		Harness:      "claude-code",
		Model:        "claude-sonnet-4",
		SessionID:    "sess-1",
		SessionTitle: "Greeting",
		RecordID:     "claude:m1",
		EventKind:    "assistant",
		SourceFile:   srcPath,
		SourceLine:   2,
		Usage:        model.NewSplitUsage(10, 5, 0, 0, 0, nil, model.UsageObserved),
	}}
	if _, err := db.InsertTurns(context.Background(), turns); err != nil {
		t.Fatal(err)
	}
	h := Server{DB: db}.Handler()

	// Missing params -> 400
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/transcript", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}

	// Valid session -> returns normalized messages
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/transcript?harness=claude-code&session_id=sess-1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var tr transcript.Transcript
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if !tr.Available || tr.Format != "claude-jsonl" || len(tr.Messages) != 2 {
		t.Fatalf("unexpected transcript: %+v", tr)
	}
	if tr.Messages[1].Blocks[0].Text != "Hi there!" {
		t.Fatalf("unexpected reply text: %+v", tr.Messages[1])
	}

	// Unknown session -> graceful unavailable
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/transcript?harness=claude-code&session_id=missing", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var missing transcript.Transcript
	_ = json.Unmarshal(rec.Body.Bytes(), &missing)
	if missing.Available {
		t.Fatalf("expected unavailable for missing session")
	}
}
