package transcript

import (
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
				txt := strings.TrimSpace(extractContentText(p.Content))
				if txt == "" {
					return
				}
				clipped, _ := truncateUTF8(txt, opts.MaxTextBlock)
				if role == "user" {
					msgs = append(msgs, Message{
						ID:        firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)),
						Role:      "user",
						Timestamp: ts,
						Blocks:    []Block{{Type: "text", Text: clipped}},
					})
				} else {
					idx := ensureAssistant(ts, firstNonEmpty(p.ID, fmt.Sprintf("codex-%d", lineNo)))
					msgs[idx].Blocks = append(msgs[idx].Blocks, Block{Type: "text", Text: clipped})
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
				outTxt := formatJSONRaw(p.Output, opts.MaxToolOutput)
				attachToolResult(msgs, toolIndex, p.CallID, outTxt, false, opts.MaxToolOutput)
			}
		}
	})
	return msgs, err
}
