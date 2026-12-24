package services

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
)

// Usage ranges accepted by GET /api/v1/usage/summary?range= (docs/API.md §6.18).
const (
	UsageRange24h = "24h"
	UsageRange7d  = "7d"
	UsageRange30d = "30d"
	UsageRangeAll = "all"
)

// UsageClearedAtKey is the app_settings key holding the timestamp DELETE
// /api/v1/usage last ran. Runs older than it are excluded from every
// aggregate, so "Clear usage history" never has to destroy run rows (runs are
// referenced by messages and telemetry); it just moves the accounting origin.
const UsageClearedAtKey = "usage_cleared_at"

// usageTimeLayout matches the runs.created_at format exactly
// (strftime('%Y-%m-%dT%H:%M:%fZ') always emits millisecond precision), so the
// string comparisons in SQL are the same as time comparisons.
const usageTimeLayout = "2006-01-02T15:04:05.000Z"

// UsageTotals sums every run in the range. Cost is null until at least one
// run carries a priced cost_usd — an unpriced deployment reports null, never 0.
type UsageTotals struct {
	Runs            int      `json:"runs"`
	InputTokens     int64    `json:"input_tokens"`
	OutputTokens    int64    `json:"output_tokens"`
	CacheReadTokens int64    `json:"cache_read_tokens"`
	CostUSD         *float64 `json:"cost"`
}

// UsageDay is one UTC calendar day bucket of the by_day series.
type UsageDay struct {
	Day          string   `json:"day"`
	Runs         int      `json:"runs"`
	InputTokens  int64    `json:"input_tokens"`
	OutputTokens int64    `json:"output_tokens"`
	CostUSD      *float64 `json:"cost"`
}

// UsageSlice is one breakdown row (provider, model, session kind or role).
type UsageSlice struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Runs         int      `json:"runs"`
	InputTokens  int64    `json:"input_tokens"`
	OutputTokens int64    `json:"output_tokens"`
	CostUSD      *float64 `json:"cost"`
}

// UsageSummary is the GET /api/v1/usage/summary response.
type UsageSummary struct {
	Range      string       `json:"range"`
	From       string       `json:"from"`
	To         string       `json:"to"`
	Totals     UsageTotals  `json:"totals"`
	ByDay      []UsageDay   `json:"by_day"`
	ByProvider []UsageSlice `json:"by_provider"`
	ByModel    []UsageSlice `json:"by_model"`
	ByMode     []UsageSlice `json:"by_mode"`
	ByRole     []UsageSlice `json:"by_role"`
}

// UsageService aggregates token usage over model call rows (model_calls) with
// legacy runs that have no recorded calls. It stores no prompt or response
// text — every query reads only counts and token columns.
type UsageService struct {
	q *db.Queries
}

// NewUsageService builds the service over the shared Queries handle.
func NewUsageService(q *db.Queries) *UsageService { return &UsageService{q: q} }

// ValidUsageRange reports whether v is one of the four known ranges.
func ValidUsageRange(v string) bool {
	switch v {
	case UsageRange24h, UsageRange7d, UsageRange30d, UsageRangeAll:
		return true
	}
	return false
}

// Clear stamps the usage-cleared marker: every aggregate after this moment
// ignores runs that finished before it. Run rows themselves are untouched.
func (s *UsageService) Clear(ctx context.Context) (string, error) {
	stamp := time.Now().UTC().Format(usageTimeLayout)
	blob, err := json.Marshal(stamp)
	if err != nil {
		return "", fmt.Errorf("encode usage_cleared_at: %w", err)
	}
	if err := s.q.SetSetting(ctx, UsageClearedAtKey, string(blob)); err != nil {
		return "", fmt.Errorf("store usage_cleared_at: %w", err)
	}
	return stamp, nil
}

// usageClearedAt returns the stored marker, or "" when it was never set (or
// is corrupt — an unparseable marker must not hide usage forever).
func (s *UsageService) usageClearedAt(ctx context.Context) string {
	raw, ok, err := s.q.GetSetting(ctx, UsageClearedAtKey)
	if err != nil || !ok {
		return ""
	}
	var stamp string
	if json.Unmarshal([]byte(raw), &stamp) != nil || stamp == "" {
		return ""
	}
	if _, err := time.Parse(usageTimeLayout, stamp); err != nil {
		return ""
	}
	return stamp
}

