package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

const (
	pluginName    = "antigravity-base-models"
	pluginVersion = "0.2.0"

	// maxSchemaVersion is the newest RPC schema this plugin understands.
	maxSchemaVersion uint32 = 10

	antigravityProvider = "antigravity"
	modelListKind       = "model_list"
)

// ---------------------------------------------------------------------------
// Configuration
// ---------------------------------------------------------------------------

// modelMapping publishes Base as a client-facing model that executes on Target.
// Levels lists the thinking levels accepted as "<base>-<level>" aliases.
type modelMapping struct {
	Base   string   `yaml:"base"`
	Target string   `yaml:"target"`
	Levels []string `yaml:"levels"`
	// Display metadata used only for model listings.
	DisplayName   string `yaml:"display_name"`
	ContextLength int64  `yaml:"context_length"`
	MaxOutput     int64  `yaml:"max_completion_tokens"`
	claude        bool
}

type pluginConfig struct {
	NormalizeAgy       *bool          `yaml:"normalize_agy_models"`
	PreferredProvider  string         `yaml:"preferred_provider"`
	HideSuffixedModels *bool          `yaml:"hide_suffixed_models"`
	PruneUnavailable   *bool          `yaml:"prune_unavailable_models"`
	AcceptLevelNames   *bool          `yaml:"accept_level_names"`
	IncludeClaude      *bool          `yaml:"include_claude"`
	DisabledModels     []string       `yaml:"disabled_models"`
	Models             []modelMapping `yaml:"models"`
}

// runtimeState holds immutable configuration plus a concurrent learned alias
// cache. Reconfigure atomically replaces both configuration and cache.
type runtimeState struct {
	normalizeAgy      bool
	preferredProvider string
	disabled          map[string]struct{}
	// Additional aliases learned from actual agy model-list entries. The host
	// remains responsible for checking account availability on every request.
	agyAliases       sync.Map
	hideSuffixed     bool
	pruneUnavailable bool
	acceptLevelNames bool
	mappings         []modelMapping
	// byBase maps a lower-cased base ID to its mapping.
	byBase map[string]*modelMapping
	// byLevelName maps a lower-cased "<base>-<level>" alias to (mapping, level).
	byLevelName map[string]levelAlias
	// hidden maps a lower-cased suffixed target ID to its lower-cased base ID.
	hidden map[string]string
}

type levelAlias struct {
	mapping *modelMapping
	level   string
}

var state atomic.Pointer[runtimeState]

func init() {
	st, _ := buildState(nil)
	state.Store(st)
}

func currentState() *runtimeState { return state.Load() }

// defaultMappings mirrors the Antigravity entries in CPA's models.json whose
// IDs carry a thinking-level suffix. Base names route back to these IDs; the
// CPA antigravity executor then swaps in the upstream variant that matches the
// requested effort.
func defaultMappings() []modelMapping {
	geminiLevels := []string{"low", "medium", "high"}
	geminiXLevels := []string{"low", "medium", "high", "xhigh"}
	claudeLevels := []string{"low", "medium", "high"}
	return []modelMapping{
		{Base: "gemini-4-neon", Target: "gemini-4-neon-xhigh", Levels: geminiXLevels, DisplayName: "Gemini 4 Neon", ContextLength: 1048576, MaxOutput: 65536},
		{Base: "gemini-4-hydrogen", Target: "gemini-4-hydrogen-xhigh", Levels: geminiXLevels, DisplayName: "Gemini 4 Hydrogen", ContextLength: 1048576, MaxOutput: 65536},
		{Base: "gemini-4-argon", Target: "gemini-4-argon-high", Levels: geminiLevels, DisplayName: "Gemini 4 Argon", ContextLength: 1048576, MaxOutput: 65536},
		{Base: "gemini-4-carbon", Target: "gemini-4-carbon-high", Levels: geminiLevels, DisplayName: "Gemini 4 Carbon", ContextLength: 1048576, MaxOutput: 65536},
		{Base: "gemini-3.8-flash", Target: "gemini-3.8-flash-high", Levels: geminiLevels, DisplayName: "Gemini 3.8 Flash", ContextLength: 1048576, MaxOutput: 65536},
		{Base: "claude-opus-5-5", Target: "claude-opus-5-5-high", Levels: claudeLevels, DisplayName: "Claude Opus 5.5", ContextLength: 1000000, MaxOutput: 128000, claude: true},
		{Base: "claude-sonnet-5-5", Target: "claude-sonnet-5-5-high", Levels: claudeLevels, DisplayName: "Claude Sonnet 5.5", ContextLength: 1000000, MaxOutput: 128000, claude: true},
	}
}

