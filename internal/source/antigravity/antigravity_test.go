package antigravity

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/billyham07/harness-observer/internal/ingest"
	"github.com/billyham07/harness-observer/internal/model"
	"github.com/billyham07/harness-observer/internal/source"
	"github.com/billyham07/harness-observer/internal/store"
	_ "modernc.org/sqlite"
)

// Small protobuf wire encoders for building synthetic on-disk fixtures.
func pbVarint(field uint64, val uint64) []byte {
	var b []byte
	b = binary.AppendUvarint(b, (field<<3)|wireVarint)
	b = binary.AppendUvarint(b, val)
	return b
}

func pbBytes(field uint64, data []byte) []byte {
	var b []byte
	b = binary.AppendUvarint(b, (field<<3)|wireBytes)
	b = binary.AppendUvarint(b, uint64(len(data)))
	b = append(b, data...)
	return b
}

func pbString(field uint64, s string) []byte { return pbBytes(field, []byte(s)) }

func pbTimestamp(t time.Time) []byte {
	var b []byte
	b = append(b, pbVarint(1, uint64(t.UTC().Unix()))...)
	b = append(b, pbVarint(2, uint64(t.UTC().Nanosecond()))...)
	return b
}

func pbUsage(enum, in, out, cacheRead, apiProvider, reasoning uint64, respID string) []byte {
	var b []byte
	if enum != 0 {
		b = append(b, pbVarint(1, enum)...)
	}
	if in != 0 {
		b = append(b, pbVarint(2, in)...)
	}
	if out != 0 {
		b = append(b, pbVarint(3, out)...)
	}
	if cacheRead != 0 {
		b = append(b, pbVarint(5, cacheRead)...)
	}
	if apiProvider != 0 {
		b = append(b, pbVarint(6, apiProvider)...)
	}
	if respID != "" {
		b = append(b, pbString(7, respID)...)
	}
	if reasoning != 0 {
		b = append(b, pbVarint(9, reasoning)...)
	}
	return b
}

func pbStepMeta(created, completed time.Time, usage []byte) []byte {
	var b []byte
	if !created.IsZero() {
		b = append(b, pbBytes(1, pbTimestamp(created))...)
	}
	if !completed.IsZero() {
		b = append(b, pbBytes(7, pbTimestamp(completed))...)
	}
	if len(usage) > 0 {
		b = append(b, pbBytes(9, usage)...)
	}
	return b
}

func pbPlannerPayload(toolCalls int) []byte {
	var inner []byte
	for i := 0; i < toolCalls; i++ {
		inner = append(inner, pbString(7, "call_dummy")...)
	}
	return pbBytes(20, inner)
}

func pbGenMeta(stepIdxs []int, modelEnum uint64, modelName, displayName, trajSource string) []byte {
	var packed []byte
	for _, idx := range stepIdxs {
		packed = binary.AppendUvarint(packed, uint64(idx))
	}
	var inner []byte
	inner = append(inner, pbVarint(3, modelEnum)...)
	if modelName != "" {
		inner = append(inner, pbString(19, modelName)...)
	}
	if trajSource != "" {
		var kv []byte
		kv = append(kv, pbString(1, "trajectory_source")...)
		kv = append(kv, pbString(2, trajSource)...)
		inner = append(inner, pbBytes(20, kv)...)
	}
	if displayName != "" {
		inner = append(inner, pbString(21, displayName)...)
	}
	var outer []byte
	outer = append(outer, pbBytes(2, packed)...)
	outer = append(outer, pbBytes(1, inner)...)
	return outer
}

func pbTrajMetaBlob(wsURI, cascadeID string) []byte {
	var b []byte
	if wsURI != "" {
		b = append(b, pbString(7, wsURI)...)
	}
	if cascadeID != "" {
		b = append(b, pbString(6, cascadeID)...)
	}
	return b
}

