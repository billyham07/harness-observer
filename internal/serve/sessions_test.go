package serve

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

func TestSessionMediaEndpoint(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "media.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	srcPath := filepath.Join(dir, "claude-media.jsonl")
	body := fmt.Sprintf(
		`{"type":"user","uuid":"u1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":%q}}]}}`+"\n",
		base64.StdEncoding.EncodeToString(pngBytes),
	)
	if err := os.WriteFile(srcPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	turns := []model.Turn{{
		Timestamp:  time.Date(2026, 11, 30, 10, 0, 1, 0, time.UTC),
		Harness:    "claude-code",
		Model:      "claude-sonnet-4",
		SessionID:  "sess-img",
		RecordID:   "claude:img1",
		EventKind:  "assistant",
		SourceFile: srcPath,
		SourceLine: 1,
		Usage:      model.NewSplitUsage(10, 5, 0, 0, 0, nil, model.UsageObserved),
	}}
	if _, err := db.InsertTurns(context.Background(), turns); err != nil {
		t.Fatal(err)
	}
	h := Server{DB: db}.Handler()

	// Missing query params -> 400
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/media?harness=claude-code", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}

	// Fetch transcript to get the media ID, then stream via /api/sessions/media.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/transcript?harness=claude-code&session_id=sess-img", nil))
	var tr transcript.Transcript
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.Messages) != 1 || len(tr.Messages[0].Blocks) != 1 || tr.Messages[0].Blocks[0].Image == nil {
		t.Fatalf("expected image block in transcript: %+v", tr)
	}
	mediaID := tr.Messages[0].Blocks[0].Image.ID

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/media?harness=claude-code&session_id=sess-img&media_id="+mediaID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("expected image/png, got %q", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected nosniff header")
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("returned bytes mismatch")
	}

	// Unknown media_id -> 404
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/media?harness=claude-code&session_id=sess-img&media_id=L99-0", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func TestSessionMediaMarkdownLinkedImage(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(filepath.Join(ws, "evidence"), 0o755); err != nil {
		t.Fatal(err)
	}
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	if err := os.WriteFile(filepath.Join(ws, "evidence", "shot.png"), pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(dir, "serve-md.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	srcPath := filepath.Join(dir, "pi-session.jsonl")
	body := `{"type":"message","id":"m1","timestamp":"2026-12-01T03:14:22Z","message":{"role":"assistant","content":[{"type":"text","text":"See [抓帧对照](evidence/shot.png)"}]}}` + "\n"
	if err := os.WriteFile(srcPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	turns := []model.Turn{{
		Timestamp:  time.Date(2026, 12, 1, 3, 14, 22, 0, time.UTC),
		Harness:    "pi",
		Model:      "gpt-6.2-sol",
		SessionID:  "sess-md",
		CWD:        ws,
		RecordID:   "pi:m1",
		EventKind:  "assistant",
		SourceFile: srcPath,
		SourceLine: 1,
		Usage:      model.NewSplitUsage(10, 5, 0, 0, 0, nil, model.UsageObserved),
	}}
	if _, err := db.InsertTurns(context.Background(), turns); err != nil {
		t.Fatal(err)
	}
	h := Server{DB: db}.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/transcript?harness=pi&session_id=sess-md", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var tr transcript.Transcript
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.Messages) != 1 || len(tr.Messages[0].Blocks) != 2 || tr.Messages[0].Blocks[1].Image == nil {
		t.Fatalf("expected linked image block in transcript: %+v", tr)
	}
	mediaID := tr.Messages[0].Blocks[1].Image.ID

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sessions/media?harness=pi&session_id=sess-md&media_id="+mediaID, nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("expected 200 image/png matching bytes, got status=%d ct=%q len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
}
