package query

// The Sessions surface aggregates normalized turn evidence into one row per
// (harness, session_id), enriched with session-level metadata (title, cwd,
// project, git branch, source file) from agent_sessions. It is built for
// finding and resuming historical sessions across CLI/TUI/desktop harnesses
// by human-readable title and workspace path rather than opaque session IDs.

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/billyham07/harness-observer/internal/pricing"
)

const (
	DefaultSessionPageSize = 50
	MaxSessionPageSize     = 200
)

type SessionSort string

const (
	SessionSortRecent SessionSort = "recent"
	SessionSortTokens SessionSort = "tokens"
	SessionSortTurns  SessionSort = "turns"
	SessionSortTitle  SessionSort = "title"
)

var sessionSortExpr = map[SessionSort]string{
	SessionSortRecent: "last_seen_unix",
	SessionSortTokens: "observed_tokens",
	SessionSortTurns:  "turns",
	SessionSortTitle:  "COALESCE(LOWER(session_title), '')",
}

func SessionSorts() []string {
	return []string{
		string(SessionSortRecent),
		string(SessionSortTokens),
		string(SessionSortTurns),
		string(SessionSortTitle),
	}
}

type SessionQuery struct {
	Filter     Filter
	Sort       SessionSort
	Ascending  bool
	TitledOnly bool
	Page       int
	PageSize   int
}

type SessionRow struct {
	Harness           string    `json:"harness"`
	SessionID         string    `json:"session_id"`
	SessionTitle      *string   `json:"session_title"`
	Client            *string   `json:"client"`
	Provider          *string   `json:"provider"`
	Model             *string   `json:"model"`
	ReasoningEffort   *string   `json:"reasoning_effort"`
	Project           *string   `json:"project"`
	CWD               *string   `json:"cwd"`
	GitBranch         *string   `json:"git_branch"`
	SourceFile        string    `json:"source_file"`
	FirstSeen         time.Time `json:"first_seen"`
	LastSeen          time.Time `json:"last_seen"`
	Turns             int64     `json:"turns"`
	InputTokens       int64     `json:"input_tokens"`
	CacheReadTokens   int64     `json:"cache_read_tokens"`
	CacheWriteTokens  int64     `json:"cache_write_tokens"`
	PromptTokens      int64     `json:"prompt_tokens"`
	OutputTokens      int64     `json:"output_tokens"`
	ReasoningTokens   int64     `json:"reasoning_tokens"`
	ObservedTokens    int64     `json:"observed_tokens"`
	ToolCalls         int64     `json:"tool_calls"`
	ToolErrors        *int64    `json:"tool_errors"`
	ToolErrorEvidence string    `json:"tool_error_evidence"`
	ReportedCostUSD   *float64  `json:"reported_cost_usd"`
	EstimatedCostUSD  *float64  `json:"estimated_api_cost_usd,omitempty"`
	PricingCoverage   *float64  `json:"pricing_coverage_ratio,omitempty"`
}

type SessionHarnessCount struct {
	Harness  string `json:"harness"`
	Sessions int64  `json:"sessions"`
}

type SessionPage struct {
	Rows             []SessionRow          `json:"rows"`
	HarnessCounts    []SessionHarnessCount `json:"harness_counts"`
	Page             int                   `json:"page"`
	PageSize         int                   `json:"page_size"`
	Total            int64                 `json:"total"`
	Pages            int64                 `json:"pages"`
	HasMore          bool                  `json:"has_more"`
	Sort             string                `json:"sort"`
	Order            string                `json:"order"`
	PricingAvailable bool                  `json:"pricing_available"`
	Empty            *LogEmptyState        `json:"empty_state,omitempty"`
}

