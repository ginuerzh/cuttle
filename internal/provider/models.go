package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ginuerzh/cuttle/internal/effort"
)

// modelsTimeout bounds model-list requests so a stalled provider cannot hold
// the admin catalog endpoint open indefinitely.
const modelsTimeout = 30 * time.Second

// Models fetches the model catalog from the adapter's primary listing
// endpoint. Generic providers list every configured API; the vendor adapters
// prefer chat and otherwise use the first configured API. A failed endpoint
// does not discard models returned by another one. Adapters that force a
// specific listing API (today: gemini) fail loudly instead, when none of the
// hinted APIs is configured.
func (p *baseProvider) Models(ctx context.Context) ([]Model, error) {
	if err := p.catalogHintConflict(); err != nil {
		return nil, err
	}
	apis := p.listAPIs()
	if len(apis) == 0 {
		return nil, fmt.Errorf("provider %q: no API base URL configured", p.cfg.Name)
	}

	var (
		models     = make([]Model, 0)
		byID       = make(map[string]int)
		errs       []error
		fetched    int
		configured = p.configuredAPIs()
	)
	for _, api := range apis {
		base, ok := p.BaseURL(api)
		if !ok {
			continue
		}
		items, err := p.fetchModels(ctx, api, base)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", api, err))
			continue
		}
		fetched++

		for _, item := range items {
			if item.EndpointsKnown && len(item.APIs) == 0 {
				// The catalog explicitly lists endpoints, but none of them is a
				// text API the gateway can serve (for example an image-only model).
				continue
			}
			m := Model{
				ID:            item.ID,
				Name:          item.Name,
				Context:       item.Context,
				Input:         item.Input,
				Output:        item.Output,
				Inputs:        item.Inputs,
				Outputs:       item.Outputs,
				Efforts:       item.Efforts,
				Price:         item.Price,
				ResponsesOnly: item.ResponsesOnly,
			}
			if len(item.APIs) > 0 {
				m.APIs = item.APIs
			} else if item.EndpointsKnown {
				// The catalog declared its wire APIs and none of them is text
				// (embeddings, image generation, ...). Do not invent the
				// listing API for a model that cannot serve text.
				m.APIs = nil
			} else if classified := p.adapter.classify(item.ID); len(classified) > 0 {
				m.APIs = classified
			} else {
				m.APIs = []API{api}
			}
			m.APIs = intersectAPIs(normalizeAPIs(m.APIs), configured)

			if i, ok := byID[m.ID]; ok {
				models[i].APIs = mergeAPIs(models[i].APIs, m.APIs)
				mergeModelMetadata(&models[i], m)
				continue
			}
			byID[m.ID] = len(models)
			models = append(models, m)
		}
	}

	if fetched == 0 {
		if len(errs) == 0 {
			return nil, fmt.Errorf("provider %q: no models endpoint available", p.cfg.Name)
		}
		return nil, fmt.Errorf("provider %q: list models: %w", p.cfg.Name, errors.Join(errs...))
	}
	return models, nil
}

func (p *baseProvider) listAPIs() []API {
	if h, ok := p.adapter.(catalogAPIsHint); ok {
		if hint := h.catalogAPIs(); len(hint) > 0 {
			if out := p.hintIntersection(hint); len(out) > 0 {
				return out
			}
			// Models() reports catalogHintConflict's error; never fall back
			// to the compatible catalog here.
			return nil
		}
	}
	if !p.adapter.listAll() {
		if _, ok := p.BaseURL(Chat); ok {
			return []API{Chat}
		}
		apis := p.configuredAPIs()
		if len(apis) > 0 {
			return apis[:1]
		}
		return nil
	}
	return p.configuredAPIs()
}

// hintIntersection returns the configured APIs that appear in hint, in
// canonical configured order.
func (p *baseProvider) hintIntersection(hint []API) []API {
	var out []API
	for _, api := range p.configuredAPIs() {
		for _, want := range hint {
			if api == want {
				out = append(out, api)
			}
		}
	}
	return out
}

