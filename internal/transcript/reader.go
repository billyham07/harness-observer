package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Read decodes the on-disk conversation file for one session into a normalized
// Transcript. It never mutates the underlying file and degrades gracefully if
// the file is absent, truncated, or contains malformed lines.
func Read(ctx context.Context, harness, sessionID, sessionTitle, sourceFile string, opts Options) (Transcript, error) {
	opts = opts.withDefaults()
	out := Transcript{
		Harness:      harness,
		SessionID:    sessionID,
		SessionTitle: sessionTitle,
		SourceFile:   sourceFile,
		Messages:     []Message{},
	}
	if strings.TrimSpace(sourceFile) == "" {
		out.Format = "unknown"
		out.Notice = "No local source file is recorded for this session."
		return out, nil
	}
	if info, err := os.Stat(sourceFile); err != nil || info.IsDir() {
		out.Format = detectFormat(harness, sourceFile)
		out.Notice = "Local source file is no longer present on disk."
		return out, nil
	}

	msgs, format, notice, err := readRawMessagesWithMeta(ctx, harness, sessionID, sourceFile, opts)
	if err != nil {
		out.Format = format
		out.Notice = err.Error()
		return out, nil
	}
	if format == "unknown" {
		out.Format = "unknown"
		out.Notice = notice
		return out, nil
	}

	cwd := strings.TrimSpace(opts.SessionCWD)
	if cwd == "" {
		cwd = extractSessionCWD(ctx, harness, sourceFile)
	}
	enrichMarkdownLinkedImages(msgs, cwd)

	// Drop empty messages and apply cap.
	cleaned := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if len(m.Blocks) == 0 {
			continue
		}
		if m.ID == "" {
			m.ID = fmt.Sprintf("msg-%d", len(cleaned)+1)
		}
		cleaned = append(cleaned, m)
	}
	out.Format = format
	out.Available = true
	out.Notice = notice
	out.TotalMessages = len(cleaned)
	if len(cleaned) > opts.MaxMessages {
		out.Truncated = true
		cleaned = cleaned[len(cleaned)-opts.MaxMessages:]
	}
	out.Messages = cleaned
	return out, nil
}

func readRawMessages(ctx context.Context, harness, sessionID, sourceFile string, opts Options) ([]Message, string, error) {
	msgs, format, _, err := readRawMessagesWithMeta(ctx, harness, sessionID, sourceFile, opts)
	return msgs, format, err
}

func readRawMessagesWithMeta(ctx context.Context, harness, sessionID, sourceFile string, opts Options) ([]Message, string, string, error) {
	family := harnessFamily(harness)
	var (
		msgs   []Message
		format string
		notice string
		err    error
	)
	switch family {
	case "claude":
		format = "claude-jsonl"
		msgs, err = readClaudeJSONL(ctx, sourceFile, opts)
	case "codex":
		format = "codex-jsonl"
		msgs, err = readCodexJSONL(ctx, sourceFile, opts)
	case "pi":
		format = "pi-jsonl"
		msgs, err = readPiJSONL(ctx, sourceFile, opts)
	case "grok":
		format = "grok-jsonl"
		msgs, err = readGrokJSONL(ctx, sourceFile, opts)
	case "opencode":
		if strings.HasSuffix(strings.ToLower(sourceFile), ".db") {
			format = "opencode-sqlite"
			msgs, err = readOpenCodeSQLite(ctx, sourceFile, sessionID, opts)
		} else {
			format = "opencode-json"
			msgs, err = readOpenCodeJSON(ctx, sourceFile, opts)
		}
	case "antigravity":
		format = "antigravity-sqlite"
		msgs, notice, err = readAntigravitySQLite(ctx, sourceFile, opts)
	default:
		return nil, "unknown", fmt.Sprintf("Transcript decoding is not implemented for harness %q.", harness), nil
	}
	return msgs, format, notice, err
}