// Summary aggregates the runs inside the requested range. An empty database
// yields zero totals, a nil cost and empty slices — the web layer renders
// "—" for that, never a fake 0.
func (s *UsageService) Summary(ctx context.Context, rng string) (*UsageSummary, error) {
	if !ValidUsageRange(rng) {
		return nil, fmt.Errorf("unknown usage range %q", rng)
	}
	cleared := s.usageClearedAt(ctx)
	now := time.Now().UTC().Format(usageTimeLayout)
	from := ""
	switch rng {
	case UsageRange24h:
		from = time.Now().UTC().Add(-24 * time.Hour).Format(usageTimeLayout)
	case UsageRange7d:
		from = time.Now().UTC().Add(-7 * 24 * time.Hour).Format(usageTimeLayout)
	case UsageRange30d:
		from = time.Now().UTC().Add(-30 * 24 * time.Hour).Format(usageTimeLayout)
	}
	// The cleared marker cuts too: a run older than the marker is history.
	if cleared > from {
		from = cleared
	}

	where, args := "r.created_at <= ?", []any{now}
	if from != "" {
		where += " AND r.created_at > ?"
		args = append(args, from)
	}

	summary := &UsageSummary{
		Range:      rng,
		From:       from,
		To:         now,
		ByDay:      []UsageDay{},
		ByProvider: []UsageSlice{},
		ByModel:    []UsageSlice{},
		ByMode:     []UsageSlice{},
		ByRole:     []UsageSlice{},
	}

	// One row per underlying model call. Legacy runs without recorded call
	// rows are included once as executor calls so pre-MR-6 usage is preserved;
	// runs that already have model_calls are not double counted. The earlier
	// `where` fragment used alias r; rewrite it for the unified calls alias c.
	callWhere := strings.ReplaceAll(strings.ReplaceAll(where, "r.", "c."), "r ", "c ")
	totalsSQL := fmt.Sprintf(`%s
		SELECT COUNT(*),
		       COALESCE(SUM(c.input_tokens), 0),
		       COALESCE(SUM(c.output_tokens), 0),
		       COALESCE(SUM(c.cache_read_tokens), 0),
		       COALESCE(SUM(c.cost_usd), 0)
		FROM calls c WHERE %s`, usageCallsCTE, callWhere)
	var cost float64
	if err := s.q.DB().QueryRowContext(ctx, totalsSQL, args...).
		Scan(&summary.Totals.Runs, &summary.Totals.InputTokens, &summary.Totals.OutputTokens,
			&summary.Totals.CacheReadTokens, &cost); err != nil {
		return nil, fmt.Errorf("usage totals: %w", err)
	}
	summary.Totals.CostUSD = usageCost(cost)

	daySQL := fmt.Sprintf(`%s
		SELECT substr(c.created_at, 1, 10),
		       COUNT(*),
		       COALESCE(SUM(c.input_tokens), 0),
		       COALESCE(SUM(c.output_tokens), 0),
		       COALESCE(SUM(c.cost_usd), 0)
		FROM calls c WHERE %s GROUP BY substr(c.created_at, 1, 10) ORDER BY 1`, usageCallsCTE, callWhere)
	days, err := s.queryDays(ctx, daySQL, args...)
	if err != nil {
		return nil, err
	}
	summary.ByDay = days

	// by_provider LEFT JOINs so calls without a provider still count (provider
	// rows deleted by ON DELETE SET NULL); by_mode joins sessions.
	sliceSQL := func(join, keyCol, labelCol, groupCol string) string {
		return fmt.Sprintf(`%s
			SELECT %s, %s,
			       COUNT(*),
			       COALESCE(SUM(c.input_tokens), 0),
			       COALESCE(SUM(c.output_tokens), 0),
			       COALESCE(SUM(c.cost_usd), 0)
			FROM calls c %s
			WHERE %s
			GROUP BY %s
			ORDER BY COALESCE(SUM(c.input_tokens), 0) + COALESCE(SUM(c.output_tokens), 0) DESC`,
			usageCallsCTE, keyCol, labelCol, join, callWhere, groupCol)
	}

	providers, err := s.querySlices(ctx, sliceSQL(
		"LEFT JOIN providers p ON p.id = c.provider_id",
		"COALESCE(c.provider_id, '')", "COALESCE(NULLIF(p.name, ''), '')",
		"COALESCE(c.provider_id, ''), COALESCE(NULLIF(p.name, ''), '')",
	), args...)
	if err != nil {
		return nil, err
	}
	for i := range providers {
		if providers[i].Label == "" {
			providers[i].Label = "Unknown provider"
		}
	}
	summary.ByProvider = providers

	models, err := s.querySlices(ctx, sliceSQL("", "c.model_id", "c.model_id", "c.model_id"), args...)
	if err != nil {
		return nil, err
	}
	summary.ByModel = models

	modes, err := s.querySlices(ctx, sliceSQL(
		"JOIN sessions s ON s.id = c.session_id", "s.kind", "s.kind", "s.kind",
	), args...)
	if err != nil {
		return nil, err
	}
	summary.ByMode = modes

	roles, err := s.querySlices(ctx, sliceSQL("", "c.role", "c.role", "c.role"), args...)
	if err != nil {
		return nil, err
	}
	for i := range roles {
		roles[i].Label = usageRoleLabel(roles[i].Key)
	}
	summary.ByRole = roles

	return summary, nil
}

