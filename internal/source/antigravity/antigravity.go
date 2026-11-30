// Package antigravity reads Google Antigravity local session evidence under
// ~/.gemini/antigravity, ~/.gemini/antigravity-cli and ~/.gemini/antigravity-ide.
//
// Authoritative usage lives in per-conversation SQLite databases under
// conversations/<conversation_id>.db (steps + gen_metadata protobuf blobs),
// complemented by conversation_summaries.db for session titles and workspace
// metadata. Legacy encrypted conversations/*.pb files are skipped and reported
// as an evidence gap via Report().
package antigravity

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/billyham07/harness-observer/internal/model"
	"github.com/billyham07/harness-observer/internal/source"
	_ "modernc.org/sqlite"
)

const (
	stepTypePlannerResponse = 15
	stepTypeCheckpoint      = 23

	// Verified trajectory_meta.source enum values observed on disk.
	trajectorySourceDesktop = 1
	trajectorySourceCLI     = 17

	// Verified ModelUsage.api_provider enum value for Google Gemini.
	apiProviderGoogleGemini = 24
)

type Source struct {
	// RootsOverride pins discovery to exact Antigravity data directories (tests,
	// custom installs). Empty means the default cross-platform search list.
	RootsOverride []string

	mu        sync.Mutex
	summaries map[string]summaryMeta // conversation_id -> summary metadata
	notes     []string
}

type summaryMeta struct {
	ID            string
	ParentID      string
	Title         string
	ExplicitTitle bool
	CWD           string
	Source        string
}

func New(roots ...string) *Source {
	return &Source{RootsOverride: roots}
}

func (s *Source) Name() string { return "antigravity" }

func (s *Source) Roots() []string {
	if len(s.RootsOverride) > 0 {
		return append([]string(nil), s.RootsOverride...)
	}
	return defaultDataDirs()
}

func defaultDataDirs() []string {
	if v := strings.TrimSpace(os.Getenv("ANTIGRAVITY_HOME")); v != "" {
		return []string{filepath.Clean(v)}
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		return nil
	}
	gemini := filepath.Join(home, ".gemini")
	return []string{
		filepath.Join(gemini, "antigravity"),
		filepath.Join(gemini, "antigravity-cli"),
		filepath.Join(gemini, "antigravity-ide"),
	}
}

func (s *Source) Prepare(ctx context.Context) error {
	summaries := make(map[string]summaryMeta)
	var notes []string
	var dbFiles, pbFiles, summaryDBs int

	for _, root := range s.Roots() {
		if err := ctx.Err(); err != nil {
			return err
		}
		sumPath := filepath.Join(root, "conversation_summaries.db")
		if info, err := os.Stat(sumPath); err == nil && !info.IsDir() {
			summaryDBs++
			if err := indexSummariesDB(sumPath, summaries); err != nil {
				notes = append(notes, err.Error())
			}
		}
		convDir := filepath.Join(root, "conversations")
		entries, err := os.ReadDir(convDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := strings.ToLower(e.Name())
			switch {
			case strings.HasSuffix(name, ".db") && !strings.Contains(name, "-wal") && !strings.Contains(name, "-shm"):
				dbFiles++
			case strings.HasSuffix(name, ".pb"):
				pbFiles++
			}
		}
	}

	notes = append([]string{
		fmt.Sprintf("conversation sqlite dbs: %d, summaries indexed: %d (%d db)", dbFiles, len(summaries), summaryDBs),
	}, notes...)
	if pbFiles > 0 {
		notes = append(notes, fmt.Sprintf("legacy encrypted .pb conversations skipped: %d", pbFiles))
	}

	s.mu.Lock()
	s.summaries = summaries
	s.notes = notes
	s.mu.Unlock()
	return nil
}

func (s *Source) Report() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.notes...)
}

