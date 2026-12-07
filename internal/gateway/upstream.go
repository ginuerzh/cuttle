package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	xconfig "github.com/go-gost/x/config"

	gwconfig "github.com/ginuerzh/cuttle/internal/config"
	"github.com/ginuerzh/cuttle/internal/provider"
)

// errModelDisabled marks a node whose compiled target model is locally disabled
// by its provider. Routes skip such nodes instead of failing the whole
// configuration, matching the existing disabled-provider and disabled-node
// behavior.
var errModelDisabled = errors.New("target model is disabled")

// upstreamTarget is the result of compiling one route against one provider: a
// single base URL, wire API and provider model. A route has exactly one
// target, so its URL rewrites stay static. maxOutputTokens is the catalog cap
// for the target model, or 0 when no cap is available. contextLimit is the
// catalog context window, or 0 when the listing reported none. efforts carries
// the target model's catalog effort tiers; nil means no metadata was reported.
type upstreamTarget struct {
	baseURL         string
	api             provider.API
	targetModel     string
	auth            gwconfig.Auth
	maxOutputTokens int
	contextLimit    int
	efforts         []string
	responsesOnly   bool
}

// nodeTargets is the compiled API plan for one node. defaultTarget is used for
// the fallback group and for every inbound group that has no distinct variant.
type nodeTargets struct {
	defaultTarget upstreamTarget
	variants      map[provider.API]upstreamTarget
}

// compileNodeTargets resolves the default target and the per-protocol variants
// for one node. A pinned API bypasses default selection entirely; otherwise the
// default follows the model's static classification and each protocol variant
// is used only when the provider can serve that protocol for this model.
func compileNodeTargets(p gwconfig.Provider, n gwconfig.Node, catalog catalogInfo) (nodeTargets, error) {
	targetModel := strings.TrimSpace(n.Model)
	if targetModel == "" {
		return nodeTargets{}, fmt.Errorf("node %q: model is required", n.Name)
	}
	info := catalog[p.ID][targetModel]
	prov, err := provider.New(p)
	if err != nil {
		return nodeTargets{}, err
	}
	if p.ModelDisabled(targetModel) {
		return nodeTargets{}, fmt.Errorf("%w: %s", errModelDisabled, targetModel)
	}

	if pinned := strings.TrimSpace(n.API); pinned != "" {
		target, err := compileTarget(prov, n, info, provider.API(pinned))
		if err != nil {
			return nodeTargets{}, err
		}
		return nodeTargets{defaultTarget: target}, nil
	}

	api, model, err := selectAPI(context.Background(), prov, targetModel)
	if err != nil {
		return nodeTargets{}, err
	}
	def, err := compileTarget(prov, n, info, api)
	if err != nil {
		return nodeTargets{}, err
	}
	out := nodeTargets{defaultTarget: def}
	for _, inbound := range []provider.API{provider.Chat, provider.Responses, provider.Anthropic, provider.Gemini} {
		if inbound == api {
			continue
		}
		if _, ok := prov.BaseURL(inbound); !ok {
			continue
		}
		if len(model.APIs) > 0 && !containsAPI(model.APIs, inbound) {
			continue
		}
		target, err := compileTarget(prov, n, info, inbound)
		if err != nil {
			return nodeTargets{}, err
		}
		if out.variants == nil {
			out.variants = make(map[provider.API]upstreamTarget)
		}
		out.variants[inbound] = target
	}
	return out, nil
}

// compileTarget builds one concrete upstream target for api. Catalog metadata
// travels with it so the rewriter can shape the request for the model the
// upstream actually serves.
func compileTarget(prov provider.Provider, n gwconfig.Node, info catalogModel, api provider.API) (upstreamTarget, error) {
	baseURL, ok := prov.BaseURL(api)
	if !ok {
		return upstreamTarget{}, fmt.Errorf("node %q: API %q has no base URL", n.Name, api)
	}
	return upstreamTarget{
		baseURL:         baseURL,
		api:             api,
		targetModel:     strings.TrimSpace(n.Model),
		auth:            prov.Auth(api),
		maxOutputTokens: info.Output,
		contextLimit:    info.Context,
		efforts:         info.Efforts,
		responsesOnly:   info.ResponsesOnly,
	}, nil
}

