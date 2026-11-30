package transcript

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type piRow struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	ModelID   string `json:"modelId"`
	Message   *struct {
		Role       string          `json:"role"`
		Model      string          `json:"model"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		IsError    bool            `json:"isError"`
		Content    json.RawMessage `json:"content"`
		Usage      *struct {
			Input      int64 `json:"input"`
			Output     int64 `json:"output"`
			CacheRead  int64 `json:"cacheRead"`
			CacheWrite int64 `json:"cacheWrite"`
			Reasoning  int64 `json:"reasoning"`
		} `json:"usage"`
	} `json:"message"`
}

type piBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
}

func readPiJSONL(ctx context.Context, path string, opts Options) ([]Message, error) {
	var msgs []Message
	toolIndex := map[string]blockRef{}
	activeModel := ""

	err := scanJSONL(ctx, path, func(line []byte, lineNo int) {
		var row piRow
		if json.Unmarshal(line, &row) != nil {
			return
		}
		if row.Type == "model_change" && row.ModelID != "" {
			activeModel = row.ModelID
			return
		}
		if row.Type != "message" || row.Message == nil {
			return
		}
		m := row.Message
		if m.Model != "" {
			activeModel = m.Model
		}
		ts := parseTimePtr(row.Timestamp)

		switch m.Role {
		case "user":
			txt := strings.TrimSpace(extractContentText(m.Content))
			if txt == "" {
				return
			}
			clipped, _ := truncateUTF8(txt, opts.MaxTextBlock)
			msgs = append(msgs, Message{
				ID:        firstNonEmpty(row.ID, fmt.Sprintf("pi-%d", lineNo)),
				Role:      "user",
				Timestamp: ts,
				Blocks:    []Block{{Type: "text", Text: clipped}},
			})
		case "toolResult":
			outTxt := extractContentText(m.Content)
			if !attachToolResult(msgs, toolIndex, m.ToolCallID, outTxt, m.IsError, opts.MaxToolOutput) && strings.TrimSpace(outTxt) != "" {
				clipped, trunc := truncateUTF8(outTxt, opts.MaxToolOutput)
				msgs = append(msgs, Message{
					ID:        firstNonEmpty(row.ID, fmt.Sprintf("pi-%d", lineNo)),
					Role:      "assistant",
					Timestamp: ts,
					Model:     activeModel,
					Blocks: []Block{{
						Type:            "tool_call",
						ToolCallID:      m.ToolCallID,
						ToolName:        firstNonEmpty(m.ToolName, "tool"),
						ToolOutput:      clipped,
						IsError:         m.IsError,
						OutputTruncated: trunc,
					}},
				})
			}
		case "assistant":
			msg := Message{
				ID:        firstNonEmpty(row.ID, fmt.Sprintf("pi-%d", lineNo)),
				Role:      "assistant",
				Timestamp: ts,
				Model:     firstNonEmpty(m.Model, activeModel),
			}
			if m.Usage != nil {
				u := m.Usage
				if u.Input > 0 || u.Output > 0 || u.CacheRead > 0 || u.CacheWrite > 0 {
					msg.Usage = &Usage{
						InputTokens:      u.Input,
						CacheReadTokens:  u.CacheRead,
						CacheWriteTokens: u.CacheWrite,
						OutputTokens:     u.Output,
						ReasoningTokens:  u.Reasoning,
					}
				}
			}
			raw := bytes.TrimSpace(m.Content)
			if len(raw) > 0 && raw[0] == '"' {
				var txt string
				if json.Unmarshal(raw, &txt) == nil && strings.TrimSpace(txt) != "" {
					clipped, _ := truncateUTF8(txt, opts.MaxTextBlock)
					msg.Blocks = append(msg.Blocks, Block{Type: "text", Text: clipped})
				}
			} else {
				var blocks []piBlock
				if json.Unmarshal(raw, &blocks) == nil {
					for _, b := range blocks {
						switch b.Type {
						case "thinking":
							if strings.TrimSpace(b.Thinking) != "" {
								clipped, _ := truncateUTF8(b.Thinking, opts.MaxTextBlock)
								msg.Blocks = append(msg.Blocks, Block{Type: "thinking", Text: clipped})
							}
						case "text":
							if strings.TrimSpace(b.Text) != "" {
								clipped, _ := truncateUTF8(b.Text, opts.MaxTextBlock)
								msg.Blocks = append(msg.Blocks, Block{Type: "text", Text: clipped})
							}
						case "toolCall", "tool_use":
							rawArgs := b.Arguments
							if len(rawArgs) == 0 {
								rawArgs = b.Input
							}
							msg.Blocks = append(msg.Blocks, Block{
								Type:       "tool_call",
								ToolCallID: b.ID,
								ToolName:   firstNonEmpty(b.Name, "tool"),
								ToolInput:  formatJSONRaw(rawArgs, opts.MaxToolInput),
							})
						}
					}
				}
			}
			if len(msg.Blocks) > 0 {
				msgIdx := len(msgs)
				msgs = append(msgs, msg)
				for bi, blk := range msg.Blocks {
					if blk.Type == "tool_call" && blk.ToolCallID != "" {
						toolIndex[blk.ToolCallID] = blockRef{msgIdx: msgIdx, blockIdx: bi}
					}
				}
			}
		}
	})
	return msgs, err
}