func harnessFamily(h string) string {
	v := strings.ToLower(strings.TrimSpace(h))
	switch {
	case strings.HasPrefix(v, "claude"):
		return "claude"
	case strings.HasPrefix(v, "codex"):
		return "codex"
	case v == "pi" || v == "omp" || strings.HasPrefix(v, "pi-") || strings.HasPrefix(v, "omp-"):
		return "pi"
	case strings.HasPrefix(v, "grok"):
		return "grok"
	case strings.HasPrefix(v, "opencode"):
		return "opencode"
	case strings.HasPrefix(v, "antigravity"):
		return "antigravity"
	default:
		return v
	}
}

func detectFormat(harness, sourceFile string) string {
	switch harnessFamily(harness) {
	case "claude":
		return "claude-jsonl"
	case "codex":
		return "codex-jsonl"
	case "pi":
		return "pi-jsonl"
	case "grok":
		return "grok-jsonl"
	case "opencode":
		if strings.HasSuffix(strings.ToLower(sourceFile), ".db") {
			return "opencode-sqlite"
		}
		return "opencode-json"
	case "antigravity":
		return "antigravity-sqlite"
	default:
		return "unknown"
	}
}

// scanJSONL reads a JSONL file line by line with generous line limits so huge
// tool outputs never abort reading.
func scanJSONL(ctx context.Context, path string, fn func(line []byte, lineNo int)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 256*1024)
	lineNo := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		raw, err := reader.ReadBytes('\n')
		if len(raw) > 0 {
			lineNo++
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 {
				fn(trimmed, lineNo)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func parseTimePtr(v string) *time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func parseMillisPtr(ms int64) *time.Time {
	if ms <= 0 {
		return nil
	}
	var t time.Time
	if ms < 1e12 {
		t = time.Unix(ms, 0).UTC()
	} else {
		t = time.UnixMilli(ms).UTC()
	}
	return &t
}

func truncateUTF8(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… [truncated]", true
}

func formatJSONRaw(raw json.RawMessage, maxBytes int) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	// If it's a JSON string, unwrap it (and pretty-print if the string itself is JSON).
	var asStr string
	if trimmed[0] == '"' && json.Unmarshal(trimmed, &asStr) == nil {
		s := strings.TrimSpace(asStr)
		if (strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[")) && json.Valid([]byte(s)) {
			var buf bytes.Buffer
			if json.Indent(&buf, []byte(s), "", "  ") == nil {
				out, _ := truncateUTF8(buf.String(), maxBytes)
				return out
			}
		}
		out, _ := truncateUTF8(asStr, maxBytes)
		return out
	}
	var buf bytes.Buffer
	if json.Indent(&buf, trimmed, "", "  ") == nil {
		out, _ := truncateUTF8(buf.String(), maxBytes)
		return out
	}
	out, _ := truncateUTF8(string(trimmed), maxBytes)
	return out
}

func extractContentText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s
		}
	}
	if trimmed[0] == '[' {
		var items []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(trimmed, &items) == nil {
			var parts []string
			for _, it := range items {
				if strings.TrimSpace(it.Text) != "" {
					parts = append(parts, it.Text)
				}
			}
			return strings.Join(parts, "\n")
		}
	}
	return formatJSONRaw(trimmed, DefaultMaxToolOutput)
}

type blockRef struct {
	msgIdx   int
	blockIdx int
}

// attachToolResult pairs a tool result onto a previously emitted tool_call
// block by callID. Returns true when paired.
func attachToolResult(msgs []Message, index map[string]blockRef, callID, output string, images []ImageRef, isError bool, maxBytes int) bool {
	if callID == "" {
		return false
	}
	ref, ok := index[callID]
	if !ok || ref.msgIdx >= len(msgs) || ref.blockIdx >= len(msgs[ref.msgIdx].Blocks) {
		return false
	}
	out, truncated := truncateUTF8(output, maxBytes)
	blk := &msgs[ref.msgIdx].Blocks[ref.blockIdx]
	blk.ToolOutput = out
	blk.OutputTruncated = truncated
	if len(images) > 0 {
		blk.ToolImages = append(blk.ToolImages, images...)
	}
	if isError {
		blk.IsError = true
	}
	return true
}
