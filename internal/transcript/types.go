// Package transcript reads local harness session files on demand (strictly
// read-only) and normalizes them into a single conversation transcript schema
// for UI display. Transcript content is never stored in DuckDB.
package transcript

import "time"

const (
	DefaultMaxMessages   = 500
	DefaultMaxToolOutput = 24 * 1024 // bytes per tool result
	DefaultMaxToolInput  = 16 * 1024 // bytes per tool input
	DefaultMaxTextBlock  = 64 * 1024 // bytes per text/thinking block
)

type Options struct {
	MaxMessages   int
	MaxToolOutput int
	MaxToolInput  int
	MaxTextBlock  int
	// SessionCWD is the session's working directory (from the store), used to
	// resolve relative local image links written inside Markdown messages.
	SessionCWD string
}

func (o Options) withDefaults() Options {
	if o.MaxMessages <= 0 {
		o.MaxMessages = DefaultMaxMessages
	}
	if o.MaxToolOutput <= 0 {
		o.MaxToolOutput = DefaultMaxToolOutput
	}
	if o.MaxToolInput <= 0 {
		o.MaxToolInput = DefaultMaxToolInput
	}
	if o.MaxTextBlock <= 0 {
		o.MaxTextBlock = DefaultMaxTextBlock
	}
	return o
}

type Transcript struct {
	Harness       string    `json:"harness"`
	SessionID     string    `json:"session_id"`
	SessionTitle  string    `json:"session_title,omitempty"`
	SourceFile    string    `json:"source_file"`
	Format        string    `json:"format"`
	Available     bool      `json:"available"`
	Notice        string    `json:"notice,omitempty"`
	TotalMessages int       `json:"total_messages"`
	Truncated     bool      `json:"truncated,omitempty"`
	Messages      []Message `json:"messages"`
}

type Message struct {
	ID        string     `json:"id"`
	Role      string     `json:"role"` // "user" | "assistant" | "system"
	Timestamp *time.Time `json:"timestamp,omitempty"`
	Model     string     `json:"model,omitempty"`
	Usage     *Usage     `json:"usage,omitempty"`
	Blocks    []Block    `json:"blocks"`
}

type Usage struct {
	InputTokens      int64 `json:"input_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
}

type ImageRef struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type,omitempty"`
	Alt      string `json:"alt,omitempty"`
	Href     string `json:"href,omitempty"`
}

type Block struct {
	Type            string     `json:"type"` // "text" | "thinking" | "tool_call" | "image"
	Text            string     `json:"text,omitempty"`
	ToolCallID      string     `json:"tool_call_id,omitempty"`
	ToolName        string     `json:"tool_name,omitempty"`
	ToolInput       string     `json:"tool_input,omitempty"`
	ToolOutput      string     `json:"tool_output,omitempty"`
	ToolImages      []ImageRef `json:"tool_images,omitempty"`
	InlineImages    []ImageRef `json:"inline_images,omitempty"`
	Image           *ImageRef  `json:"image,omitempty"`
	IsError         bool       `json:"is_error,omitempty"`
	OutputTruncated bool       `json:"output_truncated,omitempty"`
}
