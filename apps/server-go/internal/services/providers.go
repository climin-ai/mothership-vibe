// Package services holds the business logic behind the API routes: providers,
// workspaces, sessions, git, diff/PR, Force. Handlers stay thin and call these.
package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/agent"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/db"
	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/secrets"
)

// Service-level error kinds; routes map them to the standard envelope.
var (
	ErrValidation         = errors.New("validation")
	ErrConflict           = errors.New("conflict")
	ErrNotFound           = errors.New("not found")
	ErrUnprocessable      = errors.New("unprocessable")
	ErrPayloadTooLarge    = errors.New("payload too large")
	ErrUnsupportedMedia   = errors.New("unsupported media type")
	ErrPolicyBlocked      = errors.New("policy blocked")
	ErrServiceUnavailable = errors.New("service unavailable")
	ErrInternal           = errors.New("internal")
	ErrSecretsUnavailable = errors.New("secrets unavailable")
)

// ServiceError carries a user-facing message and an optional kind.
type ServiceError struct {
	Kind    error
	Message string
	Details map[string]any
}

func (e *ServiceError) Error() string { return e.Message }
func (e *ServiceError) Unwrap() error { return e.Kind }

func validationErr(format string, args ...any) error {
	return &ServiceError{Kind: ErrValidation, Message: fmt.Sprintf(format, args...)}
}

func conflictErr(format string, args ...any) error {
	return &ServiceError{Kind: ErrConflict, Message: fmt.Sprintf(format, args...)}
}

func notFoundErr(format string, args ...any) error {
	return &ServiceError{Kind: ErrNotFound, Message: fmt.Sprintf(format, args...)}
}

func unprocessableErr(format string, args ...any) error {
	return &ServiceError{Kind: ErrUnprocessable, Message: fmt.Sprintf(format, args...)}
}

// serviceErrDetails builds a ServiceError with machine-readable details (the
// PR shipper's recovery payload: stage, branch_name, commit_sha, retryable,
// pr_url, rollback).
func serviceErrDetails(kind error, details map[string]any, format string, args ...any) error {
	return &ServiceError{Kind: kind, Message: fmt.Sprintf(format, args...), Details: details}
}

var slugPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)

// ---------------------------------------------------------------------------
// DTOs (docs/API.md §4)
// ---------------------------------------------------------------------------