func containsAPI(apis []provider.API, api provider.API) bool {
	for _, candidate := range apis {
		if candidate == api {
			return true
		}
	}
	return false
}

// selectAPI resolves modelID and picks the first API the provider both
// advertises for that model and has a base URL for. Models without a static
// API classification fall back to the canonical provider order, which keeps
// unknown or newly listed models routable.
func selectAPI(_ context.Context, p provider.Provider, modelID string) (provider.API, provider.Model, error) {
	modelID = strings.TrimSpace(modelID)
	model, _ := p.Resolve(modelID)

	if len(model.APIs) > 0 {
		for _, api := range model.APIs {
			if _, ok := p.BaseURL(api); ok {
				return api, model, nil
			}
		}
		return "", model, fmt.Errorf("model %q: APIs %s have no base URL", modelID, joinAPIs(model.APIs))
	}

	for _, api := range []provider.API{provider.Chat, provider.Responses, provider.Anthropic, provider.Gemini} {
		if _, ok := p.BaseURL(api); ok {
			return api, model, nil
		}
	}
	return "", model, fmt.Errorf("model %q: no API base URL configured", modelID)
}

func joinAPIs(apis []provider.API) string {
	parts := make([]string, 0, len(apis))
	for _, api := range apis {
		parts = append(parts, string(api))
	}
	return strings.Join(parts, ", ")
}

// engineProtocol maps an upstream API to the llm-api-converter protocol name.
func engineProtocol(api provider.API) string {
	if api == provider.Chat {
		return "openai"
	}
	return string(api)
}

// upstreamRewrites maps every supported inbound path to the canonical path of
// the selected API. Query strings are left untouched by the rewrite engine.
func upstreamRewrites(baseURL string, api provider.API, targetModel string) []xconfig.HTTPURLRewriteConfig {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return nil
	}

	basePath := strings.TrimSuffix(u.Path, "/")
	sources := []string{
		`^/v1/chat/completions$`,
		`^/v1/responses$`,
		`^/v1/messages$`,
		`^/v1/messages/count_tokens$`,
		`^/v1beta/models/[^/]+:generateContent$`,
		`^/v1beta/models/[^/]+:streamGenerateContent$`,
	}

	out := make([]xconfig.HTTPURLRewriteConfig, 0, len(sources))
	for _, source := range sources {
		var replacement string
		switch {
		case strings.HasSuffix(source, `count_tokens$`):
			// Token counting is an Anthropic-only path; other targets keep the
			// historical pass-through behavior.
			if api == provider.Anthropic {
				replacement = anthropicPath(basePath, "/v1/messages/count_tokens")
			}
		case strings.HasSuffix(source, `:streamGenerateContent$`) && api == provider.Gemini:
			replacement = geminiPath(basePath, targetModel, true)
		default:
			replacement = canonicalPath(basePath, api, targetModel)
		}
		if replacement == "" {
			continue
		}
		out = append(out, xconfig.HTTPURLRewriteConfig{
			Match:       source,
			Replacement: strings.ReplaceAll(replacement, "$", "$$"),
		})
	}
	return out
}

func canonicalPath(basePath string, api provider.API, targetModel string) string {
	switch api {
	case provider.Chat:
		return joinURLPath(basePath, "/chat/completions")
	case provider.Responses:
		return joinURLPath(basePath, "/responses")
	case provider.Anthropic:
		return anthropicPath(basePath, "/v1/messages")
	case provider.Gemini:
		return geminiPath(basePath, targetModel, false)
	default:
		return ""
	}
}

// anthropicPath avoids a duplicated /v1 segment when the base URL is already
// rooted at /v1.
func anthropicPath(basePath, suffix string) string {
	if strings.HasSuffix(basePath, "/v1") {
		return joinURLPath(basePath, strings.TrimPrefix(suffix, "/v1"))
	}
	return joinURLPath(basePath, suffix)
}

func geminiPath(basePath, targetModel string, stream bool) string {
	model := strings.TrimPrefix(strings.TrimSpace(targetModel), "models/")
	action := ":generateContent"
	if stream {
		action = ":streamGenerateContent"
	}
	return joinURLPath(basePath, "/models/"+model+action)
}

func joinURLPath(basePath, suffix string) string {
	return strings.TrimSuffix(basePath, "/") + "/" + strings.TrimPrefix(suffix, "/")
}
