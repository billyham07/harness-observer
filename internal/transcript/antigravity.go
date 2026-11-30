package transcript

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	agyStepUserInput       = 14
	agyStepPlannerResponse = 15
	agyStepToolExecution   = 132

	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

type protoField struct {
	num      uint64
	wireType uint64
	varint   uint64
	bytes    []byte
}

func decodeProto(buf []byte) ([]protoField, error) {
	var out []protoField
	pos := 0
	for pos < len(buf) {
		tag, n := binary.Uvarint(buf[pos:])
		if n <= 0 {
			return out, errors.New("truncated proto")
		}
		pos += n
		num := tag >> 3
		wt := tag & 7
		if num == 0 {
			return out, errors.New("invalid field 0")
		}
		f := protoField{num: num, wireType: wt}
		switch wt {
		case wireVarint:
			v, vn := binary.Uvarint(buf[pos:])
			if vn <= 0 {
				return out, errors.New("truncated varint")
			}
			pos += vn
			f.varint = v
		case wireFixed64:
			if pos+8 > len(buf) {
				return out, errors.New("truncated f64")
			}
			f.varint = binary.LittleEndian.Uint64(buf[pos : pos+8])
			pos += 8
		case wireBytes:
			ln, lnN := binary.Uvarint(buf[pos:])
			if lnN <= 0 || ln > uint64(len(buf)-pos-lnN) {
				return out, errors.New("truncated bytes")
			}
			pos += lnN
			f.bytes = buf[pos : pos+int(ln)]
			pos += int(ln)
		case wireFixed32:
			if pos+4 > len(buf) {
				return out, errors.New("truncated f32")
			}
			f.varint = uint64(binary.LittleEndian.Uint32(buf[pos : pos+4]))
			pos += 4
		default:
			return out, errors.New("unsupported wire type")
		}
		out = append(out, f)
	}
	return out, nil
}

func readAntigravitySQLite(ctx context.Context, path string, opts Options) ([]Message, string, error) {
	if strings.HasSuffix(strings.ToLower(path), ".pb") {
		return nil, "Legacy encrypted .pb Antigravity conversations cannot be decoded.", nil
	}
	db, err := openSQLiteReadOnly(path)
	if err != nil {
		return nil, "", fmt.Errorf("antigravity sqlite open: %w", err)
	}
	defer db.Close()

	stepModels := readAgyGenModels(ctx, db)

	rows, err := db.QueryContext(ctx, `SELECT idx, step_type, metadata, error_details, step_payload FROM steps ORDER BY idx ASC`)
	if err != nil {
		return nil, "", fmt.Errorf("antigravity sqlite steps: %w", err)
	}
	defer rows.Close()

	var msgs []Message
	toolIndex := map[string]blockRef{}

	for rows.Next() {
		var (
			idx, stepType                   int
			metadata, errorDetails, payload []byte
		)
		if rows.Scan(&idx, &stepType, &metadata, &errorDetails, &payload) != nil {
			continue
		}
		ts, usage := parseAgyStepMeta(metadata)

		switch stepType {
		case agyStepUserInput:
			text := parseAgyUserInput(payload)
			if strings.TrimSpace(text) == "" {
				continue
			}
			clipped, _ := truncateUTF8(text, opts.MaxTextBlock)
			msgs = append(msgs, Message{
				ID:        fmt.Sprintf("step-%d", idx),
				Role:      "user",
				Timestamp: ts,
				Blocks:    []Block{{Type: "text", Text: clipped}},
			})

		case agyStepPlannerResponse:
			text, thought, calls := parseAgyPlannerResponse(payload, opts)
			var blocks []Block
			if strings.TrimSpace(thought) != "" {
				clipped, _ := truncateUTF8(thought, opts.MaxTextBlock)
				blocks = append(blocks, Block{Type: "thinking", Text: clipped})
			}
			if strings.TrimSpace(text) != "" {
				clipped, _ := truncateUTF8(text, opts.MaxTextBlock)
				blocks = append(blocks, Block{Type: "text", Text: clipped})
			}
			blocks = append(blocks, calls...)
			if len(blocks) == 0 {
				continue
			}
			msgIdx := len(msgs)
			msgs = append(msgs, Message{
				ID:        fmt.Sprintf("step-%d", idx),
				Role:      "assistant",
				Timestamp: ts,
				Model:     stepModels[idx],
				Usage:     usage,
				Blocks:    blocks,
			})
			for bi, blk := range blocks {
				if blk.Type == "tool_call" && blk.ToolCallID != "" {
					toolIndex[blk.ToolCallID] = blockRef{msgIdx: msgIdx, blockIdx: bi}
				}
			}

		case agyStepToolExecution:
			callID, toolName, toolArgs, toolOut := parseAgyToolStep(payload, opts)
			isErr := len(errorDetails) > 0
			if isErr && strings.TrimSpace(toolOut) == "" {
				if utf8.Valid(errorDetails) {
					toolOut = strings.TrimSpace(string(errorDetails))
				} else {
					toolOut = "Tool execution failed (binary error payload)."
				}
			}
			if attachToolResult(msgs, toolIndex, callID, toolOut, isErr, opts.MaxToolOutput) {
				continue
			}
			if toolName == "" && strings.TrimSpace(toolOut) == "" {
				continue
			}
			clippedOut, trunc := truncateUTF8(toolOut, opts.MaxToolOutput)
			blk := Block{
				Type:            "tool_call",
				ToolCallID:      callID,
				ToolName:        firstNonEmpty(toolName, "tool"),
				ToolInput:       toolArgs,
				ToolOutput:      clippedOut,
				IsError:         isErr,
				OutputTruncated: trunc,
			}
			if len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" {
				msgs[len(msgs)-1].Blocks = append(msgs[len(msgs)-1].Blocks, blk)
			} else {
				msgs = append(msgs, Message{
					ID:        fmt.Sprintf("step-%d", idx),
					Role:      "assistant",
					Timestamp: ts,
					Model:     stepModels[idx],
					Blocks:    []Block{blk},
				})
			}
		}
	}
	return msgs, "", rows.Err()
}

