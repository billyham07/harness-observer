package transcript

import (
	"context"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestReadClaudeJSONL(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s1.jsonl")
	content := "" +
		`{"type":"user","uuid":"u1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":"Fix the bug"}}` + "\n" +
		`{not valid json` + "\n" +
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-30T10:00:02Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-4","content":[{"type":"thinking","thinking":"Let me inspect"},{"type":"tool_use","id":"tu1","name":"read_file","input":{"path":"main.go"}}],"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":500}}}` + "\n" +
		`{"type":"user","uuid":"u2","timestamp":"2026-11-30T10:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","content":"package main","is_error":false}]}}` + "\n" +
		`{"type":"assistant","uuid":"a2","timestamp":"2026-11-30T10:00:05Z","message":{"id":"m2","role":"assistant","model":"claude-sonnet-4","content":[{"type":"text","text":"All fixed!"}]}}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	tr, err := Read(context.Background(), "claude-code", "s1", "Bug fix", p, Options{})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if !tr.Available || tr.Format != "claude-jsonl" {
		t.Fatalf("unexpected header: %+v", tr)
	}
	// Tool-result-only user row is paired into assistant m1, leaving 3 messages.
	if len(tr.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d: %+v", len(tr.Messages), tr.Messages)
	}
	if tr.Messages[0].Role != "user" || tr.Messages[0].Blocks[0].Text != "Fix the bug" {
		t.Fatalf("unexpected user msg: %+v", tr.Messages[0])
	}
	a1 := tr.Messages[1]
	if a1.Role != "assistant" || len(a1.Blocks) != 2 {
		t.Fatalf("unexpected assistant1: %+v", a1)
	}
	if a1.Blocks[0].Type != "thinking" || a1.Blocks[1].Type != "tool_call" {
		t.Fatalf("unexpected blocks: %+v", a1.Blocks)
	}
	if a1.Blocks[1].ToolName != "read_file" || a1.Blocks[1].ToolOutput != "package main" {
		t.Fatalf("tool_result did not pair: %+v", a1.Blocks[1])
	}
}

func TestReadCodexJSONL(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rollout.jsonl")
	content := "" +
		`{"type":"session_meta","timestamp":"2026-11-30T10:00:00Z","payload":{"id":"c1","model":"gpt-5.4"}}` + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:01Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Run tests"}]}}` + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:02Z","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Planning test run"}]}}` + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:03Z","payload":{"type":"function_call","call_id":"fc1","name":"shell","arguments":"{\"cmd\":\"go test\"}"}}` + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:04Z","payload":{"type":"function_call_output","call_id":"fc1","output":"PASS"}}` + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:05Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Tests passed."}]}}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	tr, err := Read(context.Background(), "codex-cli", "c1", "", p, Options{})
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if !tr.Available || len(tr.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d: %+v", len(tr.Messages), tr)
	}
	if len(tr.Messages[1].Blocks) != 3 {
		t.Fatalf("expected thinking + tool_call + text, got %+v", tr.Messages[1].Blocks)
	}
	if tr.Messages[1].Blocks[1].ToolOutput != "PASS" {
		t.Fatalf("expected paired output PASS, got %+v", tr.Messages[1].Blocks[1])
	}
}