func (q SessionQuery) normalize() (sortKey SessionSort, page, pageSize int, err error) {
	sortKey = SessionSort(strings.ToLower(strings.TrimSpace(string(q.Sort))))
	if sortKey == "" {
		sortKey = SessionSortRecent
	}
	if _, ok := sessionSortExpr[sortKey]; !ok {
		return "", 0, 0, fmt.Errorf("unknown session sort %q (known: %s)", q.Sort, strings.Join(SessionSorts(), ", "))
	}
	page = q.Page
	if page < 1 {
		page = 1
	}
	pageSize = q.PageSize
	if pageSize <= 0 {
		pageSize = DefaultSessionPageSize
	}
	if pageSize > MaxSessionPageSize {
		pageSize = MaxSessionPageSize
	}
	return sortKey, page, pageSize, nil
}

// QuerySessions returns a paginated list of sessions matching the filter.
//
// Search is evaluated against the aggregated session record (title, project,
// cwd, git_branch, model, harness, session_id) so users can locate any CLI/TUI
// or desktop session by title or folder path even when individual turns did
// not carry the title directly.
func QuerySessions(ctx context.Context, db *sql.DB, q SessionQuery, pricer Pricer) (SessionPage, error) {
	sortKey, page, pageSize, err := q.normalize()
	if err != nil {
		return SessionPage{}, err
	}
	direction := "DESC"
	if q.Ascending {
		direction = "ASC"
	}
	out := SessionPage{
		Rows:             []SessionRow{},
		HarnessCounts:    []SessionHarnessCount{},
		Page:             page,
		PageSize:         pageSize,
		Sort:             string(sortKey),
		Order:            strings.ToLower(direction),
		PricingAvailable: pricer != nil,
	}

	// Apply structured filters (time range, hierarchy, facets, exact IDs) on
	// turns first, then apply free-text search and titled_only at session level.
	turnFilter := q.Filter
	searchTerm := strings.TrimSpace(turnFilter.Search)
	turnFilter.Search = ""
	turnWhere, turnArgs := turnFilter.where()
	cte := sessionsCTE(turnWhere)

	var postClauses []string
	var postArgs []any
	if q.TitledOnly {
		postClauses = append(postClauses, `session_title IS NOT NULL AND TRIM(session_title) != ''`)
	}
	if searchTerm != "" {
		pattern := "%" + escapeLike(searchTerm) + "%"
		postClauses = append(postClauses, `(
			COALESCE(session_title, '') ILIKE ? ESCAPE '\' OR
			COALESCE(project, '') ILIKE ? ESCAPE '\' OR
			COALESCE(cwd, '') ILIKE ? ESCAPE '\' OR
			COALESCE(git_branch, '') ILIKE ? ESCAPE '\' OR
			COALESCE(model, '') ILIKE ? ESCAPE '\' OR
			harness ILIKE ? ESCAPE '\' OR
			session_id ILIKE ? ESCAPE '\'
		)`)
		postArgs = append(postArgs, pattern, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	postWhere := ""
	if len(postClauses) > 0 {
		postWhere = " WHERE " + strings.Join(postClauses, " AND ")
	}

	allArgs := append(append([]any{}, turnArgs...), postArgs...)

	// Compute per-harness session counts across all matching pages, excluding
	// the harness/hierarchy selection itself (matching BuildHierarchy/BuildFacets)
	// so sidebar harness pills stay accurate and switchable across pages.
	if len(turnFilter.Selection) == 0 && len(turnFilter.Harness) == 0 {
		counts, total, err := querySessionHarnessCounts(ctx, db, cte, postWhere, allArgs)
		if err != nil {
			return SessionPage{}, err
		}
		out.HarnessCounts = counts
		out.Total = total
	} else {
		if err := db.QueryRowContext(ctx, cte+" SELECT COUNT(*) FROM sessions"+postWhere, allArgs...).Scan(&out.Total); err != nil {
			return SessionPage{}, err
		}
		optionsFilter := turnFilter
		optionsFilter.Selection = nil
		optionsFilter.Harness = nil
		optWhere, optTurnArgs := optionsFilter.where()
		optArgs := append(append([]any{}, optTurnArgs...), postArgs...)
		counts, _, err := querySessionHarnessCounts(ctx, db, sessionsCTE(optWhere), postWhere, optArgs)
		if err != nil {
			return SessionPage{}, err
		}
		out.HarnessCounts = counts
	}

	if out.Total == 0 {
		empty, emptyErr := emptyState(ctx, db, q.Filter)
		if emptyErr != nil {
			return SessionPage{}, emptyErr
		}
		out.Empty = empty
		return out, nil
	}
	out.Pages = (out.Total + int64(pageSize) - 1) / int64(pageSize)
	out.HasMore = int64(page)*int64(pageSize) < out.Total

	selectSQL := fmt.Sprintf(`%s
	SELECT
		harness, session_id, session_title, client, provider, model, reasoning_effort,
		project, cwd, git_branch, COALESCE(source_file, ''),
		first_seen_unix, last_seen_unix, turns,
		input_tokens, cache_read_tokens, cache_write_tokens, prompt_tokens,
		output_tokens, reasoning_tokens, observed_tokens,
		tool_calls, tool_errors, reported_cost_rows, reported_cost_usd
	FROM sessions%s
	ORDER BY %s %s, last_seen_unix DESC, harness ASC, session_id ASC
	LIMIT ? OFFSET ?`, cte, postWhere, sessionSortExpr[sortKey], direction)
	pageArgs := append(append([]any{}, allArgs...), pageSize, (page-1)*pageSize)

	rows, err := db.QueryContext(ctx, selectSQL, pageArgs...)
	if err != nil {
		return SessionPage{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			r                                                 SessionRow
			title, client, provider, modelName, effort        sql.NullString
			project, cwd, gitBranch                           sql.NullString
			firstUnix, lastUnix, toolErrors, reportedCostRows int64
			reportedCost                                      float64
		)
		if err := rows.Scan(
			&r.Harness, &r.SessionID, &title, &client, &provider, &modelName, &effort,
			&project, &cwd, &gitBranch, &r.SourceFile,
			&firstUnix, &lastUnix, &r.Turns,
			&r.InputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.PromptTokens,
			&r.OutputTokens, &r.ReasoningTokens, &r.ObservedTokens,
			&r.ToolCalls, &toolErrors, &reportedCostRows, &reportedCost,
		); err != nil {
			return SessionPage{}, err
		}
		r.SessionTitle = nullString(title)
		r.Client = nullString(client)
		r.Provider = nullString(provider)
		r.Model = nullString(modelName)
		r.ReasoningEffort = nullString(effort)
		r.Project = nullString(project)
		r.CWD = nullString(cwd)
		r.GitBranch = nullString(gitBranch)
		if firstUnix > 0 {
			r.FirstSeen = time.Unix(firstUnix, 0).UTC()
		}
		if lastUnix > 0 {
			r.LastSeen = time.Unix(lastUnix, 0).UTC()
		}
		if toolErrors > 0 || toolErrorEvidence[harnessFamily(r.Harness)] {
			v := toolErrors
			r.ToolErrors = &v
			r.ToolErrorEvidence = ToolErrorsObserved
		} else {
			r.ToolErrorEvidence = ToolErrorsUnavailable
		}
		if reportedCostRows > 0 {
			v := reportedCost
			r.ReportedCostUSD = &v
		}
		out.Rows = append(out.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return SessionPage{}, err
	}

	if pricer != nil && len(out.Rows) > 0 {
		if err := priceSessions(ctx, db, turnFilter, pricer, out.Rows); err != nil {
			return SessionPage{}, err
		}
	}
	return out, nil
}

func sessionsCTE(turnWhere string) string {
	return `WITH enriched AS (
		SELECT * FROM (
			SELECT
				t.* EXCLUDE (session_title, cwd, project, git_branch, source_file),
				COALESCE(s.session_title, t.session_title) AS session_title,
				COALESCE(t.cwd, s.cwd) AS cwd,
				COALESCE(t.project, s.project) AS project,
				COALESCE(t.git_branch, s.git_branch) AS git_branch,
				COALESCE(t.source_file, s.source_file) AS source_file
			FROM agent_turns AS t
			LEFT JOIN agent_sessions AS s ON s.harness = t.harness AND s.session_id = t.session_id
		) AS agent_turns` + turnWhere + `
	),
	sessions AS (
		SELECT
			harness,
			session_id,
			arg_max(session_title, ts_unix) FILTER (WHERE session_title IS NOT NULL) AS session_title,
			arg_max(client, ts_unix) FILTER (WHERE client IS NOT NULL) AS client,
			arg_max(provider, ts_unix) FILTER (WHERE provider IS NOT NULL) AS provider,
			arg_max(model, ts_unix) FILTER (WHERE model IS NOT NULL) AS model,
			arg_max(reasoning_effort, ts_unix) FILTER (WHERE reasoning_effort IS NOT NULL) AS reasoning_effort,
			arg_max(project, ts_unix) FILTER (WHERE project IS NOT NULL) AS project,
			arg_max(cwd, ts_unix) FILTER (WHERE cwd IS NOT NULL) AS cwd,
			arg_max(git_branch, ts_unix) FILTER (WHERE git_branch IS NOT NULL) AS git_branch,
			arg_max(source_file, ts_unix) FILTER (WHERE source_file IS NOT NULL) AS source_file,
			MIN(ts_unix) AS first_seen_unix,
			MAX(ts_unix) AS last_seen_unix,
			COUNT(*) AS turns,
			COALESCE(SUM(input_tokens), 0) AS input_tokens,
			COALESCE(SUM(cache_read_tokens), 0) AS cache_read_tokens,
			COALESCE(SUM(cache_write_tokens), 0) AS cache_write_tokens,
			COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
			COALESCE(SUM(output_tokens), 0) AS output_tokens,
			COALESCE(SUM(reasoning_tokens), 0) AS reasoning_tokens,
			COALESCE(SUM(prompt_tokens + output_tokens), 0) AS observed_tokens,
			COALESCE(SUM(tool_calls), 0) AS tool_calls,
			COALESCE(SUM(tool_errors), 0) AS tool_errors,
			COUNT(cost_usd) AS reported_cost_rows,
			COALESCE(SUM(cost_usd), 0) AS reported_cost_usd
		FROM enriched
		GROUP BY harness, session_id
	)`
}

func querySessionHarnessCounts(ctx context.Context, db *sql.DB, cte, postWhere string, args []any) ([]SessionHarnessCount, int64, error) {
	rows, err := db.QueryContext(
		ctx,
		cte+" SELECT harness, COUNT(*) AS n FROM sessions"+postWhere+" GROUP BY harness ORDER BY n DESC, harness ASC",
		args...,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	counts := []SessionHarnessCount{}
	var total int64
	for rows.Next() {
		var c SessionHarnessCount
		if err := rows.Scan(&c.Harness, &c.Sessions); err != nil {
			return nil, 0, err
		}
		counts = append(counts, c)
		total += c.Sessions
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return counts, total, nil
}

// priceSessions computes query-time API-equivalent cost estimates for the
// current page of sessions by aggregating token buckets per (harness,
// session_id, model). Prices are never stored.
func priceSessions(ctx context.Context, db *sql.DB, turnFilter Filter, pricer Pricer, pageRows []SessionRow) error {
	type key struct{ harness, sessionID string }
	index := make(map[key]int, len(pageRows))
	pairs := make([]string, 0, len(pageRows))
	args := make([]any, 0, len(pageRows)*2+8)
	where, filterArgs := turnFilter.where()
	args = append(args, filterArgs...)
	for i, r := range pageRows {
		index[key{r.Harness, r.SessionID}] = i
		pairs = append(pairs, "(harness = ? AND session_id = ?)")
		args = append(args, r.Harness, r.SessionID)
	}
	cond := "(" + strings.Join(pairs, " OR ") + ")"
	if where == "" {
		where = " WHERE " + cond
	} else {
		where += " AND " + cond
	}
	sqlText := `SELECT harness, session_id, COALESCE(model, ''),
		COALESCE(SUM(input_tokens), 0), COALESCE(SUM(cache_read_tokens), 0),
		COALESCE(SUM(cache_write_tokens), 0), COALESCE(SUM(output_tokens), 0)
		FROM agent_turns` + where + ` GROUP BY harness, session_id, COALESCE(model, '')`

	rows, err := db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	type acc struct {
		total    float64
		priced   int64
		unpriced int64
	}
	totals := make(map[key]*acc, len(pageRows))
	for rows.Next() {
		var harness, sessionID, modelName string
		var inTok, readTok, writeTok, outTok int64
		if err := rows.Scan(&harness, &sessionID, &modelName, &inTok, &readTok, &writeTok, &outTok); err != nil {
			return err
		}
		k := key{harness, sessionID}
		a := totals[k]
		if a == nil {
			a = &acc{}
			totals[k] = a
		}
		c := pricer.Cost(modelName, pricing.Buckets{
			Input:      inTok,
			CacheRead:  readTok,
			CacheWrite: writeTok,
			Output:     outTok,
		})
		a.total += c.Total
		a.priced += c.PricedTokens
		a.unpriced += c.UnpricedTokens
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for k, a := range totals {
		idx, ok := index[k]
		if !ok {
			continue
		}
		if totalTok := a.priced + a.unpriced; totalTok > 0 {
			cov := float64(a.priced) / float64(totalTok)
			pageRows[idx].PricingCoverage = &cov
		}
		if a.priced > 0 {
			cost := a.total
			pageRows[idx].EstimatedCostUSD = &cost
		}
	}
	return nil
}

// SessionSource identifies the authoritative local file backing one session.
// Looking this up from the store guarantees the transcript API never opens
// arbitrary user-supplied filesystem paths.
type SessionSource struct {
	Harness      string
	SessionID    string
	SessionTitle string
	CWD          string
	SourceFile   string
}

func LookupSessionSource(ctx context.Context, db *sql.DB, harness, sessionID string) (SessionSource, bool, error) {
	harness = strings.TrimSpace(harness)
	sessionID = strings.TrimSpace(sessionID)
	if harness == "" || sessionID == "" {
		return SessionSource{}, false, nil
	}
	var title, cwd, src sql.NullString
	err := db.QueryRowContext(ctx, `
		SELECT
			COALESCE(
				(SELECT session_title FROM agent_sessions WHERE harness = ? AND session_id = ? LIMIT 1),
				arg_max(session_title, ts_unix) FILTER (WHERE session_title IS NOT NULL)
			),
			COALESCE(
				arg_max(cwd, ts_unix) FILTER (WHERE cwd IS NOT NULL AND TRIM(cwd) != ''),
				(SELECT cwd FROM agent_sessions WHERE harness = ? AND session_id = ? LIMIT 1)
			),
			COALESCE(
				arg_max(source_file, ts_unix) FILTER (WHERE source_file IS NOT NULL AND TRIM(source_file) != ''),
				(SELECT source_file FROM agent_sessions WHERE harness = ? AND session_id = ? LIMIT 1)
			)
		FROM agent_turns
		WHERE harness = ? AND session_id = ?`,
		harness, sessionID, harness, sessionID, harness, sessionID, harness, sessionID,
	).Scan(&title, &cwd, &src)
	if err != nil {
		return SessionSource{}, false, err
	}
	if !src.Valid || strings.TrimSpace(src.String) == "" {
		return SessionSource{}, false, nil
	}
	return SessionSource{
		Harness:      harness,
		SessionID:    sessionID,
		SessionTitle: strings.TrimSpace(title.String),
		CWD:          strings.TrimSpace(cwd.String),
		SourceFile:   strings.TrimSpace(src.String),
	}, true, nil
}