func readAgyGenModels(ctx context.Context, db *sql.DB) map[int]string {
	out := map[int]string{}
	rows, err := db.QueryContext(ctx, `SELECT data FROM gen_metadata`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if rows.Scan(&data) != nil || len(data) == 0 {
			continue
		}
		outer, err := decodeProto(data)
		if err != nil {
			continue
		}
		var innerBuf []byte
		var idxs []int
		for _, f := range outer {
			switch f.num {
			case 1:
				if f.wireType == wireBytes {
					innerBuf = f.bytes
				}
			case 2:
				if f.wireType == wireVarint {
					idxs = append(idxs, int(f.varint))
				} else if f.wireType == wireBytes {
					pos := 0
					for pos < len(f.bytes) {
						v, n := binary.Uvarint(f.bytes[pos:])
						if n <= 0 {
							break
						}
						pos += n
						idxs = append(idxs, int(v))
					}
				}
			}
		}
		if len(innerBuf) == 0 {
			continue
		}
		inner, err := decodeProto(innerBuf)
		if err != nil {
			continue
		}
		modelID := ""
		for _, f := range inner {
			if f.num == 19 && f.wireType == wireBytes {
				modelID = strings.TrimSpace(string(f.bytes))
			}
		}
		if modelID != "" {
			for _, si := range idxs {
				out[si] = modelID
			}
		}
	}
	return out
}

func parseAgyStepMeta(data []byte) (*time.Time, *Usage) {
	if len(data) == 0 {
		return nil, nil
	}
	fields, err := decodeProto(data)
	if err != nil {
		return nil, nil
	}
	var created, completed, finished time.Time
	var usage *Usage
	for _, f := range fields {
		if f.wireType != wireBytes {
			continue
		}
		switch f.num {
		case 1:
			created = decodeAgyTimestamp(f.bytes)
		case 7:
			completed = decodeAgyTimestamp(f.bytes)
		case 8:
			finished = decodeAgyTimestamp(f.bytes)
		case 9:
			usage = parseAgyUsage(f.bytes)
		}
	}
	ts := completed
	if ts.IsZero() {
		ts = finished
	}
	if ts.IsZero() {
		ts = created
	}
	var tsPtr *time.Time
	if !ts.IsZero() {
		tsPtr = &ts
	}
	return tsPtr, usage
}

func decodeAgyTimestamp(buf []byte) time.Time {
	fields, err := decodeProto(buf)
	if err != nil {
		return time.Time{}
	}
	var sec, nanos int64
	for _, f := range fields {
		if f.wireType != wireVarint {
			continue
		}
		if f.num == 1 {
			sec = int64(f.varint)
		} else if f.num == 2 {
			nanos = int64(f.varint)
		}
	}
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, nanos).UTC()
}

