package transcript

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const mdMediaIDPrefix = "md-"

type mdLinkMatch struct {
	isImage bool
	label   string
	rawHref string
}

// enrichMarkdownLinkedImages scans normalized text blocks for Markdown image
// references (`![alt](path)`) and Markdown hyperlinks (`[label](path)`) that
// point to existing, verified local raster images. It attaches InlineImages to
// the text block so the frontend can rewrite Markdown links/images to the
// read-only /api/sessions/media endpoint, and appends standalone image blocks
// for hyperlink-style references (`[label](path)`) so linked images are visible
// directly in the conversation stream.
func enrichMarkdownLinkedImages(msgs []Message, sessionCWD string) {
	if len(msgs) == 0 {
		return
	}
	// Cache stat + header sniff results per resolved path within one Read call.
	type probeResult struct {
		ok   bool
		mime string
		id   string
	}
	probeCache := map[string]probeResult{}

	probe := func(rawHref string) (resolvedPath string, res probeResult) {
		resolved := resolveLocalImagePath(rawHref, sessionCWD)
		if resolved == "" {
			return "", probeResult{}
		}
		key := normalizeMediaPathKey(resolved)
		if cached, ok := probeCache[key]; ok {
			return resolved, cached
		}
		mime, ok := sniffLocalRasterImage(resolved)
		var pr probeResult
		if ok {
			pr = probeResult{
				ok:   true,
				mime: mime,
				id:   formatMarkdownMediaID(key),
			}
		}
		probeCache[key] = pr
		return resolved, pr
	}

	for mi := range msgs {
		msg := &msgs[mi]
		var expanded []Block
		for _, blk := range msg.Blocks {
			if blk.Type != "text" || strings.TrimSpace(blk.Text) == "" {
				expanded = append(expanded, blk)
				continue
			}
			matches := scanMarkdownImageLinks(blk.Text)
			if len(matches) == 0 {
				expanded = append(expanded, blk)
				continue
			}

			var inlineRefs []ImageRef
			var cardRefs []ImageRef
			seenInlineHref := map[string]bool{}
			inlineImageIDs := map[string]bool{}
			seenCardID := map[string]bool{}

			// First pass: record which resolved IDs are already rendered inline
			// via `![alt](path)` so we don't duplicate them as cards below.
			for _, m := range matches {
				if !m.isImage {
					continue
				}
				_, pr := probe(m.rawHref)
				if pr.ok {
					inlineImageIDs[pr.id] = true
				}
			}

			for _, m := range matches {
				resolved, pr := probe(m.rawHref)
				if !pr.ok {
					continue
				}
				alt := strings.TrimSpace(m.label)
				if alt == "" {
					alt = filepath.Base(resolved)
				}
				ref := ImageRef{
					ID:       pr.id,
					MimeType: pr.mime,
					Alt:      alt,
					Href:     m.rawHref,
				}
				if !seenInlineHref[m.rawHref] {
					seenInlineHref[m.rawHref] = true
					inlineRefs = append(inlineRefs, ref)
				}
				if !m.isImage && !inlineImageIDs[pr.id] && !seenCardID[pr.id] {
					seenCardID[pr.id] = true
					cardRefs = append(cardRefs, ImageRef{
						ID:       pr.id,
						MimeType: pr.mime,
						Alt:      alt,
					})
				}
			}

			blk.InlineImages = inlineRefs
			expanded = append(expanded, blk)
			for i := range cardRefs {
				r := cardRefs[i]
				expanded = append(expanded, Block{
					Type:  "image",
					Image: &r,
				})
			}
		}
		msg.Blocks = expanded
	}
}