// usageCallsCTE is the unified per-call usage source: every model_calls row
// (completed, failed or aborted, each underlying call exactly once) plus any
// legacy run row that has no recorded model call rows. Fallback calls keep
// their logical role and carry fallback_of_call_id as a relationship.
const usageCallsCTE = `WITH calls AS (
	SELECT mc.id AS id, mc.session_id AS session_id, mc.parent_run_id AS parent_run_id,
	       mc.role AS role, mc.attempt AS attempt, mc.provider_id AS provider_id,
	       mc.model_id AS model_id, mc.status AS status,
	       mc.input_tokens AS input_tokens, mc.output_tokens AS output_tokens,
	       mc.cache_read_tokens AS cache_read_tokens, mc.cost_usd AS cost_usd,
	       mc.created_at AS created_at, mc.fallback_of_call_id AS fallback_of_call_id
	FROM model_calls mc
	UNION ALL
	SELECT 'legacy:' || r.id, r.session_id, r.id, 'executor', 1, r.provider_id,
	       r.model_id,
	       CASE WHEN r.status IN ('failed', 'aborted') THEN r.status ELSE 'completed' END,
	       r.input_tokens, r.output_tokens, r.cache_read_tokens,
	       CASE WHEN r.cost_usd > 0 THEN r.cost_usd ELSE NULL END,
	       r.created_at, NULL
	FROM runs r
	WHERE NOT EXISTS (SELECT 1 FROM model_calls mc WHERE mc.parent_run_id = r.id)
)`

func usageRoleLabel(role string) string {
	switch role {
	case "orchestrator":
		return "Orchestrator"
	case "executor":
		return "Executor"
	case "verifier":
		return "Verifier"
	case "judge":
		return "Judge"
	case "memory":
		return "Memory"
	case "fallback":
		return "Fallback"
	case "":
		return "Unknown role"
	default:
		return role
	}
}

// usageCost maps a summed cost to the nullable JSON field: no priced run in
// the range (sum == 0) reports null, not 0.
func usageCost(sum float64) *float64 {
	if sum <= 0 {
		return nil
	}
	return &sum
}

// queryDays scans a by-day aggregate (day, runs, in, out, cost).
func (s *UsageService) queryDays(ctx context.Context, query string, args ...any) ([]UsageDay, error) {
	rows, err := s.q.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("usage by_day: %w", err)
	}
	defer rows.Close()
	days := []UsageDay{}
	for rows.Next() {
		var day UsageDay
		var cost float64
		if err := rows.Scan(&day.Day, &day.Runs, &day.InputTokens, &day.OutputTokens, &cost); err != nil {
			return nil, fmt.Errorf("scan usage day: %w", err)
		}
		day.CostUSD = usageCost(cost)
		days = append(days, day)
	}
	return days, rows.Err()
}

// querySlices scans a breakdown aggregate (key, label, runs, in, out, cost).
func (s *UsageService) querySlices(ctx context.Context, query string, args ...any) ([]UsageSlice, error) {
	rows, err := s.q.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("usage breakdown: %w", err)
	}
	defer rows.Close()
	slices := []UsageSlice{}
	for rows.Next() {
		var slice UsageSlice
		var cost float64
		if err := rows.Scan(&slice.Key, &slice.Label, &slice.Runs, &slice.InputTokens, &slice.OutputTokens, &cost); err != nil {
			return nil, fmt.Errorf("scan usage slice: %w", err)
		}
		slice.CostUSD = usageCost(cost)
		slices = append(slices, slice)
	}
	return slices, rows.Err()
}