func parseConfig(configYAML []byte) (pluginConfig, error) {
	var cfg pluginConfig
	if len(bytes.TrimSpace(configYAML)) == 0 {
		return cfg, nil
	}
	if errUnmarshal := yaml.Unmarshal(configYAML, &cfg); errUnmarshal != nil {
		return pluginConfig{}, fmt.Errorf("parse %s config: %w", pluginName, errUnmarshal)
	}
	return cfg, nil
}

func boolOr(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

func buildState(configYAML []byte) (*runtimeState, error) {
	cfg, errParse := parseConfig(configYAML)
	if errParse != nil {
		return nil, errParse
	}
	st := &runtimeState{
		normalizeAgy:      boolOr(cfg.NormalizeAgy, true),
		preferredProvider: strings.ToLower(strings.TrimSpace(cfg.PreferredProvider)),
		hideSuffixed:      boolOr(cfg.HideSuffixedModels, true),
		pruneUnavailable:  boolOr(cfg.PruneUnavailable, true),
		acceptLevelNames:  boolOr(cfg.AcceptLevelNames, true),
		byBase:            make(map[string]*modelMapping),
		byLevelName:       make(map[string]levelAlias),
		hidden:            make(map[string]string),
	}
	if st.preferredProvider == "" {
		st.preferredProvider = antigravityProvider
	}
	if st.preferredProvider != antigravityProvider && st.preferredProvider != "agy" {
		return nil, fmt.Errorf("preferred_provider must be antigravity or agy")
	}
	includeClaude := boolOr(cfg.IncludeClaude, true)
	disabled := make(map[string]struct{}, len(cfg.DisabledModels))
	for _, id := range cfg.DisabledModels {
		disabled[normalizeID(id)] = struct{}{}
	}
	st.disabled = disabled

	candidates := cfg.Models
	if len(candidates) == 0 {
		for _, m := range defaultMappings() {
			if m.claude && !includeClaude {
				continue
			}
			candidates = append(candidates, m)
		}
	}

	for _, m := range candidates {
		m.Base = strings.TrimSpace(m.Base)
		m.Target = strings.TrimSpace(m.Target)
		if m.Base == "" || m.Target == "" || strings.EqualFold(m.Base, m.Target) {
			return nil, fmt.Errorf("%s: model entry needs distinct base and target (base=%q target=%q)", pluginName, m.Base, m.Target)
		}
		if strings.ContainsAny(m.Base, "()/") || strings.ContainsAny(m.Target, "()/") {
			return nil, fmt.Errorf("%s: base/target must not contain '(', ')' or '/' (base=%q target=%q)", pluginName, m.Base, m.Target)
		}
		baseKey := normalizeID(m.Base)
		if _, off := disabled[baseKey]; off {
			continue
		}
		if _, dup := st.byBase[baseKey]; dup {
			return nil, fmt.Errorf("%s: duplicate base model %q", pluginName, m.Base)
		}
		levels := make([]string, 0, len(m.Levels))
		for _, level := range m.Levels {
			level = strings.ToLower(strings.TrimSpace(level))
			if level != "" {
				levels = append(levels, level)
			}
		}
		m.Levels = levels
		if m.DisplayName == "" {
			m.DisplayName = m.Base
		}
		st.mappings = append(st.mappings, m)
	}

	for i := range st.mappings {
		m := &st.mappings[i]
		baseKey := normalizeID(m.Base)
		targetKey := normalizeID(m.Target)
		st.byBase[baseKey] = m
		st.hidden[targetKey] = baseKey
	}
	for i := range st.mappings {
		m := &st.mappings[i]
		baseKey := normalizeID(m.Base)
		targetKey := normalizeID(m.Target)
		for _, level := range m.Levels {
			alias := baseKey + "-" + level
			// The registered target itself keeps its native route.
			if alias == targetKey {
				continue
			}
			// Never shadow another configured base or target.
			if _, isBase := st.byBase[alias]; isBase {
				continue
			}
			if _, isTarget := st.hidden[alias]; isTarget {
				continue
			}
			st.byLevelName[alias] = levelAlias{mapping: m, level: level}
		}
	}
	return st, nil
}

func normalizeID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

// ---------------------------------------------------------------------------
// Model naming helpers
// ---------------------------------------------------------------------------

// splitModel separates "<prefix/>name(<suffix>)" into its parts. The prefix
// keeps its trailing slash and the suffix keeps its parentheses so they can be
// re-attached verbatim.
func splitModel(model string) (prefix, name, suffix string) {
	model = strings.TrimSpace(model)
	if strings.HasSuffix(model, ")") {
		if open := strings.LastIndex(model, "("); open >= 0 {
			suffix = model[open:]
			model = model[:open]
		}
	}
	if slash := strings.LastIndex(model, "/"); slash >= 0 {
		prefix = model[:slash+1]
		model = model[slash+1:]
	}
	return prefix, model, suffix
}

// resolveTarget maps a client-requested model to the registered Antigravity
// model. ok is false when the model is not managed by this plugin.
func (st *runtimeState) resolveTarget(requested string) (string, bool) {
	if st == nil {
		return "", false
	}
	prefix, name, suffix := splitModel(requested)
	key := normalizeID(name)
	if key == "" {
		return "", false
	}
	if m, ok := st.byBase[key]; ok {
		return prefix + m.Target + suffix, true
	}
	if !st.acceptLevelNames {
		return "", false
	}
	if alias, ok := st.byLevelName[key]; ok {
		// An explicit "(...)" suffix from the client wins over the name level.
		if suffix == "" {
			suffix = "(" + alias.level + ")"
		}
		return prefix + alias.mapping.Target + suffix, true
	}
	return "", false
}

// ---------------------------------------------------------------------------
// RPC payloads (mirrors of sdk/pluginapi without importing CPA)
// ---------------------------------------------------------------------------

type lifecycleRequest struct {
	ConfigYAML    []byte `json:"config_yaml"`
	SchemaVersion uint32 `json:"schema_version"`
}

type configField struct {
	Name        string
	Type        string
	Default     any `json:",omitempty"`
	Description string
}

type metadata struct {
	Name             string
	Version          string
	Author           string
	GitHubRepository string
	Logo             string
	ConfigFields     []configField
}

type capabilities struct {
	ModelRegistrar      bool `json:"model_registrar"`
	ModelRouter         bool `json:"model_router"`
	ResponseInterceptor bool `json:"response_interceptor"`
}

type registration struct {
	SchemaVersion uint32       `json:"schema_version"`
	Metadata      metadata     `json:"metadata"`
	Capabilities  capabilities `json:"capabilities"`
}

type thinkingSupport struct {
	Min            int
	Max            int
	ZeroAllowed    bool
	DynamicAllowed bool
	Levels         []string
}

type modelInfo struct {
	ID                        string
	Object                    string
	Created                   int64
	OwnedBy                   string
	Type                      string
	DisplayName               string
	Name                      string
	Description               string
	ContextLength             int64            `json:",omitempty"`
	MaxCompletionTokens       int64            `json:",omitempty"`
	SupportedInputModalities  []string         `json:",omitempty"`
	SupportedOutputModalities []string         `json:",omitempty"`
	Thinking                  *thinkingSupport `json:",omitempty"`
}

type modelRegistrationResponse struct {
	Provider string
	Models   []modelInfo
}

type modelRouteRequest struct {
	SourceFormat       string
	RequestedModel     string
	AvailableProviders []string
	// Body is intentionally omitted: routing only depends on the model name.
}

type modelRouteResponse struct {
	Handled     bool
	TargetKind  string `json:",omitempty"`
	Target      string `json:",omitempty"`
	TargetModel string `json:",omitempty"`
	Reason      string `json:",omitempty"`
}

type responseInterceptRequest struct {
	Kind           string
	SourceFormat   string
	Model          string
	RequestedModel string
	Body           []byte
}

type responseInterceptResponse struct {
	Body []byte `json:",omitempty"`
}

// ---------------------------------------------------------------------------
// Method handlers
// ---------------------------------------------------------------------------

func handleRegister(raw []byte) (any, error) {
	var req lifecycleRequest
	if len(raw) > 0 {
		if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
			return nil, fmt.Errorf("decode lifecycle request: %w", errUnmarshal)
		}
	}
	st, errBuild := buildState(req.ConfigYAML)
	if errBuild != nil {
		return nil, errBuild
	}
	state.Store(st)

	schema := maxSchemaVersion
	if req.SchemaVersion != 0 && req.SchemaVersion < schema {
		schema = req.SchemaVersion
	}
	return registration{
		SchemaVersion: schema,
		Metadata: metadata{
			Name:             pluginName,
			Version:          pluginVersion,
			Author:           "antigravity-base-models contributors",
			GitHubRepository: "https://github.com/moyuem/cpa-antigravity-base-models",
			ConfigFields: []configField{
				{Name: "normalize_agy_models", Type: "boolean", Default: true, Description: "Remove agy/ from cliproxy-antigravity model listings and combine thinking-level aliases; route the clean names back through agy account selection."},
				{Name: "preferred_provider", Type: "string", Default: "antigravity", Description: "For names shared by both providers, prefer antigravity (default) or agy. Explicit agy/ names always keep agy."},
				{Name: "hide_suffixed_models", Type: "boolean", Default: true, Description: "Hide the level-suffixed Antigravity IDs (e.g. gemini-4-carbon-high) from model list responses. Requests that use them keep working."},
				{Name: "prune_unavailable_models", Type: "boolean", Default: true, Description: "Drop a base name from model list responses when its target ID is not listed (no loaded Antigravity account offers it)."},
				{Name: "accept_level_names", Type: "boolean", Default: true, Description: "Accept '<base>-<level>' names such as gemini-4-carbon-low and route them as '<target>(<level>)'."},
				{Name: "include_claude", Type: "boolean", Default: true, Description: "Also publish claude-opus-5-5 / claude-sonnet-5-5 base names (built-in defaults only)."},
				{Name: "disabled_models", Type: "array", Description: "Base model IDs to skip, e.g. [gemini-3.8-flash]."},
				{Name: "models", Type: "array", Description: "Replace the built-in mapping list. Items: {base, target, levels, display_name, context_length, max_completion_tokens}."},
			},
		},
		Capabilities: capabilities{
			ModelRegistrar:      true,
			ModelRouter:         true,
			ResponseInterceptor: st.needsModelListFilter(),
		},
	}, nil
}