func (s *Source) Files(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	var out []string
	for _, root := range s.Roots() {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		convDir := filepath.Join(root, "conversations")
		entries, err := os.ReadDir(convDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return out, err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := strings.ToLower(e.Name())
			if !strings.HasSuffix(name, ".db") || strings.Contains(name, "-wal") || strings.Contains(name, "-shm") {
				continue
			}
			full := filepath.Join(convDir, e.Name())
			key := strings.ToLower(filepath.Clean(full))
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, full)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *Source) Collect(ctx context.Context, w source.Window) ([]model.Turn, error) {
	return source.CollectAll(ctx, s, w)
}

type sqliteCursor struct {
	Watch       string `json:"watch,omitempty"`
	LastStepIdx int    `json:"last_step_idx"`
	HasStep     bool   `json:"has_step,omitempty"`
	Title       string `json:"title,omitempty"`
}

func (s *Source) ContentToken(path string) (string, bool, error) {
	if !strings.HasSuffix(strings.ToLower(path), ".db") {
		return "", false, nil
	}
	cid := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	s.mu.Lock()
	meta := s.summaries[cid]
	s.mu.Unlock()
	return sqliteWatchToken(path) + "|t:" + meta.Title, true, nil
}

func (s *Source) SameContent(state source.FileState, token string) bool {
	var cur sqliteCursor
	if len(state.Meta) > 0 {
		_ = json.Unmarshal(state.Meta, &cur)
	}
	if cur.Watch == "" {
		return false
	}
	if cur.Watch == token {
		return true
	}
	// If the underlying DB/WAL file is unchanged and the summaries DB was
	// transiently unavailable (empty title), do not churn checkpoints.
	curBase, _ := splitWatchToken(cur.Watch)
	newBase, newTitle := splitWatchToken(token)
	return curBase != "" && curBase == newBase && newTitle == ""
}

func splitWatchToken(tok string) (base, title string) {
	if i := strings.Index(tok, "|t:"); i >= 0 {
		return tok[:i], tok[i+3:]
	}
	return tok, ""
}

func sqliteWatchToken(path string) string {
	var dbSize, dbMtime, walSize, walMtime int64
	if info, err := os.Stat(path); err == nil {
		dbSize = info.Size()
		dbMtime = info.ModTime().UnixMilli()
	}
	if info, err := os.Stat(path + "-wal"); err == nil {
		walSize = info.Size()
		walMtime = info.ModTime().UnixMilli()
	}
	return fmt.Sprintf("%d:%d:%d:%d", dbSize, dbMtime, walSize, walMtime)
}

type modelUsage struct {
	ModelEnum       uint64
	InputTokens     int64
	OutputTokens    int64
	CacheReadTokens int64
	APIProvider     uint64
	ResponseID      string
	ReasoningTokens int64
}

type genInfo struct {
	StepIdxs           []int
	ModelEnum          uint64
	Model              string
	ModelDisplayName   string
	Effort             string
	TrajectorySource   string
	UsedClaude         bool
	UsedNonGeminiModel bool
	Usage              *modelUsage
}

type stepRow struct {
	idx          int
	stepType     int
	status       int
	metadata     []byte
	errorDetails []byte
	payload      []byte
}

func (s *Source) ParseFile(path string, st source.FileState, window source.Window) ([]model.Turn, source.FileState, error) {
	var cur sqliteCursor
	if len(st.Meta) > 0 {
		_ = json.Unmarshal(st.Meta, &cur)
	}

	db, err := openReadOnly(path)
	if err != nil {
		return nil, st, fmt.Errorf("antigravity sqlite open %s: %w", path, err)
	}
	defer db.Close()

	if ok, err := hasTable(db, "steps"); err != nil {
		return nil, st, fmt.Errorf("antigravity sqlite %s: %w", path, err)
	} else if !ok {
		return nil, st, fmt.Errorf("antigravity sqlite schema incompatible at %s: missing steps table", path)
	}

	fileCID := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	cascadeID, trajSource := readTrajectoryMeta(db)
	if cascadeID == "" {
		cascadeID = fileCID
	}

	blobCWD, blobCascadeID := readTrajectoryMetadataBlob(db)
	if cascadeID == "" && blobCascadeID != "" {
		cascadeID = blobCascadeID
	}

	s.mu.Lock()
	sum, hasSum := s.summaries[cascadeID]
	if !hasSum && fileCID != cascadeID {
		sum, hasSum = s.summaries[fileCID]
	}
	s.mu.Unlock()

	sessionID := cascadeID
	if hasSum && sum.ParentID != "" {
		sessionID = s.rootConversationID(cascadeID)
	}
	sessionTitle := ""
	if hasSum {
		sessionTitle = sum.Title
		if sessionID != cascadeID {
			s.mu.Lock()
			rootSum, rootOK := s.summaries[sessionID]
			s.mu.Unlock()
			if rootOK && rootSum.Title != "" {
				sessionTitle = rootSum.Title
			}
		}
	}
	if sessionTitle == "" && cur.Title != "" {
		sessionTitle = cur.Title
	}
	cwd := firstNonEmpty(blobCWD, sum.CWD)
	project := projectName(cwd)

	// If a title appeared or changed since the previous scan, re-emit this small
	// conversation DB from step 0 so ON CONFLICT + title sync updates earlier rows.
	minStepIdx := -1
	if cur.HasStep && (sessionTitle == "" || sessionTitle == cur.Title) {
		minStepIdx = cur.LastStepIdx
	}

	stepToGen, enumToModel, enumToDisplay := readGenMetadata(db)

	rows, err := db.Query(`SELECT idx, step_type, status, metadata, error_details, step_payload FROM steps ORDER BY idx ASC`)
	if err != nil {
		return nil, st, fmt.Errorf("antigravity sqlite steps %s: %w", path, err)
	}

	var steps []stepRow
	errStepIdxs := make(map[int]bool)
	maxIdx := cur.LastStepIdx
	hasStep := cur.HasStep
	for rows.Next() {
		var sr stepRow
		if scanErr := rows.Scan(&sr.idx, &sr.stepType, &sr.status, &sr.metadata, &sr.errorDetails, &sr.payload); scanErr != nil {
			continue
		}
		if len(sr.errorDetails) > 0 {
			errStepIdxs[sr.idx] = true
		}
		if !hasStep || sr.idx > maxIdx {
			maxIdx = sr.idx
			hasStep = true
		}
		steps = append(steps, sr)
	}
	rowsErr := rows.Err()
	rows.Close()
	// Close the SQLite handle before sampling sqliteWatchToken so any transient
	// WAL/SHM state is settled and matches what ContentToken sees on the next scan.
	_ = db.Close()
	if rowsErr != nil {
		return nil, st, fmt.Errorf("antigravity sqlite iterate %s: %w", path, rowsErr)
	}

	var out []model.Turn
	for _, sr := range steps {
		if sr.idx <= minStepIdx {
			continue
		}
		if len(sr.metadata) == 0 {
			continue
		}
		ts, usage := parseStepMetadata(sr.metadata)
		if usage == nil {
			continue
		}
		if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.CacheReadTokens == 0 && usage.ReasoningTokens == 0 {
			continue
		}
		if !window.Contains(ts) {
			continue
		}

		gi := stepToGen[sr.idx]
		modelID := ""
		modelDisplay := ""
		effort := ""
		trajSourceStr := ""
		usedClaude := false
		usedNonGemini := false
		if gi != nil {
			modelID = gi.Model
			modelDisplay = gi.ModelDisplayName
			effort = gi.Effort
			trajSourceStr = gi.TrajectorySource
			usedClaude = gi.UsedClaude
			usedNonGemini = gi.UsedNonGeminiModel
		}
		if modelID == "" && usage.ModelEnum != 0 {
			modelID = enumToModel[usage.ModelEnum]
		}
		if effort == "" && modelDisplay == "" && usage.ModelEnum != 0 {
			modelDisplay = enumToDisplay[usage.ModelEnum]
			effort = parseEffortFromDisplayName(modelDisplay)
		}

		toolCalls := 0
		if sr.stepType == stepTypePlannerResponse {
			toolCalls = countPlannerToolCalls(sr.payload)
		}
		toolErrors := 0
		if gi != nil {
			for _, si := range gi.StepIdxs {
				if si != sr.idx && errStepIdxs[si] {
					toolErrors++
				}
			}
		}

		reasoning := usage.ReasoningTokens
		if reasoning > usage.OutputTokens {
			reasoning = usage.OutputTokens
		}
		u := model.NewSplitUsage(usage.InputTokens, usage.OutputTokens, usage.CacheReadTokens, 0, reasoning, nil, model.UsageObserved)

		harness, client := classifyHarness(path, trajSource, trajSourceStr, sum.Source)
		provider := classifyProvider(modelID, usage.APIProvider, usedClaude, usedNonGemini)
		recID := recordID(cascadeID, sr.idx, usage.ResponseID)

		out = append(out, model.Turn{
			Timestamp:       ts,
			Harness:         harness,
			Client:          client,
			Provider:        provider,
			Model:           modelID,
			ReasoningEffort: effort,
			Project:         project,
			CWD:             cwd,
			SessionID:       sessionID,
			SessionTitle:    sessionTitle,
			RecordID:        recID,
			TurnID:          fmt.Sprintf("step-%d", sr.idx),
			EventKind:       classifyEventKind(sr.stepType),
			ToolCalls:       toolCalls,
			ToolErrors:      toolErrors,
			Usage:           u,
			SourceFile:      path,
			SourceLine:      sr.idx + 1,
		})
	}

	next := st
	if info, statErr := os.Stat(path); statErr == nil {
		next.Offset = info.Size()
		next.Line = len(steps)
	}
	nextCur := sqliteCursor{
		Watch:       sqliteWatchToken(path) + "|t:" + sessionTitle,
		LastStepIdx: maxIdx,
		HasStep:     hasStep,
		Title:       sessionTitle,
	}
	if metaJSON, marshalErr := json.Marshal(nextCur); marshalErr == nil {
		next.Meta = metaJSON
	}
	return out, next, nil
}

func (s *Source) rootConversationID(id string) string {
	s.mu.Lock()
	summaries := s.summaries
	s.mu.Unlock()
	seen := make(map[string]struct{})
	cur := id
	for range 64 {
		m, ok := summaries[cur]
		if !ok || m.ParentID == "" {
			return cur
		}
		if _, loop := seen[cur]; loop {
			return cur
		}
		seen[cur] = struct{}{}
		cur = m.ParentID
	}
	return cur
}

func recordID(cascadeID string, stepIdx int, responseID string) string {
	if id := strings.TrimSpace(responseID); id != "" {
		return "antigravity:resp:" + id
	}
	return fmt.Sprintf("antigravity:%s:step:%d", cascadeID, stepIdx)
}

func classifyEventKind(stepType int) string {
	switch stepType {
	case stepTypePlannerResponse:
		return "assistant"
	case stepTypeCheckpoint:
		return "checkpoint"
	default:
		return fmt.Sprintf("step-%d", stepType)
	}
}

func classifyHarness(path string, trajSource int, genSource, summarySource string) (harness, client string) {
	slash := strings.ToLower(filepath.ToSlash(path))
	srcUpper := strings.ToUpper(strings.TrimSpace(firstNonEmpty(genSource, summarySource)))
	switch {
	case trajSource == trajectorySourceCLI || strings.HasSuffix(srcUpper, "_CLI") || strings.Contains(slash, "/antigravity-cli/"):
		return "antigravity-cli", "Antigravity CLI"
	case strings.HasSuffix(srcUpper, "_IDE") || strings.Contains(slash, "/antigravity-ide/"):
		return "antigravity-ide", "Antigravity IDE"
	case trajSource == trajectorySourceDesktop || strings.Contains(srcUpper, "CASCADE_CLIENT"):
		return "antigravity", "Antigravity"
	default:
		return "antigravity", "Antigravity"
	}
}

func classifyProvider(modelID string, apiProvider uint64, usedClaude, usedNonGemini bool) string {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case usedClaude || strings.HasPrefix(lower, "claude-"):
		return "anthropic"
	case strings.HasPrefix(lower, "gpt-"), strings.HasPrefix(lower, "o1-"),
		strings.HasPrefix(lower, "o3-"), strings.HasPrefix(lower, "o4-"):
		return "openai"
	case strings.HasPrefix(lower, "gemini-"), strings.HasPrefix(lower, "gemma-"):
		return "google"
	case apiProvider == apiProviderGoogleGemini && !usedClaude && !usedNonGemini:
		return "google"
	default:
		return ""
	}
}