func createConvDB(t *testing.T, path, cascadeID string, trajSource int, wsURI string) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`CREATE TABLE trajectory_meta (trajectory_id TEXT PRIMARY KEY, cascade_id TEXT, trajectory_type INTEGER, source INTEGER)`,
		`CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER NOT NULL DEFAULT 0, status INTEGER NOT NULL DEFAULT 0, has_subtrajectory NUMERIC NOT NULL DEFAULT false, metadata BLOB, error_details BLOB, permissions BLOB, task_details BLOB, render_info BLOB, step_payload BLOB, step_format INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB, size INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE trajectory_metadata_blob (id TEXT PRIMARY KEY, data BLOB)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO trajectory_meta VALUES ('traj-1', ?, 4, ?)`, cascadeID, trajSource); err != nil {
		t.Fatal(err)
	}
	if wsURI != "" {
		if _, err := db.Exec(`INSERT INTO trajectory_metadata_blob VALUES ('main', ?)`, pbTrajMetaBlob(wsURI, cascadeID)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func createSummariesDB(t *testing.T, path string, rows [][]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id TEXT PRIMARY KEY,
		title TEXT NOT NULL DEFAULT '',
		preview TEXT NOT NULL DEFAULT '',
		workspace_uris TEXT NOT NULL DEFAULT '',
		source TEXT NOT NULL DEFAULT '',
		parent_conversation_id TEXT NOT NULL DEFAULT ''
	)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, ?, ?, ?, ?, ?)`, r...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCollectIdentityTokensTitleAndErrors(t *testing.T) {
	dir := t.TempDir()
	desktopRoot := filepath.Join(dir, "antigravity")
	cliRoot := filepath.Join(dir, "antigravity-cli")

	createSummariesDB(t, filepath.Join(desktopRoot, "conversation_summaries.db"), [][]any{
		{"conv-desktop", "检查仓库状态", "检查仓库状态", `["file:///c%3A/Users/root/Documents/harness-observer"]`, "", ""},
		// Shared DB has empty title and raw prompt preview for the CLI session.
		{"conv-cli", "", "Raw user prompt that should not become a title", `["file:///C:/Users/root/repo"]`, "CORTEX_TRAJECTORY_SOURCE_CLI", ""},
	})
	// CLI root's own summary DB has the explicit title; explicit title must win.
	createSummariesDB(t, filepath.Join(cliRoot, "conversation_summaries.db"), [][]any{
		{"conv-cli", "CLI 排查脚本", "CLI 排查脚本", `["file:///C:/Users/root/repo"]`, "", ""},
	})

	t1 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 30, 10, 1, 0, 0, time.UTC)
	t3 := time.Date(2026, 11, 30, 10, 2, 0, 0, time.UTC)

	db1 := createConvDB(t, filepath.Join(desktopRoot, "conversations", "conv-desktop.db"), "conv-desktop", trajectorySourceDesktop, "file:///c%3A/Users/root/Documents/harness-observer")
	_, _ = db1.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{3, 4, 5}, 1532, "gemini-4-neon", "Gemini 4 Neon (High)", "CORTEX_TRAJECTORY_SOURCE_CASCADE_CLIENT"))
	_, _ = db1.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (1, ?)`, pbGenMeta([]int{6}, 1534, "gemini-4-neon", "Gemini 4 Neon (Low)", "CORTEX_TRAJECTORY_SOURCE_CASCADE_CLIENT"))
	_, _ = db1.Exec(`INSERT INTO steps (idx, step_type, status, metadata, step_payload) VALUES (3, 15, 3, ?, ?)`,
		pbStepMeta(t1, t1.Add(3*time.Second), pbUsage(1532, 3000, 600, 18000, 24, 200, "resp-1")),
		pbPlannerPayload(2))
	_, _ = db1.Exec(`INSERT INTO steps (idx, step_type, status, error_details) VALUES (4, 132, 7, ?)`, []byte("exit 1"))
	_, _ = db1.Exec(`INSERT INTO steps (idx, step_type, status) VALUES (5, 132, 3)`)
	_, _ = db1.Exec(`INSERT INTO steps (idx, step_type, status, metadata, step_payload) VALUES (6, 23, 3, ?, ?)`,
		pbStepMeta(t2, t2.Add(time.Second), pbUsage(1534, 800, 100, 0, 24, 0, "resp-2")),
		nil)
	db1.Close()

	db2 := createConvDB(t, filepath.Join(cliRoot, "conversations", "conv-cli.db"), "conv-cli", trajectorySourceCLI, "file:///C:/Users/root/repo")
	_, _ = db2.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{2}, 1532, "gemini-4-neon", "Gemini 4 Neon (High)", "CORTEX_TRAJECTORY_SOURCE_CLI"))
	_, _ = db2.Exec(`INSERT INTO steps (idx, step_type, status, metadata, step_payload) VALUES (2, 15, 3, ?, ?)`,
		pbStepMeta(t3, t3.Add(2*time.Second), pbUsage(1532, 1500, 350, 5000, 24, 150, "resp-cli-1")),
		pbPlannerPayload(1))
	db2.Close()

	// Legacy encrypted .pb file should be skipped gracefully and reported.
	if err := os.WriteFile(filepath.Join(desktopRoot, "conversations", "legacy.pb"), []byte{0xbc, 0x2d, 0x83, 0xe4}, 0o644); err != nil {
		t.Fatal(err)
	}

	src := New(desktopRoot, cliRoot)
	turns, err := src.Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(turns) != 3 {
		t.Fatalf("got %d turns, want 3: %+v", len(turns), turns)
	}

	byID := map[string]model.Turn{}
	for _, tr := range turns {
		byID[tr.RecordID] = tr
	}

	d1 := byID["antigravity:resp:resp-1"]
	if d1.Harness != "antigravity" || d1.Client != "Antigravity" || d1.Provider != "google" {
		t.Fatalf("unexpected desktop attribution: %+v", d1)
	}
	if d1.Model != "gemini-4-neon" || d1.ReasoningEffort != "high" {
		t.Fatalf("unexpected model/effort: model=%q effort=%q", d1.Model, d1.ReasoningEffort)
	}
	if d1.Usage.InputTokens != 3000 || d1.Usage.CacheReadTokens != 18000 || d1.Usage.PromptTokens != 21000 || d1.Usage.OutputTokens != 600 || d1.Usage.ReasoningTokens != 200 {
		t.Fatalf("unexpected usage: %+v", d1.Usage)
	}
	if d1.Usage.Semantics != model.UsageSplitCache || d1.Usage.Basis != model.UsageObserved {
		t.Fatalf("unexpected usage semantics/basis: %+v", d1.Usage)
	}
	if d1.ToolCalls != 2 || d1.ToolErrors != 1 {
		t.Fatalf("got tool_calls=%d tool_errors=%d, want 2/1", d1.ToolCalls, d1.ToolErrors)
	}
	if d1.SessionTitle != "检查仓库状态" || d1.Project != "harness-observer" || d1.CWD == "" {
		t.Fatalf("unexpected session metadata: title=%q project=%q cwd=%q", d1.SessionTitle, d1.Project, d1.CWD)
	}

	d2 := byID["antigravity:resp:resp-2"]
	if d2.EventKind != "checkpoint" || d2.ReasoningEffort != "low" {
		t.Fatalf("unexpected checkpoint row: kind=%q effort=%q", d2.EventKind, d2.ReasoningEffort)
	}

	c1 := byID["antigravity:resp:resp-cli-1"]
	if c1.Harness != "antigravity-cli" || c1.Client != "Antigravity CLI" {
		t.Fatalf("unexpected CLI attribution: %+v", c1)
	}
	if c1.SessionTitle != "CLI 排查脚本" || c1.Project != "repo" {
		t.Fatalf("expected explicit CLI title to win over preview, got title=%q project=%q", c1.SessionTitle, c1.Project)
	}
}