func handleModelRegister() any {
	st := currentState()
	models := make([]modelInfo, 0, len(st.mappings))
	for _, m := range st.mappings {
		owner := antigravityProvider
		info := modelInfo{
			ID:                        m.Base,
			Object:                    "model",
			Created:                   1764547200,
			OwnedBy:                   owner,
			Type:                      antigravityProvider,
			DisplayName:               m.DisplayName,
			Name:                      m.Base,
			Description:               m.DisplayName + " (thinking level selected per request; routes to " + m.Target + ")",
			ContextLength:             m.ContextLength,
			MaxCompletionTokens:       m.MaxOutput,
			SupportedInputModalities:  []string{"text", "image"},
			SupportedOutputModalities: []string{"text"},
		}
		if !m.claude && strings.HasPrefix(normalizeID(m.Base), "gemini") {
			info.SupportedInputModalities = []string{"text", "image", "audio", "video"}
		}
		if len(m.Levels) > 0 {
			info.Thinking = &thinkingSupport{Min: 1, Max: 65535, DynamicAllowed: true, Levels: append([]string(nil), m.Levels...)}
			if m.claude {
				info.Thinking.Min, info.Thinking.Max, info.Thinking.ZeroAllowed = 1024, 64000, true
			}
		}
		models = append(models, info)
	}
	return modelRegistrationResponse{Provider: antigravityProvider, Models: models}
}