// parseEffortFromDisplayName extracts an explicit reasoning-effort suffix from
// Antigravity's persisted model selection display label, e.g.
// "Gemini 4 Neon (High)" -> "high". Returns "" when no recognized effort suffix
// is present; nothing is guessed from token counts or model names.
func parseEffortFromDisplayName(display string) string {
	display = strings.TrimSpace(display)
	if !strings.HasSuffix(display, ")") {
		return ""
	}
	open := strings.LastIndexByte(display, '(')
	if open < 0 || open+1 >= len(display)-1 {
		return ""
	}
	tag := strings.ToLower(strings.TrimSpace(display[open+1 : len(display)-1]))
	switch tag {
	case "minimal", "low", "medium", "high", "max", "ultra", "off", "none":
		return tag
	default:
		return ""
	}
}

func readTrajectoryMeta(db *sql.DB) (cascadeID string, source int) {
	if ok, err := hasTable(db, "trajectory_meta"); err != nil || !ok {
		return "", 0
	}
	var cid sql.NullString
	var src sql.NullInt64
	if err := db.QueryRow(`SELECT cascade_id, source FROM trajectory_meta LIMIT 1`).Scan(&cid, &src); err != nil {
		return "", 0
	}
	return strings.TrimSpace(cid.String), int(src.Int64)
}