func TestDeduplicationAndWindowFiltering(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "antigravity")
	t1 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	// Two conversation DBs replay the exact same response_id (e.g. forked session).
	for _, cid := range []string{"conv-a", "conv-b"} {
		db := createConvDB(t, filepath.Join(root, "conversations", cid+".db"), cid, trajectorySourceDesktop, "")
		_, _ = db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{1}, 1532, "gemini-4-neon", "Gemini 4 Neon (High)", ""))
		_, _ = db.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (1, 15, 3, ?)`,
			pbStepMeta(t1, t1, pbUsage(1532, 1000, 200, 0, 24, 50, "shared-resp")))
		if cid == "conv-b" {
			_, _ = db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (1, ?)`, pbGenMeta([]int{2}, 1532, "gemini-4-neon", "Gemini 4 Neon (High)", ""))
			_, _ = db.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (2, 15, 3, ?)`,
				pbStepMeta(t2, t2, pbUsage(1532, 500, 100, 1000, 24, 20, "unique-resp")))
		}
		db.Close()
	}

	src := New(root)
	all, err := src.Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("dedup failed: got %d turns, want 2", len(all))
	}

	since := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	filtered, err := src.Collect(context.Background(), source.Window{Since: &since})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].RecordID != "antigravity:resp:unique-resp" {
		t.Fatalf("window filter failed: %+v", filtered)
	}
}

func TestCorruptDBDoesNotAbortOtherSessions(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "antigravity")
	t1 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	good := createConvDB(t, filepath.Join(root, "conversations", "good.db"), "good", trajectorySourceDesktop, "")
	_, _ = good.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{1}, 1532, "gemini-4-neon", "", ""))
	_, _ = good.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (1, 15, 3, ?)`,
		pbStepMeta(t1, t1, pbUsage(1532, 400, 80, 0, 24, 10, "good-resp")))
	// Also inject one malformed blob row in the good DB to verify it is skipped.
	_, _ = good.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (2, 15, 3, ?)`, []byte{0xff, 0xff, 0xff})
	good.Close()

	// Write a completely corrupt DB file next to it.
	if err := os.WriteFile(filepath.Join(root, "conversations", "corrupt.db"), []byte("not a sqlite database"), 0o644); err != nil {
		t.Fatal(err)
	}

	src := New(root)
	turns, err := src.Collect(context.Background(), source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].RecordID != "antigravity:resp:good-resp" {
		t.Fatalf("expected 1 good turn despite corrupt sibling DB, got %+v", turns)
	}
}

func TestIncrementalResumeAndTitleRefresh(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "antigravity")
	dbPath := filepath.Join(root, "conversations", "inc.db")
	t1 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 11, 30, 8, 5, 0, 0, time.UTC)

	db := createConvDB(t, dbPath, "inc", trajectorySourceDesktop, "")
	_, _ = db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{1}, 1532, "gemini-4-neon", "", ""))
	_, _ = db.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (1, 15, 3, ?)`,
		pbStepMeta(t1, t1, pbUsage(1532, 100, 20, 0, 24, 0, "inc-1")))

	src := New(root)
	if err := src.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	turns1, st1, err := src.ParseFile(dbPath, source.FileState{}, source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns1) != 1 || turns1[0].SessionTitle != "" {
		t.Fatalf("initial parse: %+v", turns1)
	}

	// Append a second step: incremental parse should emit only the new step.
	_, _ = db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (1, ?)`, pbGenMeta([]int{2}, 1532, "gemini-4-neon", "", ""))
	_, _ = db.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (2, 15, 3, ?)`,
		pbStepMeta(t2, t2, pbUsage(1532, 200, 40, 100, 24, 0, "inc-2")))
	db.Close()

	turns2, st2, err := src.ParseFile(dbPath, st1, source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns2) != 1 || turns2[0].RecordID != "antigravity:resp:inc-2" {
		t.Fatalf("incremental parse expected only inc-2, got %+v", turns2)
	}

	// Now a summary title arrives later: ContentToken changes and re-parse emits
	// both steps with the new title so ON CONFLICT refreshes stored rows.
	createSummariesDB(t, filepath.Join(root, "conversation_summaries.db"), [][]any{
		{"inc", "后补生成的标题", "后补生成的标题", "", "", ""},
	})
	if err := src.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	tok, ok, err := src.ContentToken(dbPath)
	if err != nil || !ok {
		t.Fatalf("ContentToken failed: ok=%v err=%v", ok, err)
	}
	if src.SameContent(st2, tok) {
		t.Fatalf("expected ContentToken to invalidate after title arrived")
	}
	turns3, _, err := src.ParseFile(dbPath, st2, source.Window{})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns3) != 2 || turns3[0].SessionTitle != "后补生成的标题" || turns3[1].SessionTitle != "后补生成的标题" {
		t.Fatalf("expected title refresh for both steps, got %+v", turns3)
	}
}

