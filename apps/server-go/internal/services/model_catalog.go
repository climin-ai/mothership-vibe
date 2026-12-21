package services

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

type catalogFields = map[string]any

func object(v any) catalogFields { m, _ := v.(catalogFields); return m }

func stringField(m catalogFields, names ...string) string {
	for _, name := range names {
		if s, ok := m[name].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func numeric(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, n >= 0 && !math.IsInf(n, 0)
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil && f >= 0 && !math.IsInf(f, 0)
	}
	return 0, false
}

func priceTier(m catalogFields, id string) string {
	if t := stringField(m, "pricing_tier"); t == "paid" || t == "free" {
		return t
	}
	if f, ok := m["is_free"].(bool); ok {
		if f {
			return "free"
		}
		return "paid"
	}
	p := object(m["pricing"])
	for _, extra := range []string{"request", "image", "audio", "input_audio", "web_search", "internal_reasoning"} {
		if n, ok := numeric(p[extra]); ok && n > 0 {
			return "paid"
		}
	}
	for _, keys := range [][2]string{{"prompt", "completion"}, {"input", "output"}, {"input_cost_per_token", "output_cost_per_token"}} {
		for _, fields := range []catalogFields{p, m} {
			a, x := numeric(fields[keys[0]])
			b, y := numeric(fields[keys[1]])
			if x && a > 0 || y && b > 0 {
				return "paid"
			}
			if x && y {
				return "free"
			}
		}
	}
	if strings.HasSuffix(strings.ToLower(id), ":free") {
		return "free"
	}
	return "unknown"
}

func fieldSet(values ...any) map[string]bool {
	set := map[string]bool{}
	for _, v := range values {
		list, _ := v.([]any)
		for _, item := range list {
			if s, ok := item.(string); ok {
				set[strings.ToLower(s)] = true
			}
		}
	}
	return set
}

func advertised(v any) bool {
	return v == true || object(v)["supported"] == true
}

// Some routers publish metadata per upstream instead of per model.
// Use the smallest live window and never call a mixed-price route free.
func routingMetadata(m catalogFields) (int, string) {
	routes, _ := m["providers"].([]any)
	limit := 0
	tier := ""
	for _, entry := range routes {
		route := object(entry)
		if status := stringField(route, "status"); status != "" && status != "live" {
			continue
		}
		if n, ok := numeric(route["context_length"]); ok && n > 0 && n <= math.MaxInt32 && (limit == 0 || int(n) < limit) {
			limit = int(n)
		}
		next := priceTier(route, "")
		if tier == "" {
			tier = next
		} else if tier != next {
			tier = "unknown"
		}
	}
	return limit, tier
}

func normalizeModel(m catalogFields) ModelOption {
	id := stringField(m, "id", "model_id")
	result := ModelOption{ID: id, Name: stringField(m, "name", "display_name", "label"), PricingTier: priceTier(m, id)}
	for _, field := range []string{"context_length", "context_limit", "context_window", "max_context_length", "max_input_tokens", "inputTokenLimit", "max_model_len"} {
		if n, ok := numeric(m[field]); ok && n > 0 && n <= math.MaxInt32 && math.Trunc(n) == n {
			result.ContextLength = int(n)
			break
		}
	}
	if result.ContextLength == 0 {
		if n, ok := numeric(object(m["limits"])["max_context_length"]); ok && n <= math.MaxInt32 {
			result.ContextLength = int(n)
		}
	}
	if routes, tier := routingMetadata(m); tier != "" {
		if result.ContextLength == 0 {
			result.ContextLength = routes
		}
		if result.PricingTier == "unknown" {
			result.PricingTier = tier
		}
	}
	tags := fieldSet(m["tags"])
	caps := object(m["capabilities"])
	inputs := fieldSet(m["supported_inputs"], m["input_modalities"], m["input_types"], object(m["architecture"])["input_modalities"], object(m["modalities"])["input"], m["modalities"])
	params := fieldSet(m["supported_parameters"])
	result.SupportsVision = inputs["image"] || inputs["vision"] || advertised(m["supports_vision"]) || advertised(caps["vision"]) || advertised(caps["image_input"])
	inputs["image"] = result.SupportsVision
	inputs["audio"] = inputs["audio"] || advertised(m["supports_audio"]) || advertised(m["supports_audio_input"]) || advertised(caps["audio_input"])
	inputs["tools"] = inputs["tools"] || tags["tool-use"] || params["tools"] || advertised(caps["function_calling"])
	for _, input := range []string{"text", "image", "audio", "tools"} {
		if inputs[input] {
			result.SupportedInputs = append(result.SupportedInputs, input)
		}
	}
	effort := object(caps["effort"])
	levels := fieldSet(m["reasoning_levels"], m["reasoning_efforts"], m["supported_reasoning_efforts"], object(m["reasoning"])["levels"], object(m["reasoning"])["supported_efforts"], effort["levels"])
	for _, level := range []string{"minimal", "low", "medium", "high", "max"} {
		if levels[level] || advertised(effort[level]) {
			result.ReasoningLevels = append(result.ReasoningLevels, level)
		}
	}
	result.SupportsReasoning = len(result.ReasoningLevels) > 0 || tags["reasoning"] || params["reasoning"] || params["reasoning_effort"] || advertised(m["supports_reasoning"]) || advertised(m["reasoning"]) || advertised(caps["thinking"]) || advertised(caps["reasoning"])
	return result
}

type liveModelsResponse struct {
	Data          []catalogFields `json:"data"`
	Models        []catalogFields `json:"models"`
	HasMore       bool            `json:"has_more"`
	LastID        string          `json:"last_id"`
	NextPageToken string          `json:"nextPageToken"`
}

func decodeModels(body []byte) (liveModelsResponse, error) {
	var page liveModelsResponse
	if err := json.Unmarshal(body, &page); err != nil {
		return page, err
	}
	if page.Data == nil {
		page.Data = page.Models
	}
	return page, nil
}