func readTrajectoryMetadataBlob(db *sql.DB) (cwd, cascadeID string) {
	if ok, err := hasTable(db, "trajectory_metadata_blob"); err != nil || !ok {
		return "", ""
	}
	var data []byte
	if err := db.QueryRow(`SELECT data FROM trajectory_metadata_blob LIMIT 1`).Scan(&data); err != nil || len(data) == 0 {
		return "", ""
	}
	fields, err := decodeProtoFields(data)
	if err != nil {
		return "", ""
	}
	var wsURI string
	for _, f := range fields {
		if f.wireType != wireBytes {
			continue
		}
		switch f.num {
		case 1:
			// WorkspaceInfo submessage: field 1 = workspace_uri, field 2 = git_root_uri
			if sub, subErr := decodeProtoFields(f.bytes); subErr == nil {
				for _, sf := range sub {
					if sf.wireType == wireBytes && (sf.num == 1 || sf.num == 2) && wsURI == "" {
						wsURI = strings.TrimSpace(string(sf.bytes))
					}
				}
			}
		case 6:
			if cascadeID == "" {
				cascadeID = strings.TrimSpace(string(f.bytes))
			}
		case 7:
			if v := strings.TrimSpace(string(f.bytes)); v != "" {
				wsURI = v
			}
		}
	}
	return uriToLocalPath(wsURI), cascadeID
}

