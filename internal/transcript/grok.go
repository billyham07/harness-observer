package transcript

import (
	"bytes"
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

	appendImage := func(role string, ref ImageRef, ts *time.Time, lineNo int) {
		if len(msgs) == 0 || msgs[len(msgs)-1].Role != role {
			msgs = append(msgs, Message{
				ID:        fmt.Sprintf("grok-%d", lineNo),
				Role:      role,
				Timestamp: ts,
			})
		}
		m := &msgs[len(msgs)-1]
		r := ref
		m.Blocks = append(m.Blocks, Block{Type: "image", Image: &r})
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
			if img, ok := extractGrokImageRef(u.Content, lineNo); ok {
				appendImage("user", img, ts, lineNo)
			} else {
				appendChunk("user", "text", extractGrokText(u.Content), ts, lineNo)
			}
		case "agent_thought_chunk":
			appendChunk("assistant", "thinking", extractGrokText(u.Content), ts, lineNo)
		case "agent_message_chunk":
			if img, ok := extractGrokImageRef(u.Content, lineNo); ok {
				appendImage("assistant", img, ts, lineNo)
			} else {
				appendChunk("assistant", "text", extractGrokText(u.Content), ts, lineNo)
			}
		case "tool_call", "tool_call_update":
			isErr := strings.EqualFold(u.Status, "error") || strings.EqualFold(u.Status, "failed")
			outRaw := u.RawOutput
			if len(outRaw) == 0 {
				outRaw = u.Content
			}
			outImgs := extractGrokImages(outRaw, lineNo)
			if ref, ok := toolIndex[u.ToolCallID]; ok && u.ToolCallID != "" {
				blk := &msgs[ref.msgIdx].Blocks[ref.blockIdx]
				if strings.TrimSpace(u.Title) != "" {
					blk.ToolName = strings.TrimSpace(u.Title)
				}
				if in := formatJSONRaw(u.RawInput, opts.MaxToolInput); in != "" {
					blk.ToolInput = in
				}
				if len(outImgs) > 0 {
					blk.ToolImages = append(blk.ToolImages, outImgs...)
				} else if out := formatJSONRaw(outRaw, opts.MaxToolOutput); out != "" {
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
			var outTxt string
			var trunc bool
			if len(outImgs) == 0 {
				outTxt, trunc = truncateUTF8(formatJSONRaw(outRaw, opts.MaxToolOutput), opts.MaxToolOutput)
			}
			msgs[mIdx].Blocks = append(msgs[mIdx].Blocks, Block{
				Type:            "tool_call",
				ToolCallID:      u.ToolCallID,
				ToolName:        firstNonEmpty(u.Title, "tool"),
				ToolInput:       formatJSONRaw(u.RawInput, opts.MaxToolInput),
				ToolOutput:      outTxt,
				ToolImages:      outImgs,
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

type grokImageItem struct {
	Type     string `json:"type"`
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

func extractGrokImageRef(raw json.RawMessage, lineNo int) (ImageRef, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ImageRef{}, false
	}
	var item grokImageItem
	if json.Unmarshal(trimmed, &item) != nil || item.Type != "image" || strings.TrimSpace(item.Data) == "" {
		return ImageRef{}, false
	}
	return ImageRef{
		ID:       formatLineMediaID(lineNo, 0),
		MimeType: strings.TrimSpace(item.MimeType),
	}, true
}

func extractGrokImages(raw json.RawMessage, lineNo int) []ImageRef {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if ref, ok := extractGrokImageRef(trimmed, lineNo); ok {
		return []ImageRef{ref}
	}
	if trimmed[0] == '[' {
		var items []grokImageItem
		if json.Unmarshal(trimmed, &items) == nil {
			var out []ImageRef
			idx := 0
			for _, it := range items {
				if it.Type == "image" && strings.TrimSpace(it.Data) != "" {
					out = append(out, ImageRef{
						ID:       formatLineMediaID(lineNo, idx),
						MimeType: strings.TrimSpace(it.MimeType),
					})
					idx++
				}
			}
			return out
		}
	}
	return nil
}

func readGrokMedia(ctx context.Context, path, mediaID string) (Media, error) {
	lineNo, targetIdx, ok := parseLineMediaID(mediaID)
	if !ok {
		return Media{}, ErrMediaNotFound
	}
	line, err := readJSONLLine(ctx, path, lineNo)
	if err != nil {
		return Media{}, err
	}
	var row grokRow
	if json.Unmarshal(line, &row) != nil || row.Params == nil || row.Params.Update == nil {
		return Media{}, ErrMediaNotFound
	}
	u := row.Params.Update
	raw := u.Content
	if (u.SessionUpdate == "tool_call" || u.SessionUpdate == "tool_call_update") && len(u.RawOutput) > 0 {
		raw = u.RawOutput
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return Media{}, ErrMediaNotFound
	}
	decodeItem := func(data string) (Media, error) {
		s := strings.TrimSpace(data)
		if strings.HasPrefix(strings.ToLower(s), "data:") {
			return decodeDataURLImage(s)
		}
		return decodeBase64Image(s)
	}
	if trimmed[0] == '{' {
		if targetIdx != 0 {
			return Media{}, ErrMediaNotFound
		}
		var item grokImageItem
		if json.Unmarshal(trimmed, &item) == nil && item.Type == "image" && strings.TrimSpace(item.Data) != "" {
			return decodeItem(item.Data)
		}
		return Media{}, ErrMediaNotFound
	}
	if trimmed[0] == '[' {
		var items []grokImageItem
		if json.Unmarshal(trimmed, &items) == nil {
			cur := 0
			for _, it := range items {
				if it.Type != "image" || strings.TrimSpace(it.Data) == "" {
					continue
				}
				if cur == targetIdx {
					return decodeItem(it.Data)
				}
				cur++
			}
		}
	}
	return Media{}, ErrMediaNotFound
}
