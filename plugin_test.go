package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func mustState(t *testing.T, yamlText string) *runtimeState {
	t.Helper()
	st, err := buildState([]byte(yamlText))
	if err != nil {
		t.Fatalf("buildState: %v", err)
	}
	return st
}

func TestResolveTarget(t *testing.T) {
	st := mustState(t, "enabled: true\npriority: 1\n")
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"gemini-4-carbon", "gemini-4-carbon-high", true},
		{"Gemini-4-Carbon", "gemini-4-carbon-high", true},
		{"gemini-4-carbon(low)", "gemini-4-carbon-high(low)", true},
		{"gemini-4-neon", "gemini-4-neon-xhigh", true},
		{"gemini-4-neon-low", "gemini-4-neon-xhigh(low)", true},
		{"gemini-4-neon-medium(high)", "gemini-4-neon-xhigh(high)", true},
		{"gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh(high)", true},
		{"gemini-3.8-flash", "gemini-3.8-flash-high", true},
		{"gemini-3.8-flash-low", "gemini-3.8-flash-high(low)", true},
		{"ag/gemini-4-carbon(8192)", "ag/gemini-4-carbon-high(8192)", true},
		{"claude-opus-5-5", "claude-opus-5-5-high", true},
		{"claude-sonnet-5-5-low", "claude-sonnet-5-5-high(low)", true},
		// Registered IDs keep their native route.
		{"gemini-4-carbon-high", "", false},
		{"gemini-4-neon-xhigh", "", false},
		// Levels not declared for the model are not invented.
		{"gemini-4-carbon-xhigh", "", false},
		{"gemini-3.8-flash-tiered", "", false},
		{"gemini-3-flash", "", false},
		{"gpt-5.5", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := st.resolveTarget(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("resolveTarget(%q) = %q,%v want %q,%v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestConfigOptions(t *testing.T) {
	st := mustState(t, "include_claude: false\naccept_level_names: false\ndisabled_models: [gemini-3.8-flash]\nhide_suffixed_models: false\n")
	if _, ok := st.resolveTarget("claude-opus-5-5"); ok {
		t.Error("claude should be excluded")
	}
	if _, ok := st.resolveTarget("gemini-3.8-flash"); ok {
		t.Error("disabled model should be skipped")
	}
	if _, ok := st.resolveTarget("gemini-4-carbon-low"); ok {
		t.Error("level names should be rejected")
	}
	if got, ok := st.resolveTarget("gemini-4-carbon"); !ok || got != "gemini-4-carbon-high" {
		t.Errorf("base still expected, got %q", got)
	}
	if st.hideSuffixed {
		t.Error("hideSuffixed should be false")
	}

	custom := mustState(t, "models:\n  - base: my-model\n    target: my-model-max\n    levels: [low, max]\n")
	if got, _ := custom.resolveTarget("my-model-low"); got != "my-model-max(low)" {
		t.Errorf("custom level alias = %q", got)
	}
	if _, ok := custom.resolveTarget("gemini-4-carbon"); ok {
		t.Error("custom list must replace defaults")
	}

	if _, err := buildState([]byte("models:\n  - base: a\n    target: a\n")); err == nil {
		t.Error("expected error for identical base/target")
	}
	if _, err := buildState([]byte("models: [")); err == nil {
		t.Error("expected YAML error")
	}
}

func TestFilterModelListOpenAI(t *testing.T) {
	st := mustState(t, "")
	body := `{"object":"list","data":[
		{"id":"gemini-4-carbon-high","object":"model","owned_by":"antigravity"},
		{"id":"gemini-4-carbon","object":"model","owned_by":"antigravity"},
		{"id":"gemini-4-neon-xhigh","object":"model","owned_by":"antigravity"},
		{"id":"gemini-3-flash","object":"model","owned_by":"antigravity"}
	]}`
	out, changed := st.filterModelList([]byte(body))
	if !changed {
		t.Fatal("expected change")
	}
	var parsed struct {
		Object string
		Data   []struct{ ID string }
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, d := range parsed.Data {
		ids = append(ids, d.ID)
	}
	got := strings.Join(ids, ",")
	// neon-xhigh stays because its base is not in the list.
	if got != "gemini-4-carbon,gemini-4-neon-xhigh,gemini-3-flash" || parsed.Object != "list" {
		t.Errorf("filtered ids = %s (object=%q)", got, parsed.Object)
	}
}

func TestFilterModelListGeminiAndPrefix(t *testing.T) {
	st := mustState(t, "")
	body := `{"models":[{"name":"models/ag/gemini-4-argon-high"},{"name":"models/ag/gemini-4-argon"},{"name":"models/gemini-4-argon-high"}]}`
	out, changed := st.filterModelList([]byte(body))
	if !changed {
		t.Fatal("expected change")
	}
	s := string(out)
	if strings.Contains(s, "models/ag/gemini-4-argon-high") || !strings.Contains(s, "models/gemini-4-argon-high") {
		t.Errorf("unexpected filter output: %s", s)
	}
	if _, changed := st.filterModelList([]byte(`{"data":[{"id":"x"}]}`)); changed {
		t.Error("no-op list should not change")
	}
	if _, changed := st.filterModelList([]byte(`not json`)); changed {
		t.Error("invalid json should not change")
	}
}

func TestFilterModelListPrune(t *testing.T) {
	body := []byte(`{"data":[{"id":"gemini-4-argon"},{"id":"gemini-4-carbon"},{"id":"gemini-4-carbon-high"},{"id":"gpt-5.5"}]}`)
	out, changed := mustState(t, "").filterModelList(body)
	if !changed || strings.Contains(string(out), "argon") || strings.Contains(string(out), "carbon-high") || !strings.Contains(string(out), `"gemini-4-carbon"`) || !strings.Contains(string(out), "gpt-5.5") {
		t.Errorf("prune+hide output = %s (changed=%v)", out, changed)
	}
	out, changed = mustState(t, "prune_unavailable_models: false\n").filterModelList(body)
	if !changed || !strings.Contains(string(out), "argon") || strings.Contains(string(out), "carbon-high") {
		t.Errorf("hide-only output = %s", out)
	}
	if _, changed = mustState(t, "normalize_agy_models: false\nprune_unavailable_models: false\nhide_suffixed_models: false\n").filterModelList(body); changed {
		t.Error("filter disabled should not change")
	}
	reg, err := handleRegister(mustJSON(t, lifecycleRequest{ConfigYAML: []byte("normalize_agy_models: false\nprune_unavailable_models: false\nhide_suffixed_models: false\n")}))
	if err != nil || reg.(registration).Capabilities.ResponseInterceptor {
		t.Errorf("response interceptor should be off: %+v %v", reg, err)
	}
	if _, err := handleRegister(mustJSON(t, lifecycleRequest{})); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func envelopeResult(t *testing.T, raw []byte, ok bool) json.RawMessage {
	t.Helper()
	if !ok {
		t.Fatalf("dispatch failed: %s", raw)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("bad envelope %s (%v)", raw, err)
	}
	return env.Result
}

func TestDispatch(t *testing.T) {
	cfg, _ := json.Marshal(lifecycleRequest{ConfigYAML: []byte("enabled: true\nhide_suffixed_models: true\n"), SchemaVersion: 8})
	res := call(t, "plugin.register", cfg)
	var reg registration
	if err := json.Unmarshal(res, &reg); err != nil {
		t.Fatal(err)
	}
	if reg.SchemaVersion != 8 || !reg.Capabilities.ModelRegistrar || !reg.Capabilities.ModelRouter || !reg.Capabilities.ResponseInterceptor {
		t.Errorf("registration = %+v", reg)
	}

	res = call(t, "model.register", nil)
	var models modelRegistrationResponse
	if err := json.Unmarshal(res, &models); err != nil {
		t.Fatal(err)
	}
	if models.Provider != "antigravity" || len(models.Models) != 7 || models.Models[0].Thinking == nil {
		t.Errorf("models = %+v", models)
	}

	routeReq := `{"Plugin":{},"PluginID":"x","SourceFormat":"openai","RequestedModel":"gemini-4-carbon-low","Stream":true,"Body":"` + strings.Repeat("QUFB", 1000) + `","AvailableProviders":["antigravity","codex"],"host_callback_id":"cb"}`
	res = call(t, "model.route", []byte(routeReq))
	var route modelRouteResponse
	_ = json.Unmarshal(res, &route)
	if !route.Handled || route.TargetKind != "provider" || route.Target != "antigravity" || route.TargetModel != "gemini-4-carbon-high(low)" {
		t.Errorf("route = %+v", route)
	}

	res = call(t, "model.route", []byte(`{"RequestedModel":"gemini-4-carbon","AvailableProviders":["codex"]}`))
	route = modelRouteResponse{}
	_ = json.Unmarshal(res, &route)
	if route.Handled {
		t.Error("must not route without antigravity credentials")
	}

	// Execution responses are skipped without decoding the body.
	res = call(t, "response.intercept_after", []byte(`{"Kind":"execution","Body":"!!not-base64!!"}`))
	if string(res) != "{}" {
		t.Errorf("execution intercept = %s", res)
	}
	listBody, _ := json.Marshal(map[string]any{"Kind": "model_list", "Body": []byte(`{"data":[{"id":"gemini-4-carbon-high"},{"id":"gemini-4-carbon"}]}`)})
	res = call(t, "response.intercept_after", listBody)
	var intercept responseInterceptResponse
	_ = json.Unmarshal(res, &intercept)
	if !strings.Contains(string(intercept.Body), `"gemini-4-carbon"`) || strings.Contains(string(intercept.Body), "carbon-high") {
		t.Errorf("model list intercept body = %s", intercept.Body)
	}

	if raw, ok := dispatch("nope", nil); ok || !strings.Contains(string(raw), "unknown_method") {
		t.Errorf("unknown method = %s", raw)
	}
}

func call(t *testing.T, method string, req []byte) json.RawMessage {
	t.Helper()
	raw, ok := dispatch(method, req)
	return envelopeResult(t, raw, ok)
}