func readGenMetadata(db *sql.DB) (map[int]*genInfo, map[uint64]string, map[uint64]string) {
	stepToGen := make(map[int]*genInfo)
	enumToModel := make(map[uint64]string)
	enumToDisplay := make(map[uint64]string)

	if ok, err := hasTable(db, "gen_metadata"); err != nil || !ok {
		return stepToGen, enumToModel, enumToDisplay
	}
	rows, err := db.Query(`SELECT idx, data FROM gen_metadata ORDER BY idx ASC`)
	if err != nil {
		return stepToGen, enumToModel, enumToDisplay
	}
	defer rows.Close()

	for rows.Next() {
		var idx int
		var data []byte
		if scanErr := rows.Scan(&idx, &data); scanErr != nil || len(data) == 0 {
			continue
		}
		gi := parseGenMetadataBlob(data)
		if gi == nil {
			continue
		}
		if gi.ModelEnum != 0 && gi.Model != "" {
			enumToModel[gi.ModelEnum] = gi.Model
		}
		if gi.ModelEnum != 0 && gi.ModelDisplayName != "" {
			enumToDisplay[gi.ModelEnum] = gi.ModelDisplayName
		}
		for _, si := range gi.StepIdxs {
			stepToGen[si] = gi
		}
	}
	return stepToGen, enumToModel, enumToDisplay
}