func TestIngestSecondPassSkipsUnchangedDB(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "antigravity")
	dbPath := filepath.Join(root, "conversations", "skip.db")
	t1 := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)

	db := createConvDB(t, dbPath, "skip", trajectorySourceDesktop, "")
	_, _ = db.Exec(`PRAGMA journal_mode=WAL`)
	_, _ = db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (0, ?)`, pbGenMeta([]int{1}, 1532, "gemini-4-neon", "", ""))
	_, _ = db.Exec(`INSERT INTO steps (idx, step_type, status, metadata) VALUES (1, 15, 3, ?)`,
		pbStepMeta(t1, t1, pbUsage(1532, 100, 20, 0, 24, 0, "skip-1")))
	db.Close()

	stDB, err := store.Open(filepath.Join(dir, "store.duckdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer stDB.Close()

	src := New(root)
	ing := ingest.Ingestor{DB: stDB, Sources: []source.FileSource{src}}

	stats1, err := ing.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats1[0].FilesParsed != 1 || stats1[0].TurnsIngested != 1 {
		t.Fatalf("pass 1: %+v", stats1[0])
	}

	stats2, err := ing.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats2[0].FilesSkipped != 1 || stats2[0].FilesParsed != 0 {
		t.Fatalf("pass 2 expected skipped=1 parsed=0, got %+v", stats2[0])
	}
}