func TestReadPiAndGrokJSONL(t *testing.T) {
	dir := t.TempDir()

	piPath := filepath.Join(dir, "pi.jsonl")
	piBody := "" +
		`{"type":"message","id":"e1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"Hello Pi"}]}}` + "\n" +
		`{"type":"message","id":"e2","timestamp":"2026-11-30T10:00:01Z","message":{"role":"assistant","model":"kimi-k3","content":[{"type":"toolCall","id":"tc1","name":"bash","arguments":{"cmd":"ls"}}]}}` + "\n" +
		`{"type":"message","id":"e3","timestamp":"2026-11-30T10:00:02Z","message":{"role":"toolResult","toolCallId":"tc1","toolName":"bash","isError":true,"content":[{"type":"text","text":"permission denied"}]}}` + "\n"
	if err := os.WriteFile(piPath, []byte(piBody), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := Read(context.Background(), "pi", "p1", "", piPath, Options{})
	if err != nil || !tr.Available || len(tr.Messages) != 2 {
		t.Fatalf("pi failed: err=%v tr=%+v", err, tr)
	}
	if !tr.Messages[1].Blocks[0].IsError || tr.Messages[1].Blocks[0].ToolOutput != "permission denied" {
		t.Fatalf("pi tool error pairing failed: %+v", tr.Messages[1].Blocks[0])
	}

	grokPath := filepath.Join(dir, "updates.jsonl")
	grokBody := "" +
		`{"timestamp":"2026-11-30T10:00:00Z","params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Hi "}}}}` + "\n" +
		`{"timestamp":"2026-11-30T10:00:00Z","params":{"update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Grok"}}}}` + "\n" +
		`{"timestamp":"2026-11-30T10:00:01Z","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Thinking..."}}}}` + "\n" +
		`{"timestamp":"2026-11-30T10:00:02Z","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done!"}}}}` + "\n"
	if err := os.WriteFile(grokPath, []byte(grokBody), 0o600); err != nil {
		t.Fatal(err)
	}
	gtr, err := Read(context.Background(), "grok", "g1", "", grokPath, Options{})
	if err != nil || !gtr.Available || len(gtr.Messages) != 2 {
		t.Fatalf("grok failed: err=%v tr=%+v", err, gtr)
	}
	if gtr.Messages[0].Blocks[0].Text != "Hi Grok" || len(gtr.Messages[1].Blocks) != 2 {
		t.Fatalf("grok chunk coalescing failed: %+v", gtr.Messages)
	}
}

func TestReadOpenCodeSQLiteAndAntigravitySQLite(t *testing.T) {
	dir := t.TempDir()

	// OpenCode SQLite
	ocPath := filepath.Join(dir, "opencode.db")
	ocDB, err := sql.Open("sqlite", ocPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ocDB.Exec(`
		CREATE TABLE message (id TEXT, session_id TEXT, time_created INTEGER, data BLOB);
		CREATE TABLE part (id TEXT, message_id TEXT, session_id TEXT, data BLOB);
		INSERT INTO message VALUES ('m1', 's-oc', 1700000000000, '{"id":"m1","role":"user"}');
		INSERT INTO message VALUES ('m2', 's-oc', 1700000001000, '{"id":"m2","role":"assistant","modelID":"qwen-coder"}');
		INSERT INTO part VALUES ('p1', 'm1', 's-oc', '{"id":"p1","type":"text","text":"Explain SQL"}');
		INSERT INTO part VALUES ('p2', 'm2', 's-oc', '{"id":"p2","type":"reasoning","text":"Drafting answer"}');
		INSERT INTO part VALUES ('p3', 'm2', 's-oc', '{"id":"p3","type":"text","text":"SQL is declarative."}');
	`)
	ocDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	octr, err := Read(context.Background(), "opencode", "s-oc", "", ocPath, Options{})
	if err != nil || !octr.Available || len(octr.Messages) != 2 || len(octr.Messages[1].Blocks) != 2 {
		t.Fatalf("opencode sqlite failed: err=%v tr=%+v", err, octr)
	}

	// Antigravity SQLite
	agyPath := filepath.Join(dir, "conv.db")
	agyDB, err := sql.Open("sqlite", agyPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = agyDB.Exec(`
		CREATE TABLE steps (idx INTEGER, step_type INTEGER, status INTEGER, metadata BLOB, error_details BLOB, step_payload BLOB);
		CREATE TABLE gen_metadata (idx INTEGER, data BLOB);
	`)
	if err != nil {
		t.Fatal(err)
	}
	userPayload := encodeBytesField(19, encodeBytesField(2, []byte("Build the UI")))
	tcMsg := append(append(encodeBytesField(1, []byte("call_1")), encodeBytesField(2, []byte("read_file"))...), encodeBytesField(3, []byte(`{"path":"app.vue"}`))...)
	plannerInner := append(append(encodeBytesField(3, []byte("Inspecting app")), encodeBytesField(1, []byte("UI is ready"))...), encodeBytesField(7, tcMsg)...)
	plannerPayload := encodeBytesField(20, plannerInner)
	toolOutPayload := append(encodeBytesField(5, encodeBytesField(4, tcMsg)), encodeBytesField(140, encodeBytesField(2, encodeBytesField(1, []byte("<template/>"))))...)

	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (0, 14, 0, NULL, NULL, ?)`, userPayload)
	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (1, 15, 0, NULL, NULL, ?)`, plannerPayload)
	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (2, 132, 0, NULL, NULL, ?)`, toolOutPayload)
	agyDB.Close()

	atr, err := Read(context.Background(), "antigravity", "conv", "", agyPath, Options{})
	if err != nil || !atr.Available || len(atr.Messages) != 2 {
		t.Fatalf("antigravity sqlite failed: err=%v tr=%+v", err, atr)
	}
	if atr.Messages[0].Blocks[0].Text != "Build the UI" {
		t.Fatalf("unexpected agy user: %+v", atr.Messages[0])
	}
	if len(atr.Messages[1].Blocks) != 3 || atr.Messages[1].Blocks[2].ToolOutput != "<template/>" {
		t.Fatalf("unexpected agy assistant blocks: %+v", atr.Messages[1].Blocks)
	}
}

func TestReadMissingFileGraceful(t *testing.T) {
	tr, err := Read(context.Background(), "claude-code", "missing", "", filepath.Join(t.TempDir(), "nope.jsonl"), Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tr.Available || tr.Notice == "" {
		t.Fatalf("expected graceful unavailable response: %+v", tr)
	}
}

func encodeBytesField(num uint64, val []byte) []byte {
	var buf []byte
	buf = binary.AppendUvarint(buf, (num<<3)|wireBytes)
	buf = binary.AppendUvarint(buf, uint64(len(val)))
	buf = append(buf, val...)
	return buf
}