func parseGenMetadataBlob(data []byte) *genInfo {
	outer, err := decodeProtoFields(data)
	if err != nil {
		return nil
	}
	gi := &genInfo{}
	var innerBuf []byte
	for _, f := range outer {
		switch f.num {
		case 1:
			if f.wireType == wireBytes {
				innerBuf = f.bytes
			}
		case 2:
			switch f.wireType {
			case wireBytes:
				gi.StepIdxs = append(gi.StepIdxs, decodePackedVarints(f.bytes)...)
			case wireVarint:
				gi.StepIdxs = append(gi.StepIdxs, int(f.varint))
			}
		}
	}
	if len(innerBuf) == 0 {
		return nil
	}
	inner, err := decodeProtoFields(innerBuf)
	if err != nil {
		return nil
	}
	for _, f := range inner {
		switch f.num {
		case 3:
			if f.wireType == wireVarint {
				gi.ModelEnum = f.varint
			}
		case 4:
			if f.wireType == wireBytes {
				gi.Usage = parseModelUsage(f.bytes)
			}
		case 19:
			if f.wireType == wireBytes {
				gi.Model = strings.TrimSpace(string(f.bytes))
			}
		case 20:
			if f.wireType == wireBytes {
				if k, v, ok := decodeStringPair(f.bytes); ok {
					switch k {
					case "trajectory_source":
						gi.TrajectorySource = strings.TrimSpace(v)
					case "used_claude":
						gi.UsedClaude = strings.EqualFold(strings.TrimSpace(v), "true")
					case "used_non_gemini_model":
						gi.UsedNonGeminiModel = strings.EqualFold(strings.TrimSpace(v), "true")
					}
				}
			}
		case 21:
			if f.wireType == wireBytes {
				gi.ModelDisplayName = strings.TrimSpace(string(f.bytes))
				gi.Effort = parseEffortFromDisplayName(gi.ModelDisplayName)
			}
		}
	}
	return gi
}

func parseStepMetadata(data []byte) (time.Time, *modelUsage) {
	fields, err := decodeProtoFields(data)
	if err != nil {
		return time.Time{}, nil
	}
	var created, completed, finished time.Time
	var usage *modelUsage
	for _, f := range fields {
		if f.wireType != wireBytes {
			continue
		}
		switch f.num {
		case 1:
			created = decodeProtoTimestamp(f.bytes)
		case 7:
			completed = decodeProtoTimestamp(f.bytes)
		case 8:
			finished = decodeProtoTimestamp(f.bytes)
		case 9:
			usage = parseModelUsage(f.bytes)
		}
	}
	ts := completed
	if ts.IsZero() {
		ts = finished
	}
	if ts.IsZero() {
		ts = created
	}
	return ts, usage
}

func parseModelUsage(data []byte) *modelUsage {
	fields, err := decodeProtoFields(data)
	if err != nil {
		return nil
	}
	u := &modelUsage{}
	var f7, f11, f12 string
	for _, f := range fields {
		switch f.num {
		case 1:
			if f.wireType == wireVarint {
				u.ModelEnum = f.varint
			}
		case 2:
			if f.wireType == wireVarint {
				u.InputTokens = int64(f.varint)
			}
		case 3:
			if f.wireType == wireVarint {
				u.OutputTokens = int64(f.varint)
			}
		case 5:
			if f.wireType == wireVarint {
				u.CacheReadTokens = int64(f.varint)
			}
		case 6:
			if f.wireType == wireVarint {
				u.APIProvider = f.varint
			}
		case 7:
			if f.wireType == wireBytes {
				f7 = strings.TrimSpace(string(f.bytes))
			}
		case 9:
			if f.wireType == wireVarint {
				u.ReasoningTokens = int64(f.varint)
			}
		case 11:
			if f.wireType == wireBytes {
				f11 = strings.TrimSpace(string(f.bytes))
			}
		case 12:
			if f.wireType == wireBytes {
				f12 = strings.TrimSpace(string(f.bytes))
			}
		}
	}
	u.ResponseID = firstNonEmpty(f7, f11, f12)
	return u
}

// countPlannerToolCalls counts repeated field 7 (tool_calls) inside
// step_payload.field[20] (PlannerResponse).
func countPlannerToolCalls(payload []byte) int {
	if len(payload) == 0 {
		return 0
	}
	outer, err := decodeProtoFields(payload)
	if err != nil {
		return 0
	}
	count := 0
	for _, f := range outer {
		if f.num != 20 || f.wireType != wireBytes {
			continue
		}
		inner, innerErr := decodeProtoFields(f.bytes)
		if innerErr != nil {
			continue
		}
		for _, sf := range inner {
			if sf.num == 7 && sf.wireType == wireBytes {
				count++
			}
		}
	}
	return count
}

