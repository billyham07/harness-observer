package transcript

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type codexRow struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

type codexPayload struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Model     string          `json:"model"`
	Name      string          `json:"name"`
	CallID    string          `json:"call_id"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	Output    json.RawMessage `json:"output"`
	Content   json.RawMessage `json:"content"`
	Summary   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`
	Info *struct {
		Model     string `json:"model"`
		ModelName string `json:"model_name"`
		Last      *struct {
			Input      int64 `json:"input_tokens"`
			Cached     int64 `json:"cached_input_tokens"`
			CacheWrite int64 `json:"cache_write_input_tokens"`
			Output     int64 `json:"output_tokens"`
			Reasoning  int64 `json:"reasoning_output_tokens"`
		} `json:"last_token_usage"`
	} `json:"info"`
}

func readCodexJSONL(ctx context.Context, path string, opts Options) ([]Message, error) {
	var msgs []Message
	toolIndex := map[string]blockRef{}
	activeModel := ""

	ensureAssistant := func(ts *time.Time, id string) int {
		if len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" {
			return len(msgs) - 1
		}
		msgs = append(msgs, Message{
			ID:        id,
			Role:      "assistant",
			Timestamp: ts,
			Model:     activeModel,
		})
		return len(msgs) - 1
	}

	err := scanJSONL(ctx, path, func(line []byte, lineNo int) {
		var row codexRow
		if json.Unmarshal(line, &row) != nil || len(row.Payload) == 0 {
			return
		}
		var p codexPayload
		if json.Unmarshal(row.Payload, &p) != nil {
			return
		}
		ts := parseTimePtr(row.Timestamp)
		if p.Model != "" {
			activeModel = p.Model
		}

		switch row.Type {
		case "turn_context", "session_meta":
			return
		case "event_msg":
			if p.Type == "token_count" && p.Info != nil {
				if p.Info.Model != "" {
					activeModel = p.Info.Model
				} else if p.Info.ModelName != "" {
					activeModel = p.Info.ModelName
				}
				if p.Info.Last != nil && len(msgs) > 0 {
					for i := len(msgs) - 1; i >= 0; i-- {
						if msgs[i].Role == "assistant" && msgs[i].Usage == nil {
							l := p.Info.Last
							freshIn := l.Input - l.Cached
							if freshIn < 0 {
								freshIn = 0
							}
							msgs[i].Usage = &Usage{
								InputTokens:      freshIn,
								CacheReadTokens:  l.Cached,
								CacheWriteTokens: l.CacheWrite,
								OutputTokens:     l.Output,
								ReasoningTokens:  l.Reasoning,
							}
							if msgs[i].Model == "" {
								msgs[i].Model = activeModel
							}
							break
						}
					}
				}
			}
			return
		case "response_item":
			switch p.Type {
			case "message":
				role := strings.ToLower(strings.TrimSpace(p.Role))
				if role != "user" && role != "assistant" {
					return
				}
				txt, imgs, _ := extractCodexItems(p.Content, lineNo)
				txt = strings.TrimSpace(txt)
				if txt == "" && len(imgs) == 0 {
					return
				}
				var blks []Block
				if txt != "" {
					clipped, _ := truncateUTF8(txt, opts.MaxTextBlock)
					blks = append(blks, Block{Type: "text", Text: clipped})
				}
				for i := range imgs {
					ref := imgs[i]
					blks = append(blks, Block{Type: "image", Image: &ref})
				}
				if role == "user" {
					msgs = append(msgs, Message{
						ID:        firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)),
						Role:      "user",
						Timestamp: ts,
						Blocks:    blks,
					})
				} else {
					idx := ensureAssistant(ts, firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)))
					msgs[idx].Blocks = append(msgs[idx].Blocks, blks...)
					if msgs[idx].Model == "" {
						msgs[idx].Model = activeModel
					}
				}
			case "reasoning":
				var parts []string
				for _, s := range p.Summary {
					if t := strings.TrimSpace(s.Text); t != "" {
						parts = append(parts, t)
					}
				}
				if len(parts) == 0 {
					return
				}
				clipped, _ := truncateUTF8(strings.Join(parts, "\n\n"), opts.MaxTextBlock)
				idx := ensureAssistant(ts, firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)))
				msgs[idx].Blocks = append(msgs[idx].Blocks, Block{Type: "thinking", Text: clipped})
			case "function_call", "custom_tool_call", "mcp_tool_call":
				idx := ensureAssistant(ts, firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)))
				rawIn := p.Arguments
				if len(rawIn) == 0 {
					rawIn = p.Input
				}
				msgs[idx].Blocks = append(msgs[idx].Blocks, Block{
					Type:       "tool_call",
					ToolCallID: p.CallID,
					ToolName:   firstNonEmpty(p.Name, p.Type),
					ToolInput:  formatJSONRaw(rawIn, opts.MaxToolInput),
				})
				if p.CallID != "" {
					toolIndex[p.CallID] = blockRef{msgIdx: idx, blockIdx: len(msgs[idx].Blocks) - 1}
				}
			case "function_call_output", "custom_tool_call_output":
				outTxt, outImgs, matchedItems := extractCodexItems(p.Output, lineNo)
				if !matchedItems {
					outTxt = formatJSONRaw(p.Output, opts.MaxToolOutput)
				}
				attachToolResult(msgs, toolIndex, p.CallID, outTxt, outImgs, false, opts.MaxToolOutput)
			}
		}
	})
	return msgs, err
}