// catalogHintConflict reports the error for an adapter whose non-empty
// catalog hint intersects no configured API: the catalog is read from the
// hinted endpoint only, never by falling back to the slim compatible list.
// The message names this codebase's only hint implementer (gemini); if a
// future adapter implements the hint, parameterize the message by hinted
// API.
func (p *baseProvider) catalogHintConflict() error {
	h, ok := p.adapter.(catalogAPIsHint)
	if !ok {
		return nil
	}
	if hint := h.catalogAPIs(); len(hint) > 0 && len(p.hintIntersection(hint)) == 0 {
		return fmt.Errorf("provider %q: gemini (native) API base URL not configured; the catalog is read from the native endpoint only", p.cfg.Name)
	}
	return nil
}

func (p *baseProvider) configuredAPIs() []API {
	out := make([]API, 0, len(apiOrder))
	for _, api := range apiOrder {
		if _, ok := p.BaseURL(api); ok {
			out = append(out, api)
		}
	}
	return out
}

type modelItem struct {
	ID             string
	Name           string
	Context        int
	Input          int
	Output         int
	Inputs         []string
	Outputs        []string
	Efforts        []string
	Price          *Price
	APIs           []API
	EndpointsKnown bool
	ResponsesOnly  bool
}

// catalogGet issues a catalog GET request at rawURL with the provider's
// auth applied (catalog keyless note honored) and returns the response for
// the caller to consume and close. A non-2xx status drains and closes the
// body and returns an error carrying the status.
func (p *baseProvider) catalogGet(ctx context.Context, rawURL string, api API) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	key, _ := p.cfg.FirstEnabledKey()
	if p.CatalogKeyless() {
		key = ""
	}
	applyAuth(req, p.Auth(api), key)
	ApplyAnthropicVersion(req, api)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<20))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("unexpected status %s", resp.Status)
	}
	return resp, nil
}

func (p *baseProvider) fetchModels(ctx context.Context, api API, base string) ([]modelItem, error) {
	if api == Gemini {
		return p.fetchGeminiModels(ctx, base)
	}
	resp, err := p.catalogGet(ctx, ModelsURL(base, api), api)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	return decodeModels(io.LimitReader(resp.Body, 8<<20), api)
}

// geminiMaxCatalogPages bounds the native Gemini catalog loop so a
// misbehaving upstream cannot page forever. Exceeding the bound fails the
// whole listing, like any other page error.
const geminiMaxCatalogPages = 100

// fetchGeminiModels lists the native Gemini catalog page by page. Any page
// error, including a rejected status or exceeding the page bound, fails the
// whole listing: a partial catalog is never returned as if it were complete.
func (p *baseProvider) fetchGeminiModels(ctx context.Context, base string) ([]modelItem, error) {
	// Overall deadline for the whole pagination loop so a slow upstream
	// cannot hold the catalog endpoint open indefinitely.
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	items := make([]modelItem, 0)
	pageToken := ""
	for page := 0; ; page++ {
		if page >= geminiMaxCatalogPages {
			return nil, fmt.Errorf("gemini: catalog listing exceeded %d pages", geminiMaxCatalogPages)
		}
		u, err := url.Parse(ModelsURL(base, Gemini))
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("pageSize", "1000")
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		u.RawQuery = q.Encode()
		resp, err := p.catalogGet(ctx, u.String(), Gemini)
		if err != nil {
			return nil, err
		}
		pageItems, next, err := decodeGeminiPage(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		items = append(items, pageItems...)
		if next == "" {
			return items, nil
		}
		pageToken = next
	}
}

// ModelsURL returns the model-list URL for api at base. Anthropic bases are
// rooted at /v1 unless they already include it, so a base such as
// https://host/v1 does not produce a duplicated /v1/v1/models path.
func ModelsURL(base string, api API) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if api == Anthropic && !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	return base + "/models"
}