func indexSummariesDB(path string, into map[string]summaryMeta) error {
	db, err := openReadOnly(path)
	if err != nil {
		return fmt.Errorf("summaries open %s: %w", path, err)
	}
	defer db.Close()

	if ok, err := hasTable(db, "conversation_summaries"); err != nil {
		return fmt.Errorf("summaries %s: %w", path, err)
	} else if !ok {
		return nil
	}

	rows, err := db.Query(`SELECT conversation_id, title, preview, workspace_uris, source, parent_conversation_id FROM conversation_summaries`)
	if err != nil {
		return fmt.Errorf("summaries query %s: %w", path, err)
	}
	defer rows.Close()

	for rows.Next() {
		var cid string
		var title, preview, wsURIs, src, parent sql.NullString
		if scanErr := rows.Scan(&cid, &title, &preview, &wsURIs, &src, &parent); scanErr != nil {
			continue
		}
		cid = strings.TrimSpace(cid)
		if cid == "" {
			continue
		}
		existing := into[cid]
		existing.ID = cid
		if p := strings.TrimSpace(parent.String); p != "" && existing.ParentID == "" {
			existing.ParentID = p
		}
		if s := strings.TrimSpace(src.String); s != "" && existing.Source == "" {
			existing.Source = s
		}
		if cwd := firstWorkspacePath(wsURIs.String); cwd != "" && existing.CWD == "" {
			existing.CWD = cwd
		}

		// Explicit title always wins across roots (e.g. antigravity-cli writes
		// explicit titles into its own conversation_summaries.db while the
		// shared copy may only carry a prompt preview).
		if t := sanitizeTitle(title.String); t != "" {
			existing.Title = t
			existing.ExplicitTitle = true
		} else if !existing.ExplicitTitle && existing.Title == "" && strings.TrimSpace(src.String) == "" {
			// Legacy desktop summaries stored the short auto-generated title in
			// preview with title=''. Never fall back to preview for CLI rows,
			// which populate preview with the raw first user prompt.
			if p := strings.TrimSpace(preview.String); p != "" && !strings.ContainsAny(p, "\r\n") && utf8.RuneCountInString(p) <= 120 {
				existing.Title = p
			}
		}
		into[cid] = existing
	}
	return rows.Err()
}

func firstWorkspacePath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var uris []string
	if json.Unmarshal([]byte(raw), &uris) == nil {
		for _, u := range uris {
			if p := uriToLocalPath(u); p != "" {
				return p
			}
		}
	}
	return uriToLocalPath(raw)
}

// uriToLocalPath converts a file:// URI such as
// "file:///c%3A/Users/root/Documents/repo" into a clean local filesystem path.
func uriToLocalPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(raw), "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	p, err := url.PathUnescape(u.Path)
	if err != nil {
		p = u.Path
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		p = "//" + u.Host + p
	}
	// Trim leading slash before Windows drive letter: "/c:/Users/..." -> "C:/Users/..."
	if len(p) >= 3 && p[0] == '/' && isASCIIAlpha(p[1]) && p[2] == ':' {
		p = strings.ToUpper(p[1:2]) + p[2:]
		if runtime.GOOS == "windows" {
			return filepath.Clean(strings.ReplaceAll(p, "/", `\`))
		}
		return p
	}
	return filepath.Clean(p)
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func sanitizeTitle(v string) string {
	v = strings.TrimSpace(v)
	v = strings.ReplaceAll(v, "\r\n", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.TrimSpace(v)
}

func hasTable(db *sql.DB, name string) (bool, error) {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	dsn := "file:" + filepath.ToSlash(abs) + "?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if pingErr := db.Ping(); pingErr != nil {
		db.Close()
		return nil, pingErr
	}
	return db, nil
}

func projectName(cwd string) string {
	v := strings.TrimRight(strings.ReplaceAll(cwd, "\\", "/"), "/")
	if v == "" {
		return ""
	}
	if i := strings.LastIndexByte(v, '/'); i >= 0 {
		return v[i+1:]
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
