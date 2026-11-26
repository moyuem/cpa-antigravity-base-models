package main

import (
	"encoding/json"
	"strings"
)

// agy prefixes identify the CLI plugin, not CPA's native antigravity provider.
func hasAgyPrefix(id string) bool {
	prefix, _, _ := splitModel(id)
	prefix = normalizeID(prefix)
	return prefix == "agy/" || strings.HasSuffix(prefix, "/agy/")
}

func splitAgyName(id string) (prefix, base, suffix string) {
	prefix, base, suffix = splitModel(id)
	if hasAgyPrefix(id) {
		prefix = prefix[:len(prefix)-len("agy/")]
	}
	return
}

// Only documented effort spellings are collapsed. Product names such as
// flash-lite, flash-tiered and pro-orchestrator-argon stay distinct.
func agyEffortName(name string) (string, string) {
	for _, pair := range [][2]string{
		{"extra-high", "xhigh"}, {"x-high", "xhigh"}, {"xhigh", "xhigh"},
		{"medium", "medium"}, {"high", "high"}, {"low", "low"}, {"med", "medium"}, {"max", "max"},
	} {
		if len(name) > len(pair[0])+1 && strings.HasSuffix(normalizeID(name), "-"+pair[0]) {
			return name[:len(name)-len(pair[0])-1], pair[1]
		}
	}
	return name, ""
}

func (st *runtimeState) agyDisabled(base string) bool {
	_, disabled := st.disabled[normalizeID(base)]
	return disabled
}

func (st *runtimeState) resolveAgyTarget(requested string) (string, bool) {
	if st == nil || !st.normalizeAgy {
		return "", false
	}
	prefix, name, suffix := splitAgyName(requested)
	base, level := agyEffortName(name)
	if st.agyDisabled(base) {
		return "", false
	}
	if hasAgyPrefix(requested) {
		// Preserve the upstream plugin's existing name/effort precedence.
		return requested, true
	}
	if level != "" && !st.acceptLevelNames {
		return "", false
	}
	if suffix == "" && level != "" {
		suffix = "(" + level + ")"
	}
	if target, ok := st.agyAliases.Load(normalizeID(prefix + base)); ok {
		return target.(string) + suffix, true
	}
	// The CLI plugin synthesizes base names for its discovered effort variants.
	// Known names also work before the first /models request after a restart.
	known := false
	for _, mapping := range defaultMappings() {
		known = known || strings.EqualFold(base, mapping.Base)
	}
	switch normalizeID(base) {
	case "default", "gpt-oss-120b", "gemini-pro-orchestrator", "gemini-pro-orchestrator-argon", "gemini-pro-orchestrator-neon",
		"gemini-3-flash", "gemini-3.1-flash-lite", "gemini-3.5-flash-lite", "gemini-3.8-flash-tiered":
		known = true
	}
	if !known {
		return "", false
	}
	return prefix + "agy/" + base + suffix, true
}

func agyListEntry(raw json.RawMessage, id string) bool {
	if id == "" {
		return false
	}
	if hasAgyPrefix(id) {
		return true
	}
	var entry struct {
		OwnedBy string `json:"owned_by"`
	}
	_ = json.Unmarshal(raw, &entry)
	return entry.OwnedBy == "google-antigravity-cli"
}

func (st *runtimeState) normalizeAgyEntry(raw json.RawMessage, id string, present map[string]struct{}) (json.RawMessage, string, bool) {
	prefix, name, _ := splitAgyName(id)
	base, _ := agyEffortName(name)
	if st.agyDisabled(base) {
		return raw, id, false
	}
	clean := prefix + base
	// Route to a registered model, never to an invented account capability.
	target := prefix + "agy/" + base
	if _, ok := present[target]; !ok {
		if _, bare := present[clean]; bare {
			target = clean
		} else {
			target = id
		}
	}
	st.agyAliases.Store(normalizeID(clean), target)
	var entry map[string]json.RawMessage
	if json.Unmarshal(raw, &entry) != nil {
		return raw, id, false
	}
	changed := false
	for _, field := range []string{"id", "slug", "name"} {
		value, exists := entry[field]
		if !exists {
			continue
		}
		var original string
		if json.Unmarshal(value, &original) != nil {
			continue
		}
		want := clean
		if field == "name" {
			if !strings.HasPrefix(original, "models/") {
				continue
			}
			want = "models/" + clean
		}
		if want != original {
			entry[field], _ = json.Marshal(want)
			changed = true
		}
	}
	if !changed {
		return raw, clean, false
	}
	// Labels belonging to a particular effort must not survive on the base row.
	for _, field := range []string{"display_name", "displayName"} {
		if _, exists := entry[field]; exists {
			entry[field], _ = json.Marshal(base)
		}
	}
	out, err := json.Marshal(entry)
	if err != nil {
		return raw, id, false
	}
	return out, clean, true
}