// ProviderDTO is the public provider shape. The API key is only ever exposed
// as has_api_key.
type ProviderDTO struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	BaseURL           string `json:"base_url"`
	Protocol          string `json:"protocol"`
	EffectiveProtocol string `json:"effective_protocol"`
	DefaultModel      string `json:"default_model"`
	SupportsVision    bool   `json:"supports_vision"`
	IsDefault         bool   `json:"is_default"`
	HasAPIKey         bool   `json:"has_api_key"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

// ModelOption is one entry of GET /providers/{id}/models.
type ModelOption struct {
	ID                string   `json:"id"`
	Name              string   `json:"name,omitempty"`
	ContextLength     int      `json:"context_length,omitempty"`
	SupportsVision    bool     `json:"supports_vision"`
	PricingTier       string   `json:"pricing_tier,omitempty"`
	SupportedInputs   []string `json:"supported_inputs,omitempty"`
	SupportsReasoning bool     `json:"supports_reasoning,omitempty"`
	ReasoningLevels   []string `json:"reasoning_levels,omitempty"`
	Pricing           any      `json:"pricing"`
}

// ProviderModels is the response of GET /providers/{id}/models.
type ProviderModels struct {
	ProviderID string        `json:"provider_id"`
	Source     string        `json:"source"` // "live" | "fallback"
	FetchedAt  string        `json:"fetched_at"`
	Warning    string        `json:"warning,omitempty"`
	Models     []ModelOption `json:"models"`
}

// CreateProviderInput is the body of POST /providers.
type CreateProviderInput struct {
	Name           string  `json:"name"`
	Slug           string  `json:"slug"`
	BaseURL        string  `json:"base_url"`
	Protocol       string  `json:"protocol"`
	APIKey         *string `json:"api_key"`
	DefaultModel   string  `json:"default_model"`
	SupportsVision bool    `json:"supports_vision"`
	IsDefault      bool    `json:"is_default"`
}

// UpdateProviderInput is the body of PATCH /providers/{id}; nil fields are
// left unchanged. An empty api_key string clears the stored key.
type UpdateProviderInput struct {
	Name           *string `json:"name"`
	BaseURL        *string `json:"base_url"`
	Protocol       *string `json:"protocol"`
	APIKey         *string `json:"api_key"`
	DefaultModel   *string `json:"default_model"`
	SupportsVision *bool   `json:"supports_vision"`
	IsDefault      *bool   `json:"is_default"`
}

// ---------------------------------------------------------------------------
// Static catalog fallback
// ---------------------------------------------------------------------------

// staticCatalog is the offline fallback when the provider cannot be reached
// (or has no key yet). Climin profiles mirror the gateway's routing profiles.
var staticCatalog = map[string][]ModelOption{
	"climin": {
		{ID: "climin/code-fast", Name: "Code Fast", ContextLength: 262144},
		{ID: "climin/code-balanced", Name: "Code Balanced", ContextLength: 1048576},
		{ID: "climin/code-reasoning", Name: "Code Reasoning", ContextLength: 262144},
	},
	"fireworks": {
		{ID: "auto", Name: "Nexus Auto", SupportsVision: true},
	},
	"custom": {},
}

// ---------------------------------------------------------------------------
// ProviderService
// ---------------------------------------------------------------------------

const modelsCacheTTL = 5 * time.Minute

type modelsCacheEntry struct {
	models    []ModelOption
	source    string
	fetchedAt time.Time
	warning   string
}

// ProviderService manages provider configuration and the live /models fetch.
type ProviderService struct {
	q       *db.Queries
	secrets *secrets.Store
	client  *http.Client

	mu             sync.Mutex
	cache          map[string]modelsCacheEntry
	catalogVersion map[string]uint64
	now            func() time.Time

	// onDefaultChange is called with the new default provider ID whenever the
	// default changes through Create/Update/Delete/SetDefault ("" when none is
	// default). main.go wires it to app_settings.default_provider_id so the
	// settings table always mirrors the providers table.
	onDefaultChange func(providerID string)
}

// SetOnDefaultChange registers the callback fired when the default provider
// changes.
func (s *ProviderService) SetOnDefaultChange(fn func(providerID string)) {
	s.onDefaultChange = fn
}

func (s *ProviderService) notifyDefault(providerID string) {
	if s.onDefaultChange != nil {
		s.onDefaultChange(providerID)
	}
}

// SetDefault makes one provider the default (clearing any other) and notifies
// the settings mirror. It returns the updated provider, or a 404 ServiceError
// when the provider does not exist.
func (s *ProviderService) SetDefault(ctx context.Context, id string) (*ProviderDTO, error) {
	dto, err := s.setDefaultQuiet(ctx, id)
	if err != nil {
		return nil, err
	}
	s.notifyDefault(dto.ID)
	return dto, nil
}

// setDefaultQuiet is SetDefault without the onDefaultChange notification (used
// by SettingsService.Patch, which already holds the new value).
func (s *ProviderService) setDefaultQuiet(ctx context.Context, id string) (*ProviderDTO, error) {
	p, err := s.q.GetProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Provider not found")
		}
		return nil, err
	}
	if p.IsDefault {
		dto := toProviderDTO(p)
		return &dto, nil
	}
	tx, err := s.q.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	qtx := s.q.WithTx(tx)
	if err := qtx.ClearDefaultProvider(ctx); err != nil {
		return nil, err
	}
	p.IsDefault = true
	if err := qtx.UpdateProvider(ctx, p); err != nil {
		return nil, mapConstraintErr(err, "Provider name already exists")
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateCache(id)
	dto := toProviderDTO(p)
	return &dto, nil
}

// NewProviderService wires the service. client may be nil (10s default).
func NewProviderService(q *db.Queries, secretStore *secrets.Store, client *http.Client) *ProviderService {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second, CheckRedirect: agent.NoRedirect}
	}
	return &ProviderService{
		q:              q,
		secrets:        secretStore,
		client:         client,
		cache:          make(map[string]modelsCacheEntry),
		catalogVersion: make(map[string]uint64),
		now:            time.Now,
	}
}

func validateProtocol(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return "auto", nil
	}
	switch p {
	case "auto", "openai", "messages":
		return p, nil
	default:
		return "", validationErr("protocol must be auto, openai or messages")
	}
}

func toProviderDTO(p *db.Provider) ProviderDTO {
	protocol := p.Protocol
	if protocol == "" {
		protocol = "auto"
	}
	return ProviderDTO{
		ID:                p.ID,
		Name:              p.Name,
		Slug:              p.Slug,
		BaseURL:           p.BaseURL,
		Protocol:          protocol,
		EffectiveProtocol: agent.ResolveProtocol(protocol, p.BaseURL),
		DefaultModel:      p.DefaultModel,
		SupportsVision:    p.SupportsVision,
		IsDefault:         p.IsDefault,
		HasAPIKey:         p.APIKeyEncrypted != nil && *p.APIKeyEncrypted != "",
		CreatedAt:         p.CreatedAt,
		UpdatedAt:         p.UpdatedAt,
	}
}

func newID(prefix string) string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is unrecoverable; fall back to time-based entropy.
		return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// List returns active providers with cursor pagination.
func (s *ProviderService) List(ctx context.Context, params db.ListParams) ([]ProviderDTO, *string, error) {
	items, next, err := s.q.ListProviders(ctx, params)
	if err != nil {
		if errors.Is(err, db.ErrInvalidCursor) {
			return nil, nil, validationErr("Invalid cursor")
		}
		return nil, nil, err
	}
	out := make([]ProviderDTO, 0, len(items))
	for i := range items {
		out = append(out, toProviderDTO(&items[i]))
	}
	return out, next, nil
}

// Get returns one active provider.
func (s *ProviderService) Get(ctx context.Context, id string) (*ProviderDTO, error) {
	p, err := s.q.GetProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Provider not found")
		}
		return nil, err
	}
	dto := toProviderDTO(p)
	return &dto, nil
}

func validateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", validationErr("base_url is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", validationErr("base_url must be an http(s) URL")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func deriveSlug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '_' || r == '-':
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "provider"
	}
	return slug
}

// Create validates and stores a new provider. With IsDefault it clears the
// previous default in the same transaction.
func (s *ProviderService) Create(ctx context.Context, in CreateProviderInput) (*ProviderDTO, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		return nil, validationErr("name is required and must be at most 80 characters")
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		slug = deriveSlug(name)
	}
	if len(slug) > 80 || !slugPattern.MatchString(slug) {
		return nil, validationErr("slug must match ^[a-z0-9_-]+$")
	}
	baseURL, err := validateBaseURL(in.BaseURL)
	if err != nil {
		return nil, err
	}
	protocol, err := validateProtocol(in.Protocol)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(in.DefaultModel)
	if model == "" {
		return nil, validationErr("default_model is required")
	}

	var enc *string
	if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		if !s.secrets.Available() {
			return nil, &ServiceError{Kind: ErrSecretsUnavailable, Message: "Keyring unavailable — API keys cannot be saved"}
		}
		cipher, encErr := s.secrets.Encrypt(strings.TrimSpace(*in.APIKey))
		if encErr != nil {
			return nil, encErr
		}
		enc = &cipher
	}

	p := &db.Provider{
		ID:              newID("prov"),
		Name:            name,
		Slug:            slug,
		BaseURL:         baseURL,
		Protocol:        protocol,
		APIKeyEncrypted: enc,
		DefaultModel:    model,
		SupportsVision:  in.SupportsVision,
		IsDefault:       in.IsDefault,
	}

	if in.IsDefault {
		tx, err := s.q.DB().BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		qtx := s.q.WithTx(tx)
		if err := qtx.ClearDefaultProvider(ctx); err != nil {
			return nil, err
		}
		if err := qtx.CreateProvider(ctx, p); err != nil {
			return nil, mapConstraintErr(err, "Provider name or slug already exists")
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	} else {
		if err := s.q.CreateProvider(ctx, p); err != nil {
			return nil, mapConstraintErr(err, "Provider name or slug already exists")
		}
	}

	s.invalidateCache(p.ID)
	dto := toProviderDTO(p)
	if in.IsDefault {
		s.notifyDefault(p.ID)
	}
	return &dto, nil
}

// Update applies a partial update.
func (s *ProviderService) Update(ctx context.Context, id string, in UpdateProviderInput) (*ProviderDTO, error) {
	p, err := s.q.GetProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Provider not found")
		}
		return nil, err
	}

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 80 {
			return nil, validationErr("name is required and must be at most 80 characters")
		}
		p.Name = name
	}
	if in.BaseURL != nil {
		baseURL, verr := validateBaseURL(*in.BaseURL)
		if verr != nil {
			return nil, verr
		}
		p.BaseURL = baseURL
	}
	if in.Protocol != nil {
		protocol, verr := validateProtocol(*in.Protocol)
		if verr != nil {
			return nil, verr
		}
		p.Protocol = protocol
	}
	if in.DefaultModel != nil {
		model := strings.TrimSpace(*in.DefaultModel)
		if model == "" {
			return nil, validationErr("default_model must not be empty")
		}
		p.DefaultModel = model
	}
	if in.SupportsVision != nil {
		p.SupportsVision = *in.SupportsVision
	}
	if in.APIKey != nil {
		key := strings.TrimSpace(*in.APIKey)
		if key == "" {
			p.APIKeyEncrypted = nil
		} else {
			if !s.secrets.Available() {
				return nil, &ServiceError{Kind: ErrSecretsUnavailable, Message: "Keyring unavailable — API keys cannot be saved"}
			}
			cipher, encErr := s.secrets.Encrypt(key)
			if encErr != nil {
				return nil, encErr
			}
			p.APIKeyEncrypted = &cipher
		}
	}

	wasDefault := p.IsDefault
	setDefault := in.IsDefault != nil && *in.IsDefault
	if in.IsDefault != nil && !*in.IsDefault {
		p.IsDefault = false
	}

	if setDefault && !p.IsDefault {
		tx, err := s.q.DB().BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer func() { _ = tx.Rollback() }()
		qtx := s.q.WithTx(tx)
		if err := qtx.ClearDefaultProvider(ctx); err != nil {
			return nil, err
		}
		p.IsDefault = true
		if err := qtx.UpdateProvider(ctx, p); err != nil {
			return nil, mapConstraintErr(err, "Provider name already exists")
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	} else {
		if err := s.q.UpdateProvider(ctx, p); err != nil {
			return nil, mapConstraintErr(err, "Provider name already exists")
		}
	}

	s.invalidateCache(id)
	dto := toProviderDTO(p)
	if setDefault && !wasDefault {
		s.notifyDefault(p.ID)
	} else if in.IsDefault != nil && !*in.IsDefault && wasDefault {
		s.notifyDefault("")
	}
	return &dto, nil
}

// Delete soft-deletes a provider and returns the deletion timestamp. Deleting
// the default provider promotes the first remaining provider (by name) so a
// default always exists while any provider is configured.
func (s *ProviderService) Delete(ctx context.Context, id string) (string, error) {
	p, err := s.q.GetProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", notFoundErr("Provider not found")
		}
		return "", err
	}
	deletedAt, err := s.q.SoftDeleteProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", notFoundErr("Provider not found")
		}
		return "", err
	}
	s.invalidateCache(id)
	if p.IsDefault {
		nextID := ""
		if items, _, lerr := s.q.ListProviders(ctx, db.ListParams{Limit: 1}); lerr == nil && len(items) > 0 {
			if _, serr := s.setDefaultQuiet(ctx, items[0].ID); serr == nil {
				nextID = items[0].ID
			}
		}
		s.notifyDefault(nextID)
	}
	return deletedAt, nil
}

// Models returns the provider's models: live fetch with a 5-minute cache and
// the static catalog as fallback (docs/API.md §4.6).
func (s *ProviderService) Models(ctx context.Context, id string, refresh bool) (*ProviderModels, error) {
	// A key change or newer refresh must win over any older HTTP response.
	s.mu.Lock()
	if refresh {
		s.catalogVersion[id]++
		delete(s.cache, id)
	}
	version := s.catalogVersion[id]
	s.mu.Unlock()
	p, err := s.q.GetProvider(ctx, id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, notFoundErr("Provider not found")
		}
		return nil, err
	}

	if !refresh {
		s.mu.Lock()
		entry, ok := s.cache[p.ID]
		s.mu.Unlock()
		if ok && s.now().Sub(entry.fetchedAt) < modelsCacheTTL {
			return &ProviderModels{
				ProviderID: p.ID,
				Source:     entry.source,
				FetchedAt:  entry.fetchedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
				Warning:    entry.warning,
				Models:     entry.models,
			}, nil
		}
	}

	fetchedAt := s.now().UTC()
	result := &ProviderModels{
		ProviderID: p.ID,
		FetchedAt:  fetchedAt.Format("2006-01-02T15:04:05.000Z"),
	}

	if p.APIKeyEncrypted == nil || *p.APIKeyEncrypted == "" {
		result.Source = "fallback"
		result.Warning = "Add an API key to load models live."
		result.Models = catalogFor(p.Slug)
		s.storeCache(p.ID, version, result)
		return result, nil
	}

	apiKey, err := s.secrets.Decrypt(*p.APIKeyEncrypted)
	if err != nil {
		result.Source = "fallback"
		result.Warning = "Stored API key could not be decrypted; using the built-in catalog."
		result.Models = catalogFor(p.Slug)
		s.storeCache(p.ID, version, result)
		return result, nil
	}

	models, liveErr := s.fetchLiveModelsWithProtocol(ctx, p.BaseURL, p.Protocol, apiKey)
	if liveErr != nil {
		result.Source = "fallback"
		result.Warning = fmt.Sprintf("Live model list unavailable (%s); using the built-in catalog.", liveErr.Error())
		result.Models = catalogFor(p.Slug)
		s.storeCache(p.ID, version, result)
		return result, nil
	}

	result.Source = "live"
	result.Models = models
	s.storeCache(p.ID, version, result)
	return result, nil
}

func (s *ProviderService) storeCache(providerID string, version uint64, result *ProviderModels) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catalogVersion[providerID] != version {
		return
	}
	s.cache[providerID] = modelsCacheEntry{
		models:    result.Models,
		source:    result.Source,
		fetchedAt: s.now().UTC(),
		warning:   result.Warning,
	}
}

func (s *ProviderService) invalidateCache(providerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalogVersion[providerID]++
	delete(s.cache, providerID)
}

func catalogFor(slug string) []ModelOption {
	if models, ok := staticCatalog[slug]; ok {
		out := make([]ModelOption, len(models))
		copy(out, models)
		return out
	}
	return []ModelOption{}
}

// fetchLiveModels calls GET {base_url}/models with auto-detected protocol.
func (s *ProviderService) fetchLiveModels(ctx context.Context, baseURL, apiKey string) ([]ModelOption, error) {
	return s.fetchLiveModelsWithProtocol(ctx, baseURL, "auto", apiKey)
}

// fetchLiveModelsWithProtocol calls GET {base_url}/models using either
// Bearer auth (openai) or x-api-key + anthropic-version (messages).
func (s *ProviderService) fetchLiveModelsWithProtocol(ctx context.Context, baseURL, protocol, apiKey string) ([]ModelOption, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	nativeMessages := agent.ResolveProtocol(protocol, trimmed) == "messages"
	modelsURL := trimmed + "/models"
	if nativeMessages {
		if strings.HasSuffix(strings.ToLower(trimmed), "/messages") {
			trimmed = trimmed[:len(trimmed)-len("/messages")]
		}
		if strings.HasSuffix(strings.ToLower(trimmed), "/v1") {
			modelsURL = trimmed + "/models"
		} else {
			modelsURL = trimmed + "/v1/models"
		}
	}
	// Follow opaque cursors on the original endpoint only. Never forward credentials to a supplied next URL.
	endpoint, err := url.Parse(modelsURL)
	if err != nil {
		return nil, fmt.Errorf("invalid model endpoint")
	}
	// Always enforce the shared no-redirect policy, even when the injected
	// client (or a test server client) has its own CheckRedirect.
	client := *s.client
	client.CheckRedirect = agent.NoRedirect
	seen := map[string]bool{}
	out := make([]ModelOption, 0)
	for page := 0; page < 100; page++ {
		parsed, err := fetchCatalogPage(ctx, &client, endpoint.String(), nativeMessages, apiKey)
		if err != nil {
			return nil, err
		}
		if parsed.Data == nil {
			return nil, fmt.Errorf("missing model list")
		}
		for _, entry := range parsed.Data {
			model := normalizeModel(entry)
			if model.ID != "" && !seen[model.ID] {
				seen[model.ID] = true
				out = append(out, model)
			}
		}
		query := endpoint.Query()
		switch {
		case parsed.HasMore && parsed.LastID != "":
			query.Set("after_id", parsed.LastID)
		case parsed.NextPageToken != "":
			query.Set("pageToken", parsed.NextPageToken)
		case parsed.HasMore:
			return nil, fmt.Errorf("missing model cursor")
		default:
			return out, nil
		}
		if endpoint.RawQuery == query.Encode() {
			return nil, fmt.Errorf("repeated model cursor")
		}
		endpoint.RawQuery = query.Encode()
	}
	return nil, fmt.Errorf("too many model pages")
}

func fetchCatalogPage(ctx context.Context, client *http.Client, modelsURL string, nativeMessages bool, apiKey string) (*liveModelsResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return nil, err
	}
	if nativeMessages {
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", agent.DefaultMessagesVersion)
	} else {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, agent.NormalizeProviderError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		return nil, fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	parsed, err := decodeModels(body)
	if err != nil {
		return nil, fmt.Errorf("invalid model list JSON")
	}
	return &parsed, nil
}

// mapConstraintErr converts SQLite UNIQUE/CHECK errors into a conflict.
func mapConstraintErr(err error, message string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, db.ErrNotFound) {
		return notFoundErr("Provider not found")
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unique") || strings.Contains(msg, "constraint") {
		return conflictErr("%s", message)
	}
	return err
}
