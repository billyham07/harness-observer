package transcript

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const MaxMediaBytes = 25 * 1024 * 1024

var ErrMediaNotFound = errors.New("media not found")

type Media struct {
	Data     []byte
	MimeType string
}

// ReadMedia resolves one image referenced by a transcript's ImageRef.ID from
// the local session file (strictly read-only). Only verified raster images are
// returned.
func ReadMedia(ctx context.Context, harness, sessionID, sourceFile, mediaID string) (Media, error) {
	return ReadMediaWithCWD(ctx, harness, sessionID, sourceFile, "", mediaID)
}

// ReadMediaWithCWD resolves one image referenced by a transcript's ImageRef.ID,
// using sessionCWD (when available) to resolve relative local image links
// written inside Markdown messages.
func ReadMediaWithCWD(ctx context.Context, harness, sessionID, sourceFile, sessionCWD, mediaID string) (Media, error) {
	if strings.TrimSpace(sourceFile) == "" || strings.TrimSpace(mediaID) == "" {
		return Media{}, ErrMediaNotFound
	}
	info, err := os.Stat(sourceFile)
	if err != nil || info.IsDir() {
		return Media{}, ErrMediaNotFound
	}
	if strings.HasPrefix(mediaID, mdMediaIDPrefix) {
		return readMarkdownLinkedMedia(ctx, harness, sessionID, sourceFile, sessionCWD, mediaID)
	}

	switch harnessFamily(harness) {
	case "claude":
		return readClaudeMedia(ctx, sourceFile, mediaID)
	case "codex":
		return readCodexMedia(ctx, sourceFile, mediaID)
	case "pi":
		return readPiMedia(ctx, sourceFile, mediaID)
	case "grok":
		return readGrokMedia(ctx, sourceFile, mediaID)
	case "opencode":
		if strings.HasSuffix(strings.ToLower(sourceFile), ".db") {
			return readOpenCodeSQLiteMedia(ctx, sourceFile, sessionID, mediaID)
		}
		return readOpenCodeJSONMedia(ctx, sourceFile, mediaID)
	case "antigravity":
		return readAntigravityMedia(ctx, sourceFile, mediaID)
	default:
		return Media{}, ErrMediaNotFound
	}
}

func formatLineMediaID(lineNo, idx int) string {
	return fmt.Sprintf("L%d-%d", lineNo, idx)
}

func parseLineMediaID(id string) (lineNo, idx int, ok bool) {
	if !strings.HasPrefix(id, "L") {
		return 0, 0, false
	}
	parts := strings.SplitN(id[1:], "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	ln, err1 := strconv.Atoi(parts[0])
	ix, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || ln <= 0 || ix < 0 {
		return 0, 0, false
	}
	return ln, ix, true
}

// readJSONLLine reads the Nth non-empty trimmed line of a JSONL file, matching
// scanJSONL's line numbering exactly without decoding unrelated lines.
func readJSONLLine(ctx context.Context, path string, targetLine int) ([]byte, error) {
	if targetLine <= 0 {
		return nil, ErrMediaNotFound
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 256*1024)
	lineNo := 0
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		raw, err := reader.ReadBytes('\n')
		if len(raw) > 0 {
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 {
				lineNo++
				if lineNo == targetLine {
					return trimmed, nil
				}
			}
		}
		if err == io.EOF {
			return nil, ErrMediaNotFound
		}
		if err != nil {
			return nil, err
		}
	}
}

// detectSafeImageMIME returns a safe raster image MIME type by inspecting the
// binary header. Non-image or active formats (e.g. SVG, HTML) are rejected.
func detectSafeImageMIME(data []byte) string {
	if len(data) < 4 {
		return ""
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return "image/gif"
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	if data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" {
			return "image/avif"
		}
	}
	return ""
}

func makeImageMedia(data []byte) (Media, error) {
	if len(data) == 0 || len(data) > MaxMediaBytes {
		return Media{}, ErrMediaNotFound
	}
	mime := detectSafeImageMIME(data)
	if mime == "" {
		return Media{}, ErrMediaNotFound
	}
	return Media{Data: data, MimeType: mime}, nil
}

func decodeBase64Image(encoded string) (Media, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return Media{}, ErrMediaNotFound
	}
	// Quick pre-check before allocating decode buffer.
	if len(s) > (MaxMediaBytes*4)/3+64 {
		return Media{}, ErrMediaNotFound
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(s)
			data, err = base64.StdEncoding.DecodeString(cleaned)
			if err != nil {
				data, err = base64.RawStdEncoding.DecodeString(cleaned)
				if err != nil {
					return Media{}, ErrMediaNotFound
				}
			}
		}
	}
	return makeImageMedia(data)
}

func parseDataURLMIME(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(s), "data:") {
		return ""
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return ""
	}
	meta := s[5:comma]
	semi := strings.IndexByte(meta, ';')
	if semi >= 0 {
		meta = meta[:semi]
	}
	meta = strings.ToLower(strings.TrimSpace(meta))
	if strings.HasPrefix(meta, "image/") {
		return meta
	}
	return ""
}

func decodeDataURLImage(raw string) (Media, error) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(s), "data:") {
		return Media{}, ErrMediaNotFound
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return Media{}, ErrMediaNotFound
	}
	meta := strings.ToLower(s[5:comma])
	if !strings.Contains(meta, ";base64") {
		return Media{}, ErrMediaNotFound
	}
	return decodeBase64Image(s[comma+1:])
}

func localPathFromURI(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		p := u.Path
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			// UNC path or drive letter parsed as host
			p = "//" + u.Host + p
		}
		if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
			p = p[1:]
		}
		return filepath.FromSlash(p)
	}
	return filepath.FromSlash(s)
}

func readLocalImageFile(rawPath string) (Media, error) {
	p := localPathFromURI(rawPath)
	if p == "" {
		return Media{}, ErrMediaNotFound
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxMediaBytes {
		return Media{}, ErrMediaNotFound
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return Media{}, ErrMediaNotFound
	}
	return makeImageMedia(data)
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func readOMPBlobImage(sessionFile, ref string) (Media, error) {
	const prefix = "blob:sha256:"
	if !strings.HasPrefix(ref, prefix) {
		return Media{}, ErrMediaNotFound
	}
	hash := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(ref, prefix)))
	if !isHex64(hash) {
		return Media{}, ErrMediaNotFound
	}
	// Derive the agent root directory from the session file path by walking up
	// past the "sessions" ancestor directory (e.g. ~/.omp/agent/sessions/...).
	var roots []string
	cur := filepath.Dir(sessionFile)
	for i := 0; i < 6; i++ {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		if strings.EqualFold(filepath.Base(cur), "sessions") {
			roots = append(roots, parent)
			break
		}
		cur = parent
	}
	if len(roots) == 0 {
		roots = append(roots, filepath.Dir(filepath.Dir(filepath.Dir(sessionFile))))
	}
	exts := []string{"", ".png", ".webp", ".jpg", ".jpeg", ".gif"}
	for _, root := range roots {
		blobDir := filepath.Join(root, "blobs")
		for _, ext := range exts {
			p := filepath.Join(blobDir, hash+ext)
			if m, err := readLocalImageFile(p); err == nil {
				return m, nil
			}
		}
	}
	return Media{}, ErrMediaNotFound
}