// readMarkdownLinkedMedia resolves a `md-<hash>` media ID by re-scanning the
// authoritative session transcript's Markdown links and serving the matching
// local image file. Only paths actually present in this session's transcript
// can ever be served.
func readMarkdownLinkedMedia(ctx context.Context, harness, sessionID, sourceFile, sessionCWD, mediaID string) (Media, error) {
	if !strings.HasPrefix(mediaID, mdMediaIDPrefix) {
		return Media{}, ErrMediaNotFound
	}
	cwd := strings.TrimSpace(sessionCWD)
	if cwd == "" {
		cwd = extractSessionCWD(ctx, harness, sourceFile)
	}
	msgs, _, err := readRawMessages(ctx, harness, sessionID, sourceFile, Options{
		MaxMessages:   100000,
		MaxToolOutput: DefaultMaxToolOutput,
		MaxToolInput:  DefaultMaxToolInput,
		MaxTextBlock:  DefaultMaxTextBlock,
		SessionCWD:    cwd,
	})
	if err != nil {
		return Media{}, err
	}
	for _, msg := range msgs {
		for _, blk := range msg.Blocks {
			if blk.Type != "text" || blk.Text == "" {
				continue
			}
			for _, m := range scanMarkdownImageLinks(blk.Text) {
				resolved := resolveLocalImagePath(m.rawHref, cwd)
				if resolved == "" {
					continue
				}
				key := normalizeMediaPathKey(resolved)
				if formatMarkdownMediaID(key) == mediaID {
					return readLocalImageFile(resolved)
				}
			}
		}
	}
	return Media{}, ErrMediaNotFound
}

func formatMarkdownMediaID(normalizedPathKey string) string {
	sum := sha256.Sum256([]byte(normalizedPathKey))
	return mdMediaIDPrefix + hex.EncodeToString(sum[:8])
}

func normalizeMediaPathKey(p string) string {
	cleaned := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

// sniffLocalRasterImage checks that p is a readable regular file within
// MaxMediaBytes and begins with a verified raster image header without loading
// the entire file into memory.
func sniffLocalRasterImage(p string) (string, bool) {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxMediaBytes {
		return "", false
	}
	f, err := os.Open(p)
	if err != nil {
		return "", false
	}
	defer f.Close()
	var head [32]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", false
	}
	mime := detectSafeImageMIME(head[:n])
	return mime, mime != ""
}

// resolveLocalImagePath resolves a Markdown link destination to an existing
// local path candidate if it looks like a local raster image reference.
func resolveLocalImagePath(rawHref, sessionCWD string) string {
	target := strings.TrimSpace(rawHref)
	if target == "" {
		return ""
	}
	// Strip surrounding angle brackets used in Markdown for paths with spaces.
	if strings.HasPrefix(target, "<") && strings.HasSuffix(target, ">") && len(target) >= 2 {
		target = strings.TrimSpace(target[1 : len(target)-1])
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(target, "#") {
		return ""
	}

	// Strip optional ?query or #fragment (e.g. "img.png?v=1" or "img.png#light").
	cleanTarget := stripQueryAndFragment(target)
	if !hasRasterImageExtension(cleanTarget) {
		return ""
	}

	// Try raw candidate first, then URL-unescaped candidate (for `%20`, Chinese
	// percent-encoded paths, etc.).
	candidates := []string{cleanTarget}
	if unescaped, err := url.PathUnescape(cleanTarget); err == nil && unescaped != cleanTarget {
		candidates = append(candidates, unescaped)
	}

	for _, cand := range candidates {
		p := toLocalPath(cand, sessionCWD)
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			return filepath.Clean(p)
		}
	}
	return ""
}

func toLocalPath(cand, sessionCWD string) string {
	if strings.HasPrefix(strings.ToLower(cand), "file://") {
		return localPathFromURI(cand)
	}
	if strings.HasPrefix(cand, "~/") || strings.HasPrefix(cand, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, filepath.FromSlash(cand[2:]))
		}
	}
	p := filepath.FromSlash(cand)
	if filepath.IsAbs(p) || isWindowsDrivePath(p) {
		return p
	}
	cwd := strings.TrimSpace(sessionCWD)
	if cwd == "" {
		return ""
	}
	return filepath.Join(cwd, p)
}

