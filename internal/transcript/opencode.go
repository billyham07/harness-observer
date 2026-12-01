package transcript

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

type ocMessage struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	ModelID string `json:"modelID"`
	Model   string `json:"model"`
	Tokens  *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     *struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Time struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
}

type ocAttachment struct {
	Type     string `json:"type"`
	Mime     string `json:"mime"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

type ocPart struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Text     string `json:"text"`
	Mime     string `json:"mime"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Tool     string `json:"tool"`
	CallID   string `json:"callID"`
	State    *struct {
		Status      string          `json:"status"`
		Input       json.RawMessage `json:"input"`
		Output      json.RawMessage `json:"output"`
		Error       string          `json:"error"`
		Attachments []ocAttachment  `json:"attachments"`
	} `json:"state"`
}

func readOpenCodeSQLite(ctx context.Context, dbPath, sessionID string, opts Options) ([]Message, error) {
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return nil, fmt.Errorf("opencode sqlite open: %w", err)
	}
	defer db.Close()

	rows, err := db.QueryContext(ctx, `
		SELECT id, time_created, data
		FROM message
		WHERE session_id = ?
		ORDER BY time_created ASC, id ASC`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("opencode sqlite messages: %w", err)
	}
	defer rows.Close()

	type rawMsg struct {
		id      string
		created int64
		msg     ocMessage
	}
	var rawMsgs []rawMsg
	for rows.Next() {
		var id string
		var created int64
		var data []byte
		if rows.Scan(&id, &created, &data) != nil {
			continue
		}
		var m ocMessage
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		if m.ID == "" {
			m.ID = id
		}
		rawMsgs = append(rawMsgs, rawMsg{id: m.ID, created: created, msg: m})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	partsByMsg := map[string][]ocPart{}
	if len(rawMsgs) > 0 {
		pRows, pErr := db.QueryContext(ctx, `SELECT message_id, id, data FROM part WHERE session_id = ? ORDER BY id ASC`, sessionID)
		if pErr != nil {
			// Fallback when part table has no session_id column.
			pRows, pErr = db.QueryContext(ctx, `SELECT message_id, id, data FROM part ORDER BY message_id ASC, id ASC`)
		}
		if pErr == nil {
			defer pRows.Close()
			for pRows.Next() {
				var mid, pid string
				var pdata []byte
				if pRows.Scan(&mid, &pid, &pdata) != nil {
					continue
				}
				var p ocPart
				if json.Unmarshal(pdata, &p) != nil {
					continue
				}
				if p.ID == "" {
					p.ID = pid
				}
				partsByMsg[mid] = append(partsByMsg[mid], p)
			}
		}
	}

	var msgs []Message
	for _, rm := range rawMsgs {
		if m := buildOpenCodeMessage(rm.msg, rm.created, partsByMsg[rm.id], opts); m != nil {
			msgs = append(msgs, *m)
		}
	}
	return msgs, nil
}

func readOpenCodeJSON(ctx context.Context, sampleMsgPath string, opts Options) ([]Message, error) {
	msgDir := filepath.Dir(sampleMsgPath)
	partRoot := filepath.Join(filepath.Dir(filepath.Dir(msgDir)), "part")

	entries, err := os.ReadDir(msgDir)
	if err != nil {
		return nil, err
	}
	type item struct {
		msg     ocMessage
		created int64
	}
	var items []item
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(msgDir, e.Name()))
		if rErr != nil {
			continue
		}
		var m ocMessage
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.ID == "" {
			m.ID = strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		}
		items = append(items, item{msg: m, created: m.Time.Created})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].created != items[j].created {
			return items[i].created < items[j].created
		}
		return items[i].msg.ID < items[j].msg.ID
	})

	var msgs []Message
	for _, it := range items {
		parts := readOpenCodePartDir(filepath.Join(partRoot, it.msg.ID))
		if m := buildOpenCodeMessage(it.msg, it.created, parts, opts); m != nil {
			msgs = append(msgs, *m)
		}
	}
	return msgs, nil
}