func handleModelRoute(raw []byte) (any, error) {
	var req modelRouteRequest
	if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
		return nil, fmt.Errorf("decode model route request: %w", errUnmarshal)
	}
	st := currentState()
	agyTarget, agyOK := st.resolveAgyTarget(req.RequestedModel)
	agyAvailable := containsFold(req.AvailableProviders, "agy")
	nativeAvailable := req.AvailableProviders == nil || containsFold(req.AvailableProviders, antigravityProvider)
	if agyOK && agyAvailable && (st.preferredProvider == "agy" || !nativeAvailable || hasAgyPrefix(req.RequestedModel)) {
		return routedModel(req.RequestedModel, "agy", agyTarget), nil
	}
	target, ok := st.resolveTarget(req.RequestedModel)
	if hasAgyPrefix(req.RequestedModel) {
		// Never reinterpret a request explicitly addressed to the CLI as native OAuth.
		return modelRouteResponse{Handled: false}, nil
	}
	_, nativeName, _ := splitModel(req.RequestedModel)
	if _, nativeTarget := st.hidden[normalizeID(nativeName)]; nativeTarget && nativeAvailable && st.preferredProvider == antigravityProvider {
		// Legacy native target IDs already have a valid host route.
		return modelRouteResponse{Handled: false}, nil
	}
	if (!ok || !nativeAvailable) && agyOK && agyAvailable {
		return routedModel(req.RequestedModel, "agy", agyTarget), nil
	}
	if !ok {
		return modelRouteResponse{Handled: false}, nil
	}
	if req.AvailableProviders != nil && !containsFold(req.AvailableProviders, antigravityProvider) {
		// No Antigravity credential is loaded; let the normal resolution run.
		return modelRouteResponse{Handled: false}, nil
	}
	return routedModel(req.RequestedModel, antigravityProvider, target), nil
}

