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

type claudeImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type claudeBlock struct {
	Type      string             `json:"type"`
	Text      string             `json:"text"`
	Thinking  string             `json:"thinking"`
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Input     json.RawMessage    `json:"input"`
	ToolUseID string             `json:"tool_use_id"`
	Content   json.RawMessage    `json:"content"`
	IsError   bool               `json:"is_error"`
	Source    *claudeImageSource `json:"source"`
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
		imgIdx := 0

		if role == "user" {
			var userBlocks []Block
			for _, cb := range cblocks {
				switch cb.Type {
				case "tool_result":
					outTxt, outImgs := extractClaudeToolContent(cb.Content, lineNo, &imgIdx)
					if !attachToolResult(msgs, toolIndex, cb.ToolUseID, outTxt, outImgs, cb.IsError, opts.MaxToolOutput) {
						// Orphaned tool result — keep visible rather than dropping.
						clipped, trunc := truncateUTF8(outTxt, opts.MaxToolOutput)
						userBlocks = append(userBlocks, Block{
							Type:            "tool_call",
							ToolCallID:      cb.ToolUseID,
							ToolName:        "tool_result",
							ToolOutput:      clipped,
							ToolImages:      outImgs,
							IsError:         cb.IsError,
							OutputTruncated: trunc,
						})
					}
				case "text":
					if strings.TrimSpace(cb.Text) != "" {
						clipped, _ := truncateUTF8(cb.Text, opts.MaxTextBlock)
						userBlocks = append(userBlocks, Block{Type: "text", Text: clipped})
					}
				case "image":
					if ref, ok := claudeImageRef(cb.Source, lineNo, &imgIdx); ok {
						userBlocks = append(userBlocks, Block{Type: "image", Image: &ref})
					}
				}
			}
			if len(userBlocks) > 0 {
				msgs = append(msgs, Message{
					ID:        firstNonEmpty(row.UUID, fmt.Sprintf("claude-%d", lineNo)),
					Role:      "user",
					Timestamp: ts,
					Blocks:    userBlocks,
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
			case "image":
				if ref, ok := claudeImageRef(cb.Source, lineNo, &imgIdx); ok {
					target.Blocks = append(target.Blocks, Block{Type: "image", Image: &ref})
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

func claudeImageRef(src *claudeImageSource, lineNo int, imgIdx *int) (ImageRef, bool) {
	if src == nil || !strings.EqualFold(strings.TrimSpace(src.Type), "base64") || strings.TrimSpace(src.Data) == "" {
		return ImageRef{}, false
	}
	ref := ImageRef{
		ID:       formatLineMediaID(lineNo, *imgIdx),
		MimeType: strings.TrimSpace(src.MediaType),
	}
	*imgIdx++
	return ref, true
}

func extractClaudeToolContent(raw json.RawMessage, lineNo int, imgIdx *int) (string, []ImageRef) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '[' {
		var items []struct {
			Type   string             `json:"type"`
			Text   string             `json:"text"`
			Source *claudeImageSource `json:"source"`
		}
		if json.Unmarshal(trimmed, &items) == nil {
			var parts []string
			var imgs []ImageRef
			for _, it := range items {
				switch it.Type {
				case "image":
					if ref, ok := claudeImageRef(it.Source, lineNo, imgIdx); ok {
						imgs = append(imgs, ref)
					}
				default:
					if strings.TrimSpace(it.Text) != "" {
						parts = append(parts, it.Text)
					}
				}
			}
			return strings.Join(parts, "\n"), imgs
		}
	}
	return extractContentText(trimmed), nil
}

func readClaudeMedia(ctx context.Context, path, mediaID string) (Media, error) {
	lineNo, targetIdx, ok := parseLineMediaID(mediaID)
	if !ok {
		return Media{}, ErrMediaNotFound
	}
	line, err := readJSONLLine(ctx, path, lineNo)
	if err != nil {
		return Media{}, err
	}
	var row claudeRow
	if json.Unmarshal(line, &row) != nil || row.Message == nil {
		return Media{}, ErrMediaNotFound
	}
	var cblocks []claudeBlock
	if json.Unmarshal(bytes.TrimSpace(row.Message.Content), &cblocks) != nil {
		return Media{}, ErrMediaNotFound
	}
	cur := 0
	for _, cb := range cblocks {
		switch cb.Type {
		case "image":
			if cb.Source != nil && strings.EqualFold(strings.TrimSpace(cb.Source.Type), "base64") && strings.TrimSpace(cb.Source.Data) != "" {
				if cur == targetIdx {
					return decodeBase64Image(cb.Source.Data)
				}
				cur++
			}
		case "tool_result":
			trimmed := bytes.TrimSpace(cb.Content)
			if len(trimmed) > 0 && trimmed[0] == '[' {
				var items []struct {
					Type   string             `json:"type"`
					Source *claudeImageSource `json:"source"`
				}
				if json.Unmarshal(trimmed, &items) == nil {
					for _, it := range items {
						if it.Type == "image" && it.Source != nil && strings.EqualFold(strings.TrimSpace(it.Source.Type), "base64") && strings.TrimSpace(it.Source.Data) != "" {
							if cur == targetIdx {
								return decodeBase64Image(it.Source.Data)
							}
							cur++
						}
					}
				}
			}
		}
	}
	return Media{}, ErrMediaNotFound
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