type codexContentItem struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	ImageURL json.RawMessage `json:"image_url"`
	Data     string          `json:"data"`
	MimeType string          `json:"mime_type"`
}

func extractCodexImagePayload(item codexContentItem) (payload, mime string, ok bool) {
	urlStr := extractCodexImageURL(item.ImageURL)
	if urlStr != "" && strings.HasPrefix(strings.ToLower(urlStr), "data:image/") {
		return urlStr, parseDataURLMIME(urlStr), true
	}
	if strings.TrimSpace(item.Data) != "" && (item.Type == "input_image" || item.Type == "image") {
		return strings.TrimSpace(item.Data), strings.TrimSpace(item.MimeType), true
	}
	return "", "", false
}

func extractCodexImageURL(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return strings.TrimSpace(s)
		}
	}
	if trimmed[0] == '{' {
		var obj struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(trimmed, &obj) == nil {
			return strings.TrimSpace(obj.URL)
		}
	}
	return ""
}

func extractCodexItems(raw json.RawMessage, lineNo int) (text string, images []ImageRef, matched bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil, false
	}
	if trimmed[0] == '[' {
		var items []codexContentItem
		if json.Unmarshal(trimmed, &items) == nil {
			var parts []string
			imgIdx := 0
			recognized := false
			for _, it := range items {
				if _, mime, ok := extractCodexImagePayload(it); ok {
					recognized = true
					images = append(images, ImageRef{
						ID:       formatLineMediaID(lineNo, imgIdx),
						MimeType: mime,
					})
					imgIdx++
					continue
				}
				switch it.Type {
				case "input_text", "output_text", "text":
					recognized = true
					if strings.TrimSpace(it.Text) != "" {
						parts = append(parts, it.Text)
					}
				default:
					if strings.TrimSpace(it.Text) != "" {
						parts = append(parts, it.Text)
					}
				}
			}
			if recognized {
				return strings.Join(parts, "\n"), images, true
			}
		}
	}
	return extractContentText(trimmed), nil, false
}

func readCodexMedia(ctx context.Context, path, mediaID string) (Media, error) {
	lineNo, targetIdx, ok := parseLineMediaID(mediaID)
	if !ok {
		return Media{}, ErrMediaNotFound
	}
	line, err := readJSONLLine(ctx, path, lineNo)
	if err != nil {
		return Media{}, err
	}
	var row codexRow
	if json.Unmarshal(line, &row) != nil || len(row.Payload) == 0 {
		return Media{}, ErrMediaNotFound
	}
	var p codexPayload
	if json.Unmarshal(row.Payload, &p) != nil {
		return Media{}, ErrMediaNotFound
	}
	raw := p.Content
	if p.Type == "function_call_output" || p.Type == "custom_tool_call_output" {
		raw = p.Output
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return Media{}, ErrMediaNotFound
	}
	var items []codexContentItem
	if json.Unmarshal(trimmed, &items) != nil {
		return Media{}, ErrMediaNotFound
	}
	cur := 0
	for _, it := range items {
		payload, _, ok := extractCodexImagePayload(it)
		if !ok {
			continue
		}
		if cur == targetIdx {
			if strings.HasPrefix(strings.ToLower(payload), "data:") {
				return decodeDataURLImage(payload)
			}
			return decodeBase64Image(payload)
		}
		cur++
	}
	return Media{}, ErrMediaNotFound
}