func isWindowsDrivePath(p string) bool {
	if len(p) < 3 {
		return false
	}
	c := p[0]
	isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	return isLetter && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func stripQueryAndFragment(s string) string {
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		return s[:idx]
	}
	return s
}

func hasRasterImageExtension(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".avif":
		return true
	default:
		return false
	}
}

// extractSessionCWD reads the session's working directory directly from the
// head of a JSONL session file when the caller did not supply one from DuckDB.
func extractSessionCWD(ctx context.Context, harness, sourceFile string) string {
	family := harnessFamily(harness)
	if family != "pi" && family != "codex" && family != "claude" {
		return ""
	}
	var found string
	_ = scanJSONL(ctx, sourceFile, func(line []byte, lineNo int) {
		if found != "" || lineNo > 25 {
			return
		}
		switch family {
		case "pi":
			var hdr struct {
				Type string `json:"type"`
				CWD  string `json:"cwd"`
			}
			if json.Unmarshal(line, &hdr) == nil && hdr.CWD != "" {
				found = strings.TrimSpace(hdr.CWD)
			}
		case "codex":
			var row struct {
				Type    string `json:"type"`
				Payload struct {
					CWD string `json:"cwd"`
				} `json:"payload"`
			}
			if json.Unmarshal(line, &row) == nil && row.Payload.CWD != "" {
				found = strings.TrimSpace(row.Payload.CWD)
			}
		case "claude":
			var row struct {
				CWD string `json:"cwd"`
			}
			if json.Unmarshal(line, &row) == nil && row.CWD != "" {
				found = strings.TrimSpace(row.CWD)
			}
		}
	})
	return found
}

// scanMarkdownImageLinks extracts Markdown links `[label](href)` and images
// `![alt](href)` while skipping fenced code blocks and inline code spans.
func scanMarkdownImageLinks(src string) []mdLinkMatch {
	var out []mdLinkMatch
	n := len(src)
	i := 0
	atLineStart := true
	inFence := false
	var fenceChar byte
	fenceLen := 0

	for i < n {
		// Check fenced code block open/close at the start of a line.
		if atLineStart {
			j := i
			spaces := 0
			for j < n && src[j] == ' ' && spaces < 3 {
				j++
				spaces++
			}
			if j < n && (src[j] == '`' || src[j] == '~') {
				ch := src[j]
				k := j
				for k < n && src[k] == ch {
					k++
				}
				run := k - j
				if !inFence && run >= 3 {
					inFence = true
					fenceChar = ch
					fenceLen = run
					i = skipToNextLine(src, k)
					atLineStart = true
					continue
				}
				if inFence && ch == fenceChar && run >= fenceLen {
					rest := k
					for rest < n && (src[rest] == ' ' || src[rest] == '\t' || src[rest] == '\r') {
						rest++
					}
					if rest == n || src[rest] == '\n' {
						inFence = false
						i = skipToNextLine(src, rest)
						atLineStart = true
						continue
					}
				}
			}
		}

		if inFence {
			i = skipToNextLine(src, i)
			atLineStart = true
			continue
		}

		ch := src[i]
		if ch == '\n' {
			i++
			atLineStart = true
			continue
		}
		atLineStart = false

		// Skip backslash escapes.
		if ch == '\\' && i+1 < n {
			i += 2
			continue
		}

		// Skip inline code spans (`...`).
		if ch == '`' {
			ticks := 0
			for i+ticks < n && src[i+ticks] == '`' {
				ticks++
			}
			end := findClosingTicks(src, i+ticks, ticks)
			if end > 0 {
				i = end
				continue
			}
			i += ticks
			continue
		}

		// Match ![alt](dest) or [label](dest).
		isImage := false
		bracketStart := -1
		if ch == '!' && i+1 < n && src[i+1] == '[' {
			isImage = true
			bracketStart = i + 1
		} else if ch == '[' {
			bracketStart = i
		}
		if bracketStart < 0 {
			i++
			continue
		}

		labelEnd := findClosingBracket(src, bracketStart)
		if labelEnd < 0 || labelEnd+1 >= n || src[labelEnd+1] != '(' {
			i++
			continue
		}

		href, closeParen, ok := parseLinkDestination(src, labelEnd+1)
		if !ok {
			i++
			continue
		}
		label := src[bracketStart+1 : labelEnd]
		out = append(out, mdLinkMatch{
			isImage: isImage,
			label:   label,
			rawHref: href,
		})
		i = closeParen + 1
	}
	return out
}