func parseAgyUsage(buf []byte) *Usage {
	fields, err := decodeProto(buf)
	if err != nil {
		return nil
	}
	u := &Usage{}
	for _, f := range fields {
		if f.wireType != wireVarint {
			continue
		}
		switch f.num {
		case 2:
			u.InputTokens = int64(f.varint)
		case 3:
			u.OutputTokens = int64(f.varint)
		case 5:
			u.CacheReadTokens = int64(f.varint)
		case 9:
			u.ReasoningTokens = int64(f.varint)
		}
	}
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 && u.ReasoningTokens == 0 {
		return nil
	}
	return u
}

// parseAgyUserInput reads step_payload.f19.f2 (verified user prompt text).
func parseAgyUserInput(payload []byte) string {
	outer, err := decodeProto(payload)
	if err != nil {
		return ""
	}
	for _, f := range outer {
		if f.num != 19 || f.wireType != wireBytes {
			continue
		}
		inner, err := decodeProto(f.bytes)
		if err != nil {
			continue
		}
		for _, sf := range inner {
			if sf.num == 2 && sf.wireType == wireBytes && utf8.Valid(sf.bytes) {
				if s := strings.TrimSpace(string(sf.bytes)); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

// parseAgyPlannerResponse reads step_payload.f20:
// f1/f8 = visible assistant response text, f3 = thought summary, f7 = repeated ToolCall.
func parseAgyPlannerResponse(payload []byte, opts Options) (text, thought string, calls []Block) {
	outer, err := decodeProto(payload)
	if err != nil {
		return "", "", nil
	}
	for _, f := range outer {
		if f.num != 20 || f.wireType != wireBytes {
			continue
		}
		inner, err := decodeProto(f.bytes)
		if err != nil {
			continue
		}
		for _, sf := range inner {
			if sf.wireType != wireBytes {
				continue
			}
			switch sf.num {
			case 1, 8:
				if text == "" && utf8.Valid(sf.bytes) {
					text = strings.TrimSpace(string(sf.bytes))
				}
			case 3:
				if thought == "" && utf8.Valid(sf.bytes) {
					thought = strings.TrimSpace(string(sf.bytes))
				}
			case 7:
				if id, name, args := parseAgyToolCallMsg(sf.bytes, opts.MaxToolInput); name != "" || id != "" {
					calls = append(calls, Block{
						Type:       "tool_call",
						ToolCallID: id,
						ToolName:   firstNonEmpty(name, "tool"),
						ToolInput:  args,
					})
				}
			}
		}
	}
	return text, thought, calls
}

// parseAgyToolStep reads step_payload.f5.f4 (ToolCall) and f140.f2.f1 (output text).
func parseAgyToolStep(payload []byte, opts Options) (callID, name, args, output string) {
	outer, err := decodeProto(payload)
	if err != nil {
		return "", "", "", ""
	}
	for _, f := range outer {
		if f.wireType != wireBytes {
			continue
		}
		switch f.num {
		case 5:
			inner, err := decodeProto(f.bytes)
			if err != nil {
				continue
			}
			for _, sf := range inner {
				if sf.num == 4 && sf.wireType == wireBytes {
					callID, name, args = parseAgyToolCallMsg(sf.bytes, opts.MaxToolInput)
				}
			}
		case 140:
			inner, err := decodeProto(f.bytes)
			if err != nil {
				continue
			}
			for _, sf := range inner {
				if sf.num == 2 && sf.wireType == wireBytes {
					outFields, err := decodeProto(sf.bytes)
					if err != nil {
						continue
					}
					for _, of := range outFields {
						if of.num == 1 && of.wireType == wireBytes && utf8.Valid(of.bytes) {
							output = string(of.bytes)
							break
						}
					}
				}
			}
		}
	}
	return callID, name, args, output
}

func parseAgyToolCallMsg(buf []byte, maxInput int) (id, name, args string) {
	fields, err := decodeProto(buf)
	if err != nil {
		return "", "", ""
	}
	for _, f := range fields {
		if f.wireType != wireBytes || !utf8.Valid(f.bytes) {
			continue
		}
		switch f.num {
		case 1:
			id = strings.TrimSpace(string(f.bytes))
		case 2:
			name = strings.TrimSpace(string(f.bytes))
		case 3:
			args = formatJSONRaw(f.bytes, maxInput)
		}
	}
	return id, name, args
}
