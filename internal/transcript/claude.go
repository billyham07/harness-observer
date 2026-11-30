package transcript

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type claudeRow struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	UUID      string `json:"uuid"`
	Message   *struct {
		ID      string          `json:"id"`
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   *struct {
			Input         int64 `json:"input_tokens"`
			Output        int64 `json:"output_tokens"`
			CacheRead     int64 `json:"cache_read_input_tokens"`
			CacheCreate   int64 `json:"cache_creation_input_tokens"`
			OutputDetails *struct {
				Thinking int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	} `json:"message"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

func readClaudeJSONL(ctx context.Context, path string, opts Options) ([]Message, error) {
	var msgs []Message
	toolIndex := map[string]blockRef{}
	assistantByMsgID := map[string]int{}

	err := scanJSONL(ctx, path, func(line []byte, lineNo int) {
		var row claudeRow
		if json.Unmarshal(line, &row) != nil || row.Message == nil {
			return
		}
		if row.Type != "user" && row.Type != "assistant" {
			return
		}
		role := strings.ToLower(strings.TrimSpace(row.Message.Role))
		if role != "user" && role != "assistant" {
			return
		}
		ts := parseTimePtr(row.Timestamp)
		raw := bytes.TrimSpace(row.Message.Content)
		if len(raw) == 0 {
			return
		}

		// Plain string content.
		if raw[0] == '"' {
			var txt string
			if json.Unmarshal(raw, &txt) == nil && strings.TrimSpace(txt) != "" {
				clipped, _ := truncateUTF8(txt, opts.MaxTextBlock)
				msgs = append(msgs, Message{
					ID:        firstNonEmpty(row.UUID, fmt.Sprintf("claude-%d", lineNo)),
					Role:      role,
					Timestamp: ts,
					Model:     row.Message.Model,
					Blocks:    []Block{{Type: "text", Text: clipped}},
				})
			}
			return
		}

		var cblocks []claudeBlock
		if json.Unmarshal(raw, &cblocks) != nil {
			return
		}

		if role == "user" {
			var textBlocks []Block
			for _, cb := range cblocks {
				switch cb.Type {
				case "tool_result":
					outTxt := extractContentText(cb.Content)
					if !attachToolResult(msgs, toolIndex, cb.ToolUseID, outTxt, cb.IsError, opts.MaxToolOutput) {
						// Orphaned tool result — keep visible rather than dropping.
						clipped, trunc := truncateUTF8(outTxt, opts.MaxToolOutput)
						textBlocks = append(textBlocks, Block{
							Type:            "tool_call",
							ToolCallID:      cb.ToolUseID,
							ToolName:        "tool_result",
							ToolOutput:      clipped,
							IsError:         cb.IsError,
							OutputTruncated: trunc,
						})
					}
				case "text":
					if strings.TrimSpace(cb.Text) != "" {
						clipped, _ := truncateUTF8(cb.Text, opts.MaxTextBlock)
						textBlocks = append(textBlocks, Block{Type: "text", Text: clipped})
					}
				}
			}
			if len(textBlocks) > 0 {
				msgs = append(msgs, Message{
					ID:        firstNonEmpty(row.UUID, fmt.Sprintf("claude-%d", lineNo)),
					Role:      "user",
					Timestamp: ts,
					Blocks:    textBlocks,
				})
			}
			return
		}

		// Assistant row: merge multiple streaming JSONL entries sharing message.id.
		msgIdx := -1
		if row.Message.ID != "" {
			if existing, ok := assistantByMsgID[row.Message.ID]; ok {
				msgIdx = existing
			}
		}
		if msgIdx < 0 {
			msgs = append(msgs, Message{
				ID:        firstNonEmpty(row.Message.ID, row.UUID, fmt.Sprintf("claude-%d", lineNo)),
				Role:      "assistant",
				Timestamp: ts,
				Model:     row.Message.Model,
			})
			msgIdx = len(msgs) - 1
			if row.Message.ID != "" {
				assistantByMsgID[row.Message.ID] = msgIdx
			}
		}
		target := &msgs[msgIdx]
		if target.Model == "" && row.Message.Model != "" {
			target.Model = row.Message.Model
		}
		if row.Message.Usage != nil {
			u := row.Message.Usage
			if u.Input > 0 || u.Output > 0 || u.CacheRead > 0 || u.CacheCreate > 0 {
				var reasoning int64
				if u.OutputDetails != nil {
					reasoning = u.OutputDetails.Thinking
				}
				target.Usage = &Usage{
					InputTokens:      u.Input,
					CacheReadTokens:  u.CacheRead,
					CacheWriteTokens: u.CacheCreate,
					OutputTokens:     u.Output,
					ReasoningTokens:  reasoning,
				}
			}
		}

		for _, cb := range cblocks {
			switch cb.Type {
			case "thinking":
				if strings.TrimSpace(cb.Thinking) != "" {
					clipped, _ := truncateUTF8(cb.Thinking, opts.MaxTextBlock)
					target.Blocks = append(target.Blocks, Block{Type: "thinking", Text: clipped})
				}
			case "text":
				if strings.TrimSpace(cb.Text) != "" {
					clipped, _ := truncateUTF8(cb.Text, opts.MaxTextBlock)
					target.Blocks = append(target.Blocks, Block{Type: "text", Text: clipped})
				}
			case "tool_use":
				if cb.ID != "" {
					if _, dup := toolIndex[cb.ID]; dup {
						continue
					}
				}
				target.Blocks = append(target.Blocks, Block{
					Type:       "tool_call",
					ToolCallID: cb.ID,
					ToolName:   firstNonEmpty(cb.Name, "tool"),
					ToolInput:  formatJSONRaw(cb.Input, opts.MaxToolInput),
				})
				if cb.ID != "" {
					toolIndex[cb.ID] = blockRef{msgIdx: msgIdx, blockIdx: len(target.Blocks) - 1}
				}
			}
		}
	})
	return msgs, err
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