// openAIModelJSON is one entry in an OpenAI-compatible model list. Optional
// metadata is kept raw so a malformed metadata block cannot fail the whole
// catalog.
type openAIModelJSON struct {
	ID               string                      `json:"id"`
	Name             string                      `json:"name"`
	DisplayName      string                      `json:"display_name"`
	ContextLength    int                         `json:"context_length"`
	ContextWindow    int                         `json:"context_window"`
	MaxOutputTokens  int                         `json:"max_output_tokens"`
	InputModalities  []string                    `json:"input_modalities"`
	OutputModalities []string                    `json:"output_modalities"`
	Modalities       json.RawMessage             `json:"modalities"`
	Limit            json.RawMessage             `json:"limit"`
	Cost             json.RawMessage             `json:"cost"`
	Effort           json.RawMessage             `json:"effort"`
	Capabilities     openAIModelCapabilitiesJSON `json:"capabilities"`
	Architecture     openAIArchitectureJSON      `json:"architecture"`
	Pricing          openAIPricingJSON           `json:"pricing"`
	TopProvider      openAITopProviderJSON       `json:"top_provider"`
	Endpoints        []string                    `json:"endpoints"`
	// API and RecommendedAPI are the OpenCode catalogs' per-model wire API
	// declaration. Only the key set of API is used: it is the only catalog
	// signal that distinguishes a natively chat-served model from one shimmed
	// to the Responses API.
	API            openAIModelAPIKeys `json:"api"`
	RecommendedAPI string             `json:"recommended_api"`
}

// openAIModelAPIKeys is the OpenCode catalog's per-model wire API map. Any shape
// other than a JSON object leaves it empty, so a malformed block cannot fail the
// whole catalog.
type openAIModelAPIKeys map[string]json.RawMessage

func (k *openAIModelAPIKeys) UnmarshalJSON(data []byte) error {
	*k = nil
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil
	}
	*k = m
	return nil
}

type openAIArchitectureJSON struct {
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
}

type openAIPricingJSON struct {
	Prompt     lenientPrice `json:"prompt"`
	Completion lenientPrice `json:"completion"`
}

type openAITopProviderJSON struct {
	ContextLength       int `json:"context_length"`
	MaxCompletionTokens int `json:"max_completion_tokens"`
}

type openAIModelCapabilitiesJSON struct {
	Reasoning struct {
		Effort []string `json:"effort"`
	} `json:"reasoning"`
}

// UnmarshalJSON keeps malformed optional capabilities metadata from failing the
// whole catalog.
func (c *openAIModelCapabilitiesJSON) UnmarshalJSON(data []byte) error {
	*c = openAIModelCapabilitiesJSON{}
	var capabilities struct {
		Reasoning json.RawMessage `json:"reasoning"`
	}
	if err := json.Unmarshal(data, &capabilities); err != nil {
		return nil
	}
	var reasoning struct {
		Effort []string `json:"effort"`
	}
	if err := json.Unmarshal(capabilities.Reasoning, &reasoning); err != nil {
		return nil
	}
	c.Reasoning.Effort = reasoning.Effort
	return nil
}

type openAIModalitiesJSON struct {
	Input  []string `json:"input"`
	Output []string `json:"output"`
}

type openAILimitJSON struct {
	Context int `json:"context"`
	Input   int `json:"input"`
	Output  int `json:"output"`
}

type openAICostJSON struct {
	Text openAICostTextJSON `json:"text"`
}

type openAICostTextJSON struct {
	Input  openAICostItemJSON `json:"input"`
	Output openAICostItemJSON `json:"output"`
}

type openAICostItemJSON struct {
	Price lenientPrice `json:"price"`
}

// lenientPrice accepts a JSON number or numeric string. Any other value is
// ignored and leaves Valid false, so a bad price never fails a catalog.
type lenientPrice struct {
	Value float64
	Valid bool
}

