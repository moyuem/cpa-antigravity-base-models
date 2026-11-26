package main

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

func listIDs(t *testing.T, body []byte, key string) []string {
	t.Helper()
	var top map[string][]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(top[key]))
	for _, item := range top[key] {
		ids = append(ids, entryID(item))
	}
	sort.Strings(ids)
	return ids
}

func TestAgyScreenshotCatalog(t *testing.T) {
	st := mustState(t, "")
	groups := map[string][]string{
		"gpt-oss-120b":                  {"medium"},
		"claude-sonnet-5-5":             {"low", "medium", "high"},
		"claude-opus-5-5":               {"low", "medium", "high"},
		"gemini-3.8-flash":              {"low", "medium", "high"},
		"gemini-4-argon":                {"low", "medium", "high"},
		"gemini-4-carbon":               {"low", "medium", "high"},
		"gemini-4-neon":                 {"low", "medium", "high", "xhigh"},
		"gemini-4-hydrogen":             {"low", "medium", "high", "xhigh"},
		"gemini-pro-orchestrator":       {},
		"gemini-pro-orchestrator-argon": {},
		"gemini-pro-orchestrator-neon":  {},
	}
	var items []map[string]any
	var want []string
	for base, levels := range groups {
		want = append(want, base)
		items = append(items, map[string]any{"id": "agy/" + base, "owned_by": "google-antigravity-cli"})
		for _, level := range levels {
			items = append(items, map[string]any{"id": "agy/" + base + "-" + level, "owned_by": "google-antigravity-cli"})
		}
	}
	for _, suffix := range []string{"", "-low", "-medium", "-high"} {
		items = append(items, map[string]any{"id": "gemini-3.8-flash" + suffix, "owned_by": "google-antigravity-cli"})
	}
	if len(items) != 39 {
		t.Fatalf("screenshot has 39 entries, got %d", len(items))
	}
	out, changed := st.filterModelList(mustJSON(t, map[string]any{"data": items}))
	sort.Strings(want)
	if !changed || !reflect.DeepEqual(listIDs(t, out, "data"), want) {
		t.Fatalf("catalog = %s, want %v", out, want)
	}
	for base := range groups {
		got, ok := st.resolveAgyTarget(base + "(low)")
		if !ok || got != "agy/"+base+"(low)" {
			t.Errorf("%s routes to %q, %v", base, got, ok)
		}
	}
}

func TestAgyCatalogFormatsAndProducts(t *testing.T) {
	for _, field := range []string{"id", "slug", "name"} {
		t.Run(field, func(t *testing.T) {
			st := mustState(t, "")
			key, prefix := "data", ""
			if field != "id" {
				key = "models"
			}
			if field == "name" {
				prefix = "models/"
			}
			var items []map[string]any
			for _, id := range []string{"agy/new-model", "agy/new-model-high", "agy/gemini-3.5-flash-lite", "agy/gemini-3.8-flash-tiered", "agy/gemini-pro-orchestrator-argon", "agy/default"} {
				items = append(items, map[string]any{field: prefix + id, "extra": 7})
			}
			out, changed := st.filterModelList(mustJSON(t, map[string]any{key: items}))
			want := []string{"default", "gemini-3.5-flash-lite", "gemini-3.8-flash-tiered", "gemini-pro-orchestrator-argon", "new-model"}
			if !changed || !reflect.DeepEqual(listIDs(t, out, key), want) || !strings.Contains(string(out), `"extra":7`) {
				t.Fatalf("unexpected catalog %s", out)
			}
			if target, ok := st.resolveAgyTarget("new-model(low)"); !ok || target != "agy/new-model(low)" {
				t.Fatalf("learned route %q %v", target, ok)
			}
		})
	}
}