func routedModel(requested, provider, target string) modelRouteResponse {
	return modelRouteResponse{
		Handled:     true,
		TargetKind:  "provider",
		Target:      provider,
		TargetModel: target,
		Reason:      pluginName + ": " + requested + " -> " + target,
	}
}

func containsFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), want) {
			return true
		}
	}
	return false
}

// leadingKind extracts the leading "Kind" value without decoding the request
// body. The host keeps Kind as the first field for exactly this purpose.
func leadingKind(raw []byte) (string, bool) {
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	const prefix = `{"Kind":"`
	if !bytes.HasPrefix(trimmed, []byte(prefix)) {
		return "", false
	}
	rest := trimmed[len(prefix):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return "", false
	}
	return string(rest[:end]), true
}

func handleResponseIntercept(raw []byte) (any, error) {
	st := currentState()
	if !st.needsModelListFilter() {
		return responseInterceptResponse{}, nil
	}
	if kind, ok := leadingKind(raw); ok && kind != modelListKind {
		// Execution and count_tokens responses are passed through untouched.
		return responseInterceptResponse{}, nil
	}
	var req responseInterceptRequest
	if errUnmarshal := json.Unmarshal(raw, &req); errUnmarshal != nil {
		return nil, fmt.Errorf("decode response intercept request: %w", errUnmarshal)
	}
	if req.Kind != modelListKind && (req.Kind != "" || req.Model != "" || req.RequestedModel != "") {
		return responseInterceptResponse{}, nil
	}
	filtered, changed := st.filterModelList(req.Body)
	if !changed {
		return responseInterceptResponse{}, nil
	}
	return responseInterceptResponse{Body: filtered}, nil
}

func (st *runtimeState) needsModelListFilter() bool {
	return st != nil && (st.normalizeAgy || ((st.hideSuffixed || st.pruneUnavailable) && len(st.mappings) > 0))
}