func readOpenCodePartDir(dir string) []ocPart {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []ocPart
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		var p ocPart
		if json.Unmarshal(raw, &p) == nil {
			out = append(out, p)
		}
	}
	return out
}

func buildOpenCodeMessage(m ocMessage, createdFallback int64, parts []ocPart, opts Options) *Message {
	role := strings.ToLower(strings.TrimSpace(m.Role))
	if role == "model" {
		role = "assistant"
	}
	if role != "user" && role != "assistant" {
		return nil
	}
	tsMs := m.Time.Completed
	if tsMs <= 0 {
		tsMs = m.Time.Created
	}
	if tsMs <= 0 {
		tsMs = createdFallback
	}
	out := &Message{
		ID:        m.ID,
		Role:      role,
		Timestamp: parseMillisPtr(tsMs),
		Model:     firstNonEmpty(m.ModelID, m.Model),
	}
	if m.Tokens != nil {
		var cr, cw int64
		if m.Tokens.Cache != nil {
			cr = m.Tokens.Cache.Read
			cw = m.Tokens.Cache.Write
		}
		if m.Tokens.Input > 0 || m.Tokens.Output > 0 || cr > 0 || cw > 0 {
			out.Usage = &Usage{
				InputTokens:      m.Tokens.Input,
				CacheReadTokens:  cr,
				CacheWriteTokens: cw,
				OutputTokens:     m.Tokens.Output,
				ReasoningTokens:  m.Tokens.Reasoning,
			}
		}
	}
	for _, p := range parts {
		switch p.Type {
		case "text":
			if strings.TrimSpace(p.Text) != "" {
				clipped, _ := truncateUTF8(p.Text, opts.MaxTextBlock)
				out.Blocks = append(out.Blocks, Block{Type: "text", Text: clipped})
			}
		case "reasoning":
			if strings.TrimSpace(p.Text) != "" {
				clipped, _ := truncateUTF8(p.Text, opts.MaxTextBlock)
				out.Blocks = append(out.Blocks, Block{Type: "thinking", Text: clipped})
			}
		case "file":
			if mime, ok := openCodeImageMeta(p.Mime, p.URL); ok && p.ID != "" {
				ref := ImageRef{
					ID:       formatOpenCodeMediaID(p.ID, 0),
					MimeType: mime,
					Alt:      strings.TrimSpace(p.Filename),
				}
				out.Blocks = append(out.Blocks, Block{Type: "image", Image: &ref})
			}
		case "tool", "tool-call", "tool_call":
			blk := Block{
				Type:       "tool_call",
				ToolCallID: firstNonEmpty(p.CallID, p.ID),
				ToolName:   firstNonEmpty(p.Tool, "tool"),
			}
			if p.State != nil {
				blk.ToolInput = formatJSONRaw(p.State.Input, opts.MaxToolInput)
				isErr := strings.EqualFold(p.State.Status, "error") || strings.TrimSpace(p.State.Error) != ""
				blk.IsError = isErr
				rawOut := formatJSONRaw(p.State.Output, opts.MaxToolOutput)
				if rawOut == "" && strings.TrimSpace(p.State.Error) != "" {
					rawOut = strings.TrimSpace(p.State.Error)
				}
				clipped, trunc := truncateUTF8(rawOut, opts.MaxToolOutput)
				blk.ToolOutput = clipped
				blk.OutputTruncated = trunc
				if p.ID != "" {
					attIdx := 0
					for _, att := range p.State.Attachments {
						if mime, ok := openCodeImageMeta(att.Mime, att.URL); ok {
							blk.ToolImages = append(blk.ToolImages, ImageRef{
								ID:       formatOpenCodeMediaID(p.ID, attIdx),
								MimeType: mime,
								Alt:      strings.TrimSpace(att.Filename),
							})
							attIdx++
						}
					}
				}
			}
			out.Blocks = append(out.Blocks, blk)
		}
	}
	if len(out.Blocks) == 0 {
		return nil
	}
	return out
}

func formatOpenCodeMediaID(partID string, idx int) string {
	return fmt.Sprintf("part-%s-%d", partID, idx)
}