func (p *lenientPrice) UnmarshalJSON(data []byte) error {
	p.Value, p.Valid = 0, false
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return nil
	}
	if v, ok := parsePrice(raw); ok {
		p.Value, p.Valid = v, true
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return nil
	}
	if v, ok := parsePrice(s); ok {
		p.Value, p.Valid = v, true
	}
	return nil
}

// parsePrice rejects non-finite values because they cannot be marshaled back
// into the admin response.
func parsePrice(raw string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// toItem converts one list entry into the catalog's internal model item.
// Malformed optional metadata is ignored rather than reported.
func (m openAIModelJSON) toItem() modelItem {
	item := modelItem{ID: strings.TrimSpace(m.ID)}
	item.Name = m.Name
	if item.Name == "" {
		item.Name = m.DisplayName
	}
	if item.Name == "" {
		item.Name = item.ID
	}
	if len(m.Capabilities.Reasoning.Effort) > 0 {
		item.Efforts = effort.Normalize(m.Capabilities.Reasoning.Effort)
	} else {
		item.Efforts = parseEfforts(m.Effort)
	}

	var modalities openAIModalitiesJSON
	if len(m.Modalities) > 0 {
		_ = json.Unmarshal(m.Modalities, &modalities)
	}
	item.Inputs = normalizeModalities(modalities.Input)
	item.Outputs = normalizeModalities(modalities.Output)
	if len(item.Inputs) == 0 {
		item.Inputs = normalizeModalities(m.Architecture.InputModalities)
	}
	if len(item.Outputs) == 0 {
		item.Outputs = normalizeModalities(m.Architecture.OutputModalities)
	}
	if len(item.Inputs) == 0 {
		item.Inputs = normalizeModalities(m.InputModalities)
	}
	if len(item.Outputs) == 0 {
		item.Outputs = normalizeModalities(m.OutputModalities)
	}

	var limit openAILimitJSON
	if len(m.Limit) > 0 {
		_ = json.Unmarshal(m.Limit, &limit)
	}
	item.Context, item.Input, item.Output = limit.Context, limit.Input, limit.Output
	// Vendor-specific top-level metadata: commandcode uses context_length,
	// DeepSeek uses context_window plus max_output_tokens.
	if item.Context <= 0 && m.ContextWindow > 0 {
		item.Context = m.ContextWindow
	}
	if item.Context <= 0 && m.ContextLength > 0 {
		item.Context = m.ContextLength
	}
	if item.Context <= 0 && m.TopProvider.ContextLength > 0 {
		item.Context = m.TopProvider.ContextLength
	}
	if item.Output <= 0 && m.MaxOutputTokens > 0 {
		item.Output = m.MaxOutputTokens
	}
	if item.Output <= 0 && m.TopProvider.MaxCompletionTokens > 0 {
		item.Output = m.TopProvider.MaxCompletionTokens
	}

	var cost openAICostJSON
	if len(m.Cost) > 0 {
		_ = json.Unmarshal(m.Cost, &cost)
	}
	in, out := cost.Text.Input.Price, cost.Text.Output.Price
	// A single reported zero side is treated as unreported: it cannot be
	// distinguished from a missing side. Both sides reported means a real
	// price, including the free 0/0 case; a lone non-zero side is real too.
	if (in.Valid && out.Valid) || (in.Valid && in.Value != 0) || (out.Valid && out.Value != 0) {
		item.Price = &Price{Input: in.Value, Output: out.Value}
	}
	if item.Price == nil {
		prompt, completion := m.Pricing.Prompt, m.Pricing.Completion
		if (prompt.Valid && completion.Valid) || (prompt.Valid && prompt.Value != 0) || (completion.Valid && completion.Value != 0) {
			item.Price = &Price{
				Input:  prompt.Value * 1_000_000,
				Output: completion.Value * 1_000_000,
			}
		}
	}
	// OpenRouter uses negative values as "variable/unreported" sentinels for
	// router models. Never expose them as a numeric price.
	if item.Price != nil && (item.Price.Input < 0 || item.Price.Output < 0) {
		item.Price = nil
	}

	for _, endpoint := range m.Endpoints {
		if api, ok := apiFromEndpoint(endpoint); ok {
			item.APIs = append(item.APIs, api)
		}
	}
	// OpenCode's catalogs declare the wire APIs in the per-model api object
	// instead of an endpoints array.
	if len(m.API) > 0 {
		for _, key := range sortedResponseAPIKeys(m.API) {
			if api, ok := apiFromCatalogKey(key); ok {
				item.APIs = append(item.APIs, api)
			}
		}
	}
	item.APIs = normalizeAPIs(item.APIs)
	item.EndpointsKnown = len(m.Endpoints) > 0 || len(m.API) > 0
	item.ResponsesOnly = responsesOnlyAPI(m.API)
	return item
}

// sortedResponseAPIKeys returns the catalog api keys in a stable order.
func sortedResponseAPIKeys(keys openAIModelAPIKeys) []string {
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// apiFromCatalogKey maps one key of the catalog's per-model api object to the
// gateway's wire API. Keys for non-text capabilities (embeddings, image
// generation, ...) are ignored.
func apiFromCatalogKey(key string) (API, bool) {
	switch key {
	case "chat-completions":
		return Chat, true
	case "responses":
		return Responses, true
	case "messages":
		return Anthropic, true
	case "generate-content", "interactions":
		return Gemini, true
	}
	return "", false
}

// responsesOnlyAPI reports whether the catalog declares the Responses API as the
// model's only text wire API. A model that also lists a chat-completions or
// messages endpoint keeps its native server, so the OpenCode gateway does not
// shim it and its native parameter support stands.
func responsesOnlyAPI(keys openAIModelAPIKeys) bool {
	if len(keys) == 0 {
		return false
	}
	if _, ok := keys["responses"]; !ok {
		return false
	}
	if _, ok := keys["chat-completions"]; ok {
		return false
	}
	if _, ok := keys["messages"]; ok {
		return false
	}
	return true
}

func parseEfforts(raw json.RawMessage) []string {
	var object struct {
		SupportedLevels []string `json:"supported_levels"`
	}
	if err := json.Unmarshal(raw, &object); err == nil && len(object.SupportedLevels) > 0 {
		return effort.Normalize(object.SupportedLevels)
	}

	var levels []string
	if err := json.Unmarshal(raw, &levels); err == nil {
		return effort.Normalize(levels)
	}

	var value string
	if err := json.Unmarshal(raw, &value); err == nil {
		return effort.Normalize(strings.FieldsFunc(value, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}))
	}
	return nil
}

// apiFromEndpoint maps an OpenRouter endpoint path to the gateway's wire API.
// Unsupported endpoints (completions, batches, images, videos) are ignored.
func apiFromEndpoint(endpoint string) (API, bool) {
	path := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return Chat, true
	case strings.HasSuffix(path, "/responses"):
		return Responses, true
	case strings.HasSuffix(path, "/messages"):
		return Anthropic, true
	default:
		return "", false
	}
}

