package services

import (
	"context"
	"encoding/json"
	"fmt"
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

// UsageSlice is one breakdown row (provider, model or session kind).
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
}

// UsageService aggregates token usage over the runs table. It stores no
// prompt or response text — every query reads only counts and token columns.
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
	}

	totalsSQL := fmt.Sprintf(`
		SELECT COUNT(*),
		       COALESCE(SUM(r.input_tokens), 0),
		       COALESCE(SUM(r.output_tokens), 0),
		       COALESCE(SUM(r.cache_read_tokens), 0),
		       COALESCE(SUM(r.cost_usd), 0)
		FROM runs r WHERE %s`, where)
	var cost float64
	if err := s.q.DB().QueryRowContext(ctx, totalsSQL, args...).
		Scan(&summary.Totals.Runs, &summary.Totals.InputTokens, &summary.Totals.OutputTokens,
			&summary.Totals.CacheReadTokens, &cost); err != nil {
		return nil, fmt.Errorf("usage totals: %w", err)
	}
	summary.Totals.CostUSD = usageCost(cost)

	daySQL := fmt.Sprintf(`
		SELECT substr(r.created_at, 1, 10),
		       COUNT(*),
		       COALESCE(SUM(r.input_tokens), 0),
		       COALESCE(SUM(r.output_tokens), 0),
		       COALESCE(SUM(r.cost_usd), 0)
		FROM runs r WHERE %s GROUP BY substr(r.created_at, 1, 10) ORDER BY 1`, where)
	days, err := s.queryDays(ctx, daySQL, args...)
	if err != nil {
		return nil, err
	}
	summary.ByDay = days

	// by_provider LEFT JOINs so runs without a provider still count (the rows
	// the ON DELETE SET NULL migration left behind); by_mode joins sessions.
	sliceSQL := func(join, keyCol, labelCol, groupCol string) string {
		return fmt.Sprintf(`
			SELECT %s, %s,
			       COUNT(*),
			       COALESCE(SUM(r.input_tokens), 0),
			       COALESCE(SUM(r.output_tokens), 0),
			       COALESCE(SUM(r.cost_usd), 0)
			FROM runs r %s
			WHERE %s
			GROUP BY %s
			ORDER BY COALESCE(SUM(r.input_tokens), 0) + COALESCE(SUM(r.output_tokens), 0) DESC`,
			keyCol, labelCol, join, where, groupCol)
	}

	providers, err := s.querySlices(ctx, sliceSQL(
		"LEFT JOIN providers p ON p.id = r.provider_id",
		"COALESCE(r.provider_id, '')", "COALESCE(NULLIF(p.name, ''), '')",
		"COALESCE(r.provider_id, ''), COALESCE(NULLIF(p.name, ''), '')",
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

	models, err := s.querySlices(ctx, sliceSQL("", "r.model_id", "r.model_id", "r.model_id"), args...)
	if err != nil {
		return nil, err
	}
	summary.ByModel = models

	modes, err := s.querySlices(ctx, sliceSQL(
		"JOIN sessions s ON s.id = r.session_id", "s.kind", "s.kind", "s.kind",
	), args...)
	if err != nil {
		return nil, err
	}
	summary.ByMode = modes

	return summary, nil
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
