package transcript

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type grokRow struct {
	Timestamp json.RawMessage `json:"timestamp"`
	Params    *struct {
		Update *struct {
			SessionUpdate string          `json:"sessionUpdate"`
			ToolCallID    string          `json:"toolCallId"`
			Title         string          `json:"title"`
			Status        string          `json:"status"`
			RawInput      json.RawMessage `json:"rawInput"`
			RawOutput     json.RawMessage `json:"rawOutput"`
			Content       json.RawMessage `json:"content"`
			Usage         *struct {
				InputTokens         int64 `json:"inputTokens"`
				OutputTokens        int64 `json:"outputTokens"`
				CachedReadTokens    int64 `json:"cachedReadTokens"`
				CacheCreationTokens int64 `json:"cacheCreationTokens"`
				ReasoningTokens     int64 `json:"reasoningTokens"`
			} `json:"usage"`
		} `json:"update"`
	} `json:"params"`
}

func readGrokJSONL(ctx context.Context, path string, opts Options) ([]Message, error) {
	var msgs []Message
	toolIndex := map[string]blockRef{}

	appendChunk := func(role, blockType, text string, ts *time.Time, lineNo int) {
		if text == "" {
			return
		}
		if len(msgs) == 0 || msgs[len(msgs)-1].Role != role {
			msgs = append(msgs, Message{
				ID:        fmt.Sprintf("grok-%d", lineNo),
				Role:      role,
				Timestamp: ts,
			})
		}
		m := &msgs[len(msgs)-1]
		if len(m.Blocks) > 0 && m.Blocks[len(m.Blocks)-1].Type == blockType {
			m.Blocks[len(m.Blocks)-1].Text += text
		} else {
			m.Blocks = append(m.Blocks, Block{Type: blockType, Text: text})
		}
	}

	err := scanJSONL(ctx, path, func(line []byte, lineNo int) {
		var row grokRow
		if json.Unmarshal(line, &row) != nil || row.Params == nil || row.Params.Update == nil {
			return
		}
		u := row.Params.Update
		ts := parseGrokTS(row.Timestamp)
		switch u.SessionUpdate {
		case "user_message_chunk":
			appendChunk("user", "text", extractGrokText(u.Content), ts, lineNo)
		case "agent_thought_chunk":
			appendChunk("assistant", "thinking", extractGrokText(u.Content), ts, lineNo)
		case "agent_message_chunk":
			appendChunk("assistant", "text", extractGrokText(u.Content), ts, lineNo)
		case "tool_call", "tool_call_update":
			isErr := strings.EqualFold(u.Status, "error") || strings.EqualFold(u.Status, "failed")
			if ref, ok := toolIndex[u.ToolCallID]; ok && u.ToolCallID != "" {
				blk := &msgs[ref.msgIdx].Blocks[ref.blockIdx]
				if strings.TrimSpace(u.Title) != "" {
					blk.ToolName = strings.TrimSpace(u.Title)
				}
				if in := formatJSONRaw(u.RawInput, opts.MaxToolInput); in != "" {
					blk.ToolInput = in
				}
				outRaw := u.RawOutput
				if len(outRaw) == 0 {
					outRaw = u.Content
				}
				if out := formatJSONRaw(outRaw, opts.MaxToolOutput); out != "" {
					clipped, trunc := truncateUTF8(out, opts.MaxToolOutput)
					blk.ToolOutput = clipped
					blk.OutputTruncated = trunc
				}
				if isErr {
					blk.IsError = true
				}
				return
			}
			if len(msgs) == 0 || msgs[len(msgs)-1].Role != "assistant" {
				msgs = append(msgs, Message{
					ID:        fmt.Sprintf("grok-%d", lineNo),
					Role:      "assistant",
					Timestamp: ts,
				})
			}
			mIdx := len(msgs) - 1
			outRaw := u.RawOutput
			if len(outRaw) == 0 {
				outRaw = u.Content
			}
			outTxt, trunc := truncateUTF8(formatJSONRaw(outRaw, opts.MaxToolOutput), opts.MaxToolOutput)
			msgs[mIdx].Blocks = append(msgs[mIdx].Blocks, Block{
				Type:            "tool_call",
				ToolCallID:      u.ToolCallID,
				ToolName:        firstNonEmpty(u.Title, "tool"),
				ToolInput:       formatJSONRaw(u.RawInput, opts.MaxToolInput),
				ToolOutput:      outTxt,
				IsError:         isErr,
				OutputTruncated: trunc,
			})
			if u.ToolCallID != "" {
				toolIndex[u.ToolCallID] = blockRef{msgIdx: mIdx, blockIdx: len(msgs[mIdx].Blocks) - 1}
			}
		case "turn_completed":
			if u.Usage != nil && len(msgs) > 0 {
				for i := len(msgs) - 1; i >= 0; i-- {
					if msgs[i].Role == "assistant" && msgs[i].Usage == nil {
						freshIn := u.Usage.InputTokens - u.Usage.CachedReadTokens
						if freshIn < 0 {
							freshIn = 0
						}
						msgs[i].Usage = &Usage{
							InputTokens:      freshIn,
							CacheReadTokens:  u.Usage.CachedReadTokens,
							CacheWriteTokens: u.Usage.CacheCreationTokens,
							OutputTokens:     u.Usage.OutputTokens,
							ReasoningTokens:  u.Usage.ReasoningTokens,
						}
						break
					}
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range msgs {
		for j := range msgs[i].Blocks {
			b := &msgs[i].Blocks[j]
			if b.Type == "text" || b.Type == "thinking" {
				b.Text, _ = truncateUTF8(strings.TrimSpace(b.Text), opts.MaxTextBlock)
			}
		}
	}
	return msgs, nil
}

func extractGrokText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Text != "" {
		return obj.Text
	}
	return extractContentText(raw)
}

func parseGrokTS(raw json.RawMessage) *time.Time {
	if len(raw) == 0 {
		return nil
	}
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil {
		return parseTimePtr(asStr)
	}
	var asNum float64
	if json.Unmarshal(raw, &asNum) == nil && asNum > 0 {
		return parseMillisPtr(int64(asNum))
	}
	return nil
}
