package transcript

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// Minimal valid 1x1 PNG & JPEG magic fixtures for media parsing tests.
var (
	samplePNGBytes  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}
	sampleJPEGBytes = []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
)

func TestReadMediaAcrossHarnesses(t *testing.T) {
	dir := t.TempDir()
	pngB64 := base64.StdEncoding.EncodeToString(samplePNGBytes)
	jpgB64 := base64.StdEncoding.EncodeToString(sampleJPEGBytes)

	// 1. Claude: user image block + tool_result nested image block.
	claudePath := filepath.Join(dir, "claude-img.jsonl")
	claudeBody := "" +
		fmt.Sprintf(`{"type":"user","uuid":"u1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":%q}},{"type":"text","text":"Check this"}]}}`, pngB64) + "\n" +
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-30T10:00:01Z","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"screenshot","input":{}}]}}` + "\n" +
		fmt.Sprintf(`{"type":"user","uuid":"u2","timestamp":"2026-11-30T10:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","content":[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":%q}}]}]}}`, jpgB64) + "\n"
	if err := os.WriteFile(claudePath, []byte(claudeBody), 0o600); err != nil {
		t.Fatal(err)
	}
	ctr, err := Read(context.Background(), "claude-code", "s-img", "", claudePath, Options{})
	if err != nil || len(ctr.Messages) != 2 {
		t.Fatalf("claude read failed: err=%v tr=%+v", err, ctr)
	}
	if ctr.Messages[0].Blocks[0].Type != "image" || ctr.Messages[0].Blocks[0].Image == nil {
		t.Fatalf("expected claude user image block: %+v", ctr.Messages[0].Blocks)
	}
	userImgID := ctr.Messages[0].Blocks[0].Image.ID
	m, err := ReadMedia(context.Background(), "claude-code", "s-img", claudePath, userImgID)
	if err != nil || m.MimeType != "image/png" || !bytes.Equal(m.Data, samplePNGBytes) {
		t.Fatalf("claude user ReadMedia mismatch: err=%v mime=%q", err, m.MimeType)
	}
	toolImgs := ctr.Messages[1].Blocks[0].ToolImages
	if len(toolImgs) != 1 {
		t.Fatalf("expected 1 claude tool image, got %+v", ctr.Messages[1].Blocks[0])
	}
	m, err = ReadMedia(context.Background(), "claude-code", "s-img", claudePath, toolImgs[0].ID)
	if err != nil || m.MimeType != "image/jpeg" || !bytes.Equal(m.Data, sampleJPEGBytes) {
		t.Fatalf("claude tool ReadMedia mismatch: err=%v mime=%q", err, m.MimeType)
	}

	// 2. Codex: user input_image + custom_tool_call_output array with input_image (must not dump base64 into ToolOutput).
	codexPath := filepath.Join(dir, "codex-img.jsonl")
	codexBody := "" +
		fmt.Sprintf(`{"type":"response_item","timestamp":"2026-11-30T10:00:00Z","payload":{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,%s"}]}}`, pngB64) + "\n" +
		`{"type":"response_item","timestamp":"2026-11-30T10:00:01Z","payload":{"type":"custom_tool_call","call_id":"c1","name":"view_image","input":"{}"}}` + "\n" +
		fmt.Sprintf(`{"type":"response_item","timestamp":"2026-11-30T10:00:02Z","payload":{"type":"custom_tool_call_output","call_id":"c1","output":[{"type":"input_text","text":"Loaded frame"},{"type":"input_image","image_url":"data:image/jpeg;base64,%s","detail":"high"}]}}`, jpgB64) + "\n"
	if err := os.WriteFile(codexPath, []byte(codexBody), 0o600); err != nil {
		t.Fatal(err)
	}
	xtr, err := Read(context.Background(), "codex-cli", "c-img", "", codexPath, Options{})
	if err != nil || len(xtr.Messages) != 2 {
		t.Fatalf("codex read failed: err=%v tr=%+v", err, xtr)
	}
	if xtr.Messages[0].Blocks[0].Type != "image" || xtr.Messages[0].Blocks[0].Image == nil {
		t.Fatalf("expected codex user image block: %+v", xtr.Messages[0].Blocks)
	}
	if strings.Contains(xtr.Messages[1].Blocks[0].ToolOutput, "data:image") || xtr.Messages[1].Blocks[0].ToolOutput != "Loaded frame" {
		t.Fatalf("expected clean codex tool output without raw base64, got %q", xtr.Messages[1].Blocks[0].ToolOutput)
	}
	if len(xtr.Messages[1].Blocks[0].ToolImages) != 1 {
		t.Fatalf("expected 1 codex tool image, got %+v", xtr.Messages[1].Blocks[0])
	}
	m, err = ReadMedia(context.Background(), "codex-cli", "c-img", codexPath, xtr.Messages[1].Blocks[0].ToolImages[0].ID)
	if err != nil || m.MimeType != "image/jpeg" || !bytes.Equal(m.Data, sampleJPEGBytes) {
		t.Fatalf("codex ReadMedia mismatch: err=%v mime=%q", err, m.MimeType)
	}

	// 3. Pi/OMP: blob:sha256 reference in user message + inline base64 in toolResult.
	ompRoot := filepath.Join(dir, "omp-agent")
	blobDir := filepath.Join(ompRoot, "blobs")
	sessDir := filepath.Join(ompRoot, "sessions", "proj")
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(samplePNGBytes)
	hashHex := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(blobDir, hashHex), samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	piPath := filepath.Join(sessDir, "s1.jsonl")
	piBody := "" +
		fmt.Sprintf(`{"type":"message","id":"e1","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":[{"type":"image","data":"blob:sha256:%s","mimeType":"image/png"}]}}`, hashHex) + "\n" +
		`{"type":"message","id":"e2","timestamp":"2026-11-30T10:00:01Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"tc1","name":"read","arguments":{}}]}}` + "\n" +
		fmt.Sprintf(`{"type":"message","id":"e3","timestamp":"2026-11-30T10:00:02Z","message":{"role":"toolResult","toolCallId":"tc1","toolName":"read","content":[{"type":"text","text":"Read image"},{"type":"image","data":%q,"mimeType":"image/jpeg"}]}}`, jpgB64) + "\n"
	if err := os.WriteFile(piPath, []byte(piBody), 0o600); err != nil {
		t.Fatal(err)
	}
	ptr, err := Read(context.Background(), "omp", "p-img", "", piPath, Options{})
	if err != nil || len(ptr.Messages) != 2 {
		t.Fatalf("pi read failed: err=%v tr=%+v", err, ptr)
	}
	m, err = ReadMedia(context.Background(), "omp", "p-img", piPath, ptr.Messages[0].Blocks[0].Image.ID)
	if err != nil || m.MimeType != "image/png" || !bytes.Equal(m.Data, samplePNGBytes) {
		t.Fatalf("omp blob ReadMedia mismatch: err=%v mime=%q", err, m.MimeType)
	}
	m, err = ReadMedia(context.Background(), "omp", "p-img", piPath, ptr.Messages[1].Blocks[0].ToolImages[0].ID)
	if err != nil || m.MimeType != "image/jpeg" || !bytes.Equal(m.Data, sampleJPEGBytes) {
		t.Fatalf("omp inline ReadMedia mismatch: err=%v mime=%q", err, m.MimeType)
	}

	// 4. Antigravity: user f19.f9 (f5 disk full-res + f6 fallback when f5 missing) and tool f140.f2.f4.
	agyPath := filepath.Join(dir, "agy-img.db")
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
	diskImg := filepath.Join(dir, "uploaded.png")
	if err := os.WriteFile(diskImg, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// User media 0: f5 points to diskImg (PNG), f6 has JPEG thumbnail -> must prefer f5 full-res PNG!
	media0 := append(append(append(
		encodeBytesField(1, []byte("image/png")),
		encodeBytesField(4, []byte("screen.png"))...),
		encodeBytesField(5, []byte(diskImg))...),
		encodeBytesField(6, sampleJPEGBytes)...)
	// User media 1: f5 missing, f6 has JPEG thumbnail (even though f1 claims image/png) -> sniffs JPEG!
	media1 := append(append(
		encodeBytesField(1, []byte("image/png")),
		encodeBytesField(5, []byte(filepath.Join(dir, "deleted.png")))...),
		encodeBytesField(6, sampleJPEGBytes)...)
	uInner := append(append(encodeBytesField(2, []byte("Look at both")), encodeBytesField(9, media0)...), encodeBytesField(9, media1)...)
	uPayload := encodeBytesField(19, uInner)

	tcMsg := append(append(encodeBytesField(1, []byte("call_img")), encodeBytesField(2, []byte("read_file"))...), encodeBytesField(3, []byte(`{"Path":"x.png"}`))...)
	pPayload := encodeBytesField(20, encodeBytesField(7, tcMsg))
	toolMedia := append(encodeBytesField(1, []byte("image/png")), encodeBytesField(2, samplePNGBytes)...)
	tOutInner := append(encodeBytesField(1, []byte("Showing binary file")), encodeBytesField(4, toolMedia)...)
	tPayload := append(encodeBytesField(5, encodeBytesField(4, tcMsg)), encodeBytesField(140, encodeBytesField(2, tOutInner))...)

	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (0, 14, 0, NULL, NULL, ?)`, uPayload)
	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (1, 15, 0, NULL, NULL, ?)`, pPayload)
	_, _ = agyDB.Exec(`INSERT INTO steps VALUES (2, 132, 0, NULL, NULL, ?)`, tPayload)
	agyDB.Close()

	atr, err := Read(context.Background(), "antigravity", "agy-img", "", agyPath, Options{})
	if err != nil || len(atr.Messages) != 2 || len(atr.Messages[0].Blocks) != 3 {
		t.Fatalf("antigravity read failed: err=%v tr=%+v", err, atr)
	}
	m0, err := ReadMedia(context.Background(), "antigravity", "agy-img", agyPath, atr.Messages[0].Blocks[1].Image.ID)
	if err != nil || m0.MimeType != "image/png" || !bytes.Equal(m0.Data, samplePNGBytes) {
		t.Fatalf("antigravity disk full-res ReadMedia failed: err=%v mime=%q", err, m0.MimeType)
	}
	m1, err := ReadMedia(context.Background(), "antigravity", "agy-img", agyPath, atr.Messages[0].Blocks[2].Image.ID)
	if err != nil || m1.MimeType != "image/jpeg" || !bytes.Equal(m1.Data, sampleJPEGBytes) {
		t.Fatalf("antigravity fallback thumbnail ReadMedia failed: err=%v mime=%q", err, m1.MimeType)
	}
	if len(atr.Messages[1].Blocks[0].ToolImages) != 1 {
		t.Fatalf("expected 1 antigravity tool image, got %+v", atr.Messages[1].Blocks[0])
	}
	mt, err := ReadMedia(context.Background(), "antigravity", "agy-img", agyPath, atr.Messages[1].Blocks[0].ToolImages[0].ID)
	if err != nil || mt.MimeType != "image/png" || !bytes.Equal(mt.Data, samplePNGBytes) {
		t.Fatalf("antigravity tool ReadMedia failed: err=%v mime=%q", err, mt.MimeType)
	}

	// 5. Security: non-image payload (e.g. text/SVG) must be rejected by makeImageMedia / ReadMedia.
	if _, err := decodeBase64Image(base64.StdEncoding.EncodeToString([]byte("<svg><script>alert(1)</script></svg>"))); err == nil {
		t.Fatalf("expected SVG payload to be rejected")
	}
	if _, err := readOMPBlobImage(piPath, "blob:sha256:../secret"); err == nil {
		t.Fatalf("expected invalid blob hash to be rejected")
	}
}

func TestReadMarkdownLinkedImages(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "tb375fc-ipados")
	imgDir := filepath.Join(ws, "work", "evidence", "lock-scanout-20261201")
	if err := os.MkdirAll(imgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pngFile := filepath.Join(imgDir, "verified-six.png")
	if err := os.WriteFile(pngFile, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	jpgFile := filepath.Join(imgDir, "inline shot.jpg")
	if err := os.WriteFile(jpgFile, sampleJPEGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	unreferencedFile := filepath.Join(imgDir, "secret.png")
	if err := os.WriteFile(unreferencedFile, samplePNGBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fakePNG := filepath.Join(imgDir, "not-an-image.png")
	if err := os.WriteFile(fakePNG, []byte("<svg><script>alert(1)</script></svg>"), 0o600); err != nil {
		t.Fatal(err)
	}

	piPath := filepath.Join(dir, "pi-links.jsonl")
	msgText := "确认正常。\n\n" +
		"[六张实机抓帧对照](work/evidence/lock-scanout-20261201/verified-six.png)\n\n" +
		"![内联截图](<work/evidence/lock-scanout-20261201/inline shot.jpg>)\n\n" +
		"[坏图](work/evidence/lock-scanout-20261201/not-an-image.png)\n" +
		"[不存在](work/evidence/lock-scanout-20261201/missing.png)\n" +
		"```md\n[代码块中](work/evidence/lock-scanout-20261201/secret.png)\n```\n" +
		"inline `[行内代码](work/evidence/lock-scanout-20261201/secret.png)`\n"
	piBody := fmt.Sprintf(`{"type":"session","version":3,"id":"s1","cwd":%q}`, ws) + "\n" +
		fmt.Sprintf(`{"type":"message","id":"m1","timestamp":"2026-12-01T03:14:22Z","message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`, msgText) + "\n"
	if err := os.WriteFile(piPath, []byte(piBody), 0o600); err != nil {
		t.Fatal(err)
	}

	tr, err := Read(context.Background(), "pi", "s1", "", piPath, Options{})
	if err != nil || !tr.Available || len(tr.Messages) != 1 {
		t.Fatalf("Read failed: err=%v tr=%+v", err, tr)
	}
	blocks := tr.Messages[0].Blocks
	// Expect 1 text block (with 2 InlineImages: link + inline ![...]) and 1 appended standalone image block (only for link-style ref, not duplicated for ![...]).
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks (text + standalone linked image), got %d: %+v", len(blocks), blocks)
	}
	if blocks[0].Type != "text" || len(blocks[0].InlineImages) != 2 {
		t.Fatalf("expected 2 inline images on text block, got %+v", blocks[0].InlineImages)
	}
	if blocks[1].Type != "image" || blocks[1].Image == nil {
		t.Fatalf("expected appended image block for hyperlink, got %+v", blocks[1])
	}
	if blocks[1].Image.Alt != "六张实机抓帧对照" || blocks[1].Image.MimeType != "image/png" {
		t.Fatalf("unexpected linked image metadata: %+v", blocks[1].Image)
	}

	// Verify both resolved IDs stream through ReadMedia.
	m1, err := ReadMedia(context.Background(), "pi", "s1", piPath, blocks[1].Image.ID)
	if err != nil || m1.MimeType != "image/png" || !bytes.Equal(m1.Data, samplePNGBytes) {
		t.Fatalf("ReadMedia for link image failed: err=%v mime=%q", err, m1.MimeType)
	}
	inlineID := blocks[0].InlineImages[1].ID
	m2, err := ReadMedia(context.Background(), "pi", "s1", piPath, inlineID)
	if err != nil || m2.MimeType != "image/jpeg" || !bytes.Equal(m2.Data, sampleJPEGBytes) {
		t.Fatalf("ReadMedia for inline image failed: err=%v mime=%q", err, m2.MimeType)
	}

	// Security: unreferenced image on disk (even mentioned inside a code block) must NOT be served.
	secretID := formatMarkdownMediaID(normalizeMediaPathKey(unreferencedFile))
	if _, err := ReadMedia(context.Background(), "pi", "s1", piPath, secretID); err == nil {
		t.Fatalf("expected code-block / unreferenced image %s to be rejected", secretID)
	}
}