func skipToNextLine(s string, pos int) int {
	if idx := strings.IndexByte(s[pos:], '\n'); idx >= 0 {
		return pos + idx + 1
	}
	return len(s)
}

func findClosingTicks(s string, start, count int) int {
	n := len(s)
	for i := start; i < n; {
		if s[i] == '`' {
			j := i
			for j < n && s[j] == '`' {
				j++
			}
			if j-i == count {
				return j
			}
			i = j
			continue
		}
		i++
	}
	return -1
}

func findClosingBracket(s string, openPos int) int {
	depth := 0
	for i := openPos; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		switch s[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		case '\n':
			// Keep link labels single-paragraph to avoid runaway brackets.
			if i+1 < len(s) && s[i+1] == '\n' {
				return -1
			}
		}
	}
	return -1
}

// parseLinkDestination parses `(dest "optional title")` starting at openParen.
func parseLinkDestination(s string, openParen int) (href string, closeParen int, ok bool) {
	n := len(s)
	i := openParen + 1
	for i < n && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i >= n {
		return "", -1, false
	}

	// Angle-bracketed destination: (<path with spaces.png> "title")
	if s[i] == '<' {
		end := i + 1
		for end < n && s[end] != '>' && s[end] != '\n' {
			if s[end] == '\\' && end+1 < n {
				end += 2
				continue
			}
			end++
		}
		if end >= n || s[end] != '>' {
			return "", -1, false
		}
		dest := strings.TrimSpace(s[i+1 : end])
		rest := end + 1
		cp := findClosingParenAfterTitle(s, rest)
		if cp < 0 || dest == "" {
			return "", -1, false
		}
		return dest, cp, true
	}

	// Regular destination: balanced parentheses, stops at whitespace or ')'.
	start := i
	parenDepth := 0
	for i < n {
		c := s[i]
		if c == '\\' && i+1 < n {
			i += 2
			continue
		}
		if c == '(' {
			parenDepth++
			i++
			continue
		}
		if c == ')' {
			if parenDepth == 0 {
				dest := strings.TrimSpace(s[start:i])
				if dest == "" {
					return "", -1, false
				}
				return dest, i, true
			}
			parenDepth--
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			dest := strings.TrimSpace(s[start:i])
			cp := findClosingParenAfterTitle(s, i)
			if cp < 0 || dest == "" {
				return "", -1, false
			}
			return dest, cp, true
		}
		i++
	}
	return "", -1, false
}

func findClosingParenAfterTitle(s string, pos int) int {
	n := len(s)
	i := pos
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	if i >= n {
		return -1
	}
	if s[i] == ')' {
		return i
	}
	// Optional title wrapped in "...", '...', or (...)
	var closeCh byte
	switch s[i] {
	case '"':
		closeCh = '"'
	case '\'':
		closeCh = '\''
	case '(':
		closeCh = ')'
	default:
		return -1
	}
	i++
	for i < n && s[i] != closeCh {
		if s[i] == '\\' && i+1 < n {
			i += 2
			continue
		}
		i++
	}
	if i >= n {
		return -1
	}
	i++ // consume closing quote
	for i < n && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	if i < n && s[i] == ')' {
		return i
	}
	return -1
}
