package serve

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/billyham07/harness-observer/internal/query"
	"github.com/billyham07/harness-observer/internal/transcript"
)

// sessions answers one paginated list of sessions grouped by (harness, session_id):
//
//	/api/sessions?from=...&to=...&q=WAL&sort=recent&dir=desc&page=1&page_size=50
func (s Server) sessions(w http.ResponseWriter, r *http.Request) {
	q, err := SessionQueryFromValues(r.URL.Query().Get, multi(r))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	page, err := query.QuerySessions(r.Context(), s.DB.SQL(), q, s.pricer())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, page)
}

// sessionTranscript reads the normalized on-disk conversation transcript for
// one (harness, session_id) pair. Source files are always resolved through the
// store rather than accepted from client parameters.
func (s Server) sessionTranscript(w http.ResponseWriter, r *http.Request) {
	harness := strings.TrimSpace(r.URL.Query().Get("harness"))
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if harness == "" || sessionID == "" {
		http.Error(w, "harness and session_id are required", http.StatusBadRequest)
		return
	}
	src, found, err := query.LookupSessionSource(r.Context(), s.DB.SQL(), harness, sessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		writeJSON(w, transcript.Transcript{
			Harness:   harness,
			SessionID: sessionID,
			Format:    "unknown",
			Available: false,
			Notice:    "Session not found in local store.",
			Messages:  []transcript.Message{},
		})
		return
	}
	limit, err := parsePositive(r.URL.Query().Get("limit"), "limit")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tr, err := transcript.Read(r.Context(), src.Harness, src.SessionID, src.SessionTitle, src.SourceFile, transcript.Options{
		MaxMessages: limit,
		SessionCWD:  src.CWD,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, tr)
}

// sessionMedia streams one raster image referenced by /api/sessions/transcript
// directly from the local session evidence (strictly read-only). Source files
// are always resolved through the store, never accepted from client parameters.
func (s Server) sessionMedia(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	harness := strings.TrimSpace(r.URL.Query().Get("harness"))
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	mediaID := strings.TrimSpace(r.URL.Query().Get("media_id"))
	if harness == "" || sessionID == "" || mediaID == "" {
		http.Error(w, "harness, session_id and media_id are required", http.StatusBadRequest)
		return
	}
	src, found, err := query.LookupSessionSource(r.Context(), s.DB.SQL(), harness, sessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	media, err := transcript.ReadMediaWithCWD(r.Context(), src.Harness, src.SessionID, src.SourceFile, src.CWD, mediaID)
	if err != nil {
		if errors.Is(err, transcript.ErrMediaNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", media.MimeType)
	w.Header().Set("Content-Length", strconv.Itoa(len(media.Data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(media.Data)
}

// SessionQueryFromValues builds a session list request using the same shared
// filter semantics as /api/query and /api/logs.
func SessionQueryFromValues(get func(string) string, getAll func(string) []string) (query.SessionQuery, error) {
	var q query.SessionQuery
	req, err := RequestFromValues(get, getAll)
	if err != nil {
		return q, err
	}
	q.Filter = req.Filter
	q.Sort = query.SessionSort(strings.TrimSpace(get("sort")))
	switch dir := strings.ToLower(strings.TrimSpace(get("dir"))); dir {
	case "", "desc":
	case "asc":
		q.Ascending = true
	default:
		return q, fmt.Errorf("invalid dir %q (use asc or desc)", dir)
	}
	switch v := strings.ToLower(strings.TrimSpace(get("titled_only"))); v {
	case "", "0", "false":
	case "1", "true":
		q.TitledOnly = true
	default:
		return q, fmt.Errorf("invalid titled_only %q", v)
	}
	if q.Page, err = parsePositive(get("page"), "page"); err != nil {
		return q, err
	}
	size := strings.TrimSpace(get("page_size"))
	if size == "" {
		size = strings.TrimSpace(get("limit"))
	}
	if q.PageSize, err = parsePositive(size, "page_size"); err != nil {
		return q, err
	}
	return q, nil
}