// filterModelList rewrites the "data" (OpenAI/Claude) and "models"
// (Gemini/Codex) arrays of a model list response:
//   - hide_suffixed_models drops a target ID (gemini-4-carbon-high) when its
//     base name is listed next to it, so no model silently disappears;
//   - prune_unavailable_models drops a base name whose target ID is absent,
//     i.e. no loaded Antigravity account actually offers the model.
func (st *runtimeState) filterModelList(body []byte) ([]byte, bool) {
	if !st.needsModelListFilter() || len(body) == 0 {
		return nil, false
	}
	var top map[string]json.RawMessage
	if errUnmarshal := json.Unmarshal(body, &top); errUnmarshal != nil {
		return nil, false
	}
	changed := false
	for _, key := range []string{"data", "models"} {
		rawList, ok := top[key]
		if !ok {
			continue
		}
		var items []json.RawMessage
		if errUnmarshal := json.Unmarshal(rawList, &items); errUnmarshal != nil {
			continue
		}
		ids := make([]string, len(items))
		present := make(map[string]struct{}, len(items))
		agyPresent := make(map[string]struct{})
		agyNames := make(map[string]bool)
		for i, item := range items {
			ids[i] = entryID(item)
			if ids[i] != "" {
				present[ids[i]] = struct{}{}
			}
			if st.normalizeAgy && agyListEntry(item, ids[i]) {
				agyPresent[ids[i]] = struct{}{}
				prefix, name, _ := splitAgyName(ids[i])
				base, _ := agyEffortName(name)
				if !st.agyDisabled(base) {
					agyNames[prefix+base] = true
				}
			}
		}
		if st.normalizeAgy && agyNames["gemini-3.8-flash"] {
			for _, id := range []string{"gemini-3.8-flash", "gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high"} {
				if _, exists := present[id]; exists {
					agyPresent[id] = struct{}{}
				}
			}
		}
		kept := make([]json.RawMessage, 0, len(items))
		seen := make(map[string]bool)
		listChanged := false
		for i, item := range items {
			isAgy := agyListEntry(item, ids[i])
			// Gemini/Codex catalogs can omit owned_by. These four bare aliases
			// are also emitted by the CLI plugin's builtin catalog.
			if st.normalizeAgy && agyNames["gemini-3.8-flash"] {
				switch ids[i] {
				case "gemini-3.8-flash", "gemini-3.8-flash-low", "gemini-3.8-flash-medium", "gemini-3.8-flash-high":
					isAgy = true
				}
			}
			if !isAgy && st.dropListEntry(ids[i], present) {
				listChanged = true
				continue
			}
			id := ids[i]
			if st.normalizeAgy && isAgy {
				var rewritten bool
				item, id, rewritten = st.normalizeAgyEntry(item, id, agyPresent)
				listChanged = listChanged || rewritten
			}
			if agyNames[id] && seen[id] {
				listChanged = true
				continue
			}
			seen[id] = true
			kept = append(kept, item)
		}
		if !listChanged {
			continue
		}
		encoded, errMarshal := json.Marshal(kept)
		if errMarshal != nil {
			return nil, false
		}
		top[key] = encoded
		changed = true
	}
	if !changed {
		return nil, false
	}
	out, errMarshal := json.Marshal(top)
	if errMarshal != nil {
		return nil, false
	}
	return out, true
}

func (st *runtimeState) dropListEntry(id string, present map[string]struct{}) bool {
	if id == "" {
		return false
	}
	prefix, name, _ := splitModel(id)
	prefix, name = normalizeID(prefix), normalizeID(name)
	if st.hideSuffixed {
		if base, isTarget := st.hidden[name]; isTarget {
			_, hasBase := present[prefix+base]
			return hasBase
		}
	}
	if st.pruneUnavailable {
		if m, isBase := st.byBase[name]; isBase {
			_, hasTarget := present[prefix+normalizeID(m.Target)]
			return !hasTarget
		}
	}
	return false
}

// entryID returns the normalized model ID of one catalog entry. Gemini lists
// use "name": "models/<id>", Codex lists use "slug".
func entryID(raw json.RawMessage) string {
	var entry struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	if errUnmarshal := json.Unmarshal(raw, &entry); errUnmarshal != nil {
		return ""
	}
	id := entry.ID
	if id == "" {
		id = entry.Slug
	}
	if id == "" && strings.HasPrefix(entry.Name, "models/") {
		id = strings.TrimPrefix(entry.Name, "models/")
	}
	return normalizeID(id)
}