func TestAgyRoutingAndPreference(t *testing.T) {
	old := currentState()
	t.Cleanup(func() { state.Store(old) })
	for _, tc := range []struct {
		config, requested string
		providers         []string
		provider, target  string
	}{
		{"", "gemini-4-carbon(low)", []string{"agy"}, "agy", "agy/gemini-4-carbon(low)"},
		{"", "gemini-4-carbon-low", []string{"agy"}, "agy", "agy/gemini-4-carbon(low)"},
		{"", "gemini-4-carbon", []string{"agy", "antigravity"}, "antigravity", "gemini-4-carbon-high"},
		{"", "gemini-4-carbon-high", []string{"agy", "antigravity"}, "", ""},
		{"preferred_provider: agy", "gemini-4-carbon", []string{"agy", "antigravity"}, "agy", "agy/gemini-4-carbon"},
		{"", "agy/gemini-4-carbon", []string{"agy", "antigravity"}, "agy", "agy/gemini-4-carbon"},
		{"", "agy/gemini-4-carbon", []string{"antigravity"}, "", ""},
		{"", "gpt-oss-120b", []string{"agy", "antigravity"}, "agy", "agy/gpt-oss-120b"},
		{"", "claude-sonnet-5-5", []string{"agy"}, "agy", "agy/claude-sonnet-5-5"},
		{"", "gemini-4-carbon", []string{}, "", ""},
		{"normalize_agy_models: false", "gpt-oss-120b", []string{"agy"}, "", ""},
		{"disabled_models: [gemini-4-carbon]", "gemini-4-carbon", []string{"agy"}, "", ""},
		{"", "unrelated-model", []string{"agy"}, "", ""},
	} {
		state.Store(mustState(t, tc.config))
		result, err := handleModelRoute(mustJSON(t, modelRouteRequest{RequestedModel: tc.requested, AvailableProviders: tc.providers}))
		if err != nil {
			t.Fatal(err)
		}
		got := result.(modelRouteResponse)
		if got.Target != tc.provider || got.TargetModel != tc.target || got.Handled != (tc.provider != "") {
			t.Errorf("%+v: got %+v", tc, got)
		}
	}
	if _, err := buildState([]byte("preferred_provider: invalid")); err == nil {
		t.Fatal("invalid preference accepted")
	}
}

func TestAgyFilterBoundaries(t *testing.T) {
	st := mustState(t, "")
	// An agy base without a -high variant must survive native availability pruning.
	input := []byte(`{"data":[{"id":"agy/gemini-4-carbon"},{"id":"other"},{"id":"other"}]}`)
	out, _ := st.filterModelList(input)
	if got := listIDs(t, out, "data"); !reflect.DeepEqual(got, []string{"gemini-4-carbon", "other", "other"}) {
		t.Fatal(string(out))
	}
	disabled := mustState(t, "normalize_agy_models: false")
	if _, changed := disabled.filterModelList(input); changed {
		t.Fatal("disabled normalization changed agy")
	}
	st = mustState(t, "disabled_models: [gemini-4-carbon]")
	if _, changed := st.filterModelList(input); changed {
		t.Fatal("disabled model changed")
	}
	// Unknown variant-only catalogs route to an actual listed model, never a made-up base.
	st = mustState(t, "")
	st.filterModelList([]byte(`{"data":[{"id":"agy/new-family-low"}]}`))
	if got, ok := st.resolveAgyTarget("new-family"); !ok || got != "agy/new-family-low" {
		t.Fatalf("%s %v", got, ok)
	}
	// A similarly named account prefix must not be mistaken for agy/.
	input = []byte(`{"data":[{"id":"notagy/new-model-high"}]}`)
	if _, changed := st.filterModelList(input); changed {
		t.Fatal("unrelated prefix was rewritten")
	}
	// A model from another provider is not evidence of an agy base registration.
	st.filterModelList([]byte(`{"data":[{"id":"new-family"},{"id":"agy/new-family-high"}]}`))
	if got, _ := st.resolveAgyTarget("new-family"); got != "agy/new-family-high" {
		t.Fatalf("route selected unrelated provider's base: %s", got)
	}
	st.filterModelList([]byte(`{"models":[{"name":"models/team/agy/new-model"},{"name":"models/team/agy/new-model-low"}]}`))
	if got, _ := st.resolveAgyTarget("team/new-model(low)"); got != "team/agy/new-model(low)" {
		t.Fatalf("account prefix lost: %s", got)
	}
}

func TestAgyCatalogConcurrentRoutes(t *testing.T) {
	st := mustState(t, "")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 20; n++ {
				st.filterModelList([]byte(`{"models":[{"name":"models/agy/new-model"},{"name":"models/agy/new-model-high"}]}`))
				st.resolveAgyTarget("new-model(low)")
			}
		}()
	}
	wg.Wait()
}