type geminiModelJSON struct {
	Name                       string   `json:"name"`
	DisplayName                string   `json:"displayName"`
	InputTokenLimit            int      `json:"inputTokenLimit"`
	OutputTokenLimit           int      `json:"outputTokenLimit"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods,omitempty"`
}

type modelListJSON struct {
	Data          []openAIModelJSON `json:"data"`
	Models        []geminiModelJSON `json:"models"`
	NextPageToken string            `json:"nextPageToken,omitempty"`
}

func decodeModels(r io.Reader, api API) ([]modelItem, error) {
	if api == Gemini {
		// The production path reads the paginated native catalog via
		// fetchGeminiModels; decodeModels keeps the single-page shape for the
		// shared decoder and callers, skipping nextPageToken intentionally.
		items, _, err := decodeGeminiPage(r)
		return items, err
	}

	var payload modelListJSON
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return nil, err
	}

	var out []modelItem
	for _, m := range payload.Data {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		out = append(out, m.toItem())
	}
	return out, nil
}

// decodeGeminiPage decodes one native Gemini /models page. Models whose
// supportedGenerationMethods is non-empty and does not contain generateContent
// (for example embedding-only models, which 400 at request time) are dropped.
// Models that report no methods are kept.
func decodeGeminiPage(r io.Reader) (items []modelItem, nextPageToken string, err error) {
	var payload modelListJSON
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return nil, "", err
	}

	for _, m := range payload.Models {
		if len(m.SupportedGenerationMethods) > 0 && !slices.Contains(m.SupportedGenerationMethods, "generateContent") {
			continue
		}
		id := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		if id == "" {
			continue
		}
		name := m.DisplayName
		if name == "" {
			name = id
		}
		items = append(items, modelItem{
			ID:      id,
			Name:    name,
			Context: m.InputTokenLimit,
			Output:  m.OutputTokenLimit,
		})
	}
	return items, payload.NextPageToken, nil
}