func parseOpenCodeMediaID(id string) (partID string, idx int, ok bool) {
	if !strings.HasPrefix(id, "part-") {
		return "", 0, false
	}
	rest := strings.TrimPrefix(id, "part-")
	sep := strings.LastIndexByte(rest, '-')
	if sep <= 0 || sep >= len(rest)-1 {
		return "", 0, false
	}
	n, err := strconv.Atoi(rest[sep+1:])
	if err != nil || n < 0 {
		return "", 0, false
	}
	return rest[:sep], n, true
}

func openCodeImageMeta(mime, rawURL string) (string, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", false
	}
	m := strings.ToLower(strings.TrimSpace(mime))
	if strings.HasPrefix(strings.ToLower(u), "data:image/") {
		if m == "" {
			m = parseDataURLMIME(u)
		}
		return m, true
	}
	if strings.HasPrefix(m, "image/") && strings.HasPrefix(strings.ToLower(u), "file://") {
		return m, true
	}
	return "", false
}

func resolveOpenCodePartMedia(p ocPart, targetIdx int) (Media, error) {
	if p.Type == "file" {
		if targetIdx != 0 {
			return Media{}, ErrMediaNotFound
		}
		if _, ok := openCodeImageMeta(p.Mime, p.URL); !ok {
			return Media{}, ErrMediaNotFound
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.URL)), "data:") {
			return decodeDataURLImage(p.URL)
		}
		return readLocalImageFile(p.URL)
	}
	if p.State != nil {
		cur := 0
		for _, att := range p.State.Attachments {
			if _, ok := openCodeImageMeta(att.Mime, att.URL); !ok {
				continue
			}
			if cur == targetIdx {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.URL)), "data:") {
					return decodeDataURLImage(att.URL)
				}
				return readLocalImageFile(att.URL)
			}
			cur++
		}
	}
	return Media{}, ErrMediaNotFound
}

func readOpenCodeSQLiteMedia(ctx context.Context, dbPath, sessionID, mediaID string) (Media, error) {
	partID, idx, ok := parseOpenCodeMediaID(mediaID)
	if !ok {
		return Media{}, ErrMediaNotFound
	}
	db, err := openSQLiteReadOnly(dbPath)
	if err != nil {
		return Media{}, ErrMediaNotFound
	}
	defer db.Close()

	var pdata []byte
	err = db.QueryRowContext(ctx, `SELECT data FROM part WHERE id = ? AND session_id = ? LIMIT 1`, partID, sessionID).Scan(&pdata)
	if err != nil {
		err = db.QueryRowContext(ctx, `SELECT data FROM part WHERE id = ? LIMIT 1`, partID).Scan(&pdata)
		if err != nil {
			return Media{}, ErrMediaNotFound
		}
	}
	var p ocPart
	if json.Unmarshal(pdata, &p) != nil {
		return Media{}, ErrMediaNotFound
	}
	return resolveOpenCodePartMedia(p, idx)
}

func readOpenCodeJSONMedia(ctx context.Context, sampleMsgPath, mediaID string) (Media, error) {
	partID, idx, ok := parseOpenCodeMediaID(mediaID)
	if !ok {
		return Media{}, ErrMediaNotFound
	}
	msgDir := filepath.Dir(sampleMsgPath)
	partRoot := filepath.Join(filepath.Dir(filepath.Dir(msgDir)), "part")
	entries, err := os.ReadDir(msgDir)
	if err != nil {
		return Media{}, ErrMediaNotFound
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return Media{}, ctx.Err()
		}
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		msgID := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		for _, p := range readOpenCodePartDir(filepath.Join(partRoot, msgID)) {
			if p.ID == partID {
				return resolveOpenCodePartMedia(p, idx)
			}
		}
	}
	return Media{}, ErrMediaNotFound
}

func openSQLiteReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	dsn := "file:" + filepath.ToSlash(abs) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if pingErr := db.Ping(); pingErr != nil {
		db.Close()
		return nil, pingErr
	}
	return db, nil
}