// normalizeModalities lowercases modality names, reduces MIME values to their
// allowed top-level type ("image / jpeg" -> "image"), maps application MIME
// types to the generic "file" modality, drops unknown types and empty entries,
// and removes duplicates in first-seen order.
func normalizeModalities(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if i := strings.IndexByte(value, '/'); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		if value == "application" {
			value = "file"
		}
		switch value {
		case "text", "image", "audio", "video", "file":
		default:
			continue
		}
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeAPIs(apis []API) []API {
	seen := make(map[API]bool, len(apis))
	out := make([]API, 0, len(apis))
	for _, api := range apis {
		if api == "" || seen[api] {
			continue
		}
		seen[api] = true
		out = append(out, api)
	}
	return out
}

// intersectAPIs keeps apis in their original order while dropping entries the
// provider has no base URL for. Empty means the model is listed upstream but
// cannot be served by this provider configuration.
func intersectAPIs(apis, allowed []API) []API {
	keep := make(map[API]bool, len(allowed))
	for _, api := range allowed {
		keep[api] = true
	}
	out := make([]API, 0, len(apis))
	for _, api := range apis {
		if keep[api] {
			out = append(out, api)
		}
	}
	return out
}

func mergeAPIs(a, b []API) []API {
	merged := make([]API, 0, len(a)+len(b))
	merged = append(merged, a...)
	merged = append(merged, b...)
	return normalizeAPIs(merged)
}

// mergeModelMetadata fills absent metadata on dst from src. The first API that
// reports a field wins, so a later listing cannot overwrite richer earlier
// data. Effort lists from multiple APIs are intersected instead; a nil slice
// means no metadata, while a non-nil empty slice is a known empty intersection
// that later listings must not repopulate.
func mergeModelMetadata(dst *Model, src Model) {
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.Context == 0 {
		dst.Context = src.Context
	}
	if dst.Input == 0 {
		dst.Input = src.Input
	}
	if dst.Output == 0 {
		dst.Output = src.Output
	}
	if len(dst.Inputs) == 0 {
		dst.Inputs = src.Inputs
	}
	if len(dst.Outputs) == 0 {
		dst.Outputs = src.Outputs
	}
	if dst.Efforts == nil {
		dst.Efforts = src.Efforts
	} else {
		dst.Efforts = effort.Intersect(dst.Efforts, src.Efforts)
	}
	if dst.Price == nil {
		dst.Price = src.Price
	}
	// One listing reporting the Responses-only declaration is enough: the other
	// listing is the same catalog read through a different base URL and usually
	// carries no wire-API metadata at all.
	dst.ResponsesOnly = dst.ResponsesOnly || src.ResponsesOnly
}
