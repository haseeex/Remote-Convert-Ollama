package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNormalizeChatPresetRelativePositionAliases(t *testing.T) {
	tests := map[string]string{
		"after_system":   "before_history",
		"bottom":         "after_history",
		"before_history": "before_history",
		"after_history":  "after_history",
	}
	for input, want := range tests {
		if got := normalizeChatPresetPos(input); got != want {
			t.Errorf("normalizeChatPresetPos(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestApplyChatPresetRelativeHistoryPositions(t *testing.T) {
	oldPreset := cfg.ChatPreset
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.ChatPreset = oldPreset
		cfg.ModelDetailedSettings = oldDetails
	}()

	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m1": {AllowChatPreset: true}}
	cfg.ChatPreset = ChatPresetConfig{
		Enable: true,
		Active: "relative",
		Presets: []ChatPreset{{
			Name: "relative",
			Entries: []ChatPresetEntry{
				{Enable: true, Role: "user", Content: "BEFORE", Position: "before_history"},
				{Enable: true, Role: "user", Content: "AFTER-1", Position: "after_history"},
				{Enable: true, Role: "assistant", Content: "AFTER-2", Position: "after_history"},
			},
		}},
	}

	body := []byte(`{"messages":[{"role":"system","content":"SYSTEM"},{"role":"user","content":"OLD"},{"role":"user","content":"CURRENT"}]}`)
	out, changed := applyChatPreset(body, "/v1/chat/completions", "m1")
	if !changed {
		t.Fatal("expected preset to modify request")
	}

	var req struct {
		Messages []map[string]interface{} `json:"messages"`
	}
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal modified request: %v", err)
	}

	var got []string
	for _, msg := range req.Messages {
		got = append(got, msg["content"].(string))
	}
	want := []string{"SYSTEM", "BEFORE", "OLD", "CURRENT", "AFTER-1", "AFTER-2"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("message content order = %#v, want %#v", got, want)
	}
}

func TestRenderChatPresetMacrosModelPlaceholders(t *testing.T) {
	oldCaps, oldDetails := cfg.Capabilities, cfg.ModelDetailedSettings
	oldCache, oldInit := modelMetaCache, modelMetaCacheInit
	defer func() {
		cfg.Capabilities = oldCaps
		cfg.ModelDetailedSettings = oldDetails
		modelMetaCache = oldCache
		modelMetaCacheInit = oldInit
	}()

	cfg.Capabilities = []string{"tools", "vision"}
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{}
	modelMetaCache = map[string]upstreamModelMeta{"m1": {ContextLength: 128000, MaxOutputTokens: 8192}}
	modelMetaCacheInit = true

	got := renderChatPresetMacros(
		"{{model}}|{{context_length}}|{{max_output_tokens}}|{{capabilities}}|{{vision}}|{{last_user}}",
		"m1", "hello")
	want := "m1|128000|8192|tools, vision|视觉为原生支持|hello"
	if got != want {
		t.Fatalf("renderChatPresetMacros = %q, want %q", got, want)
	}

	// 单花括号不参与替换：预设内容可能混有代码/JSON 等自由文本，避免误伤
	if got, want := renderChatPresetMacros("{model}/{context_length}/{capabilities}/{vision}/{date}", "m1", ""), "{model}/{context_length}/{capabilities}/{vision}/{date}"; got != want {
		t.Fatalf("single-brace text must stay literal, got %q", got)
	}

	// 无能力声明时：能力列表显示「无」，视觉说明为「不支持视觉」
	cfg.Capabilities = nil
	if got, want := renderChatPresetMacros("{{capabilities}}/{{vision}}", "m1", ""), "无/不支持视觉"; got != want {
		t.Fatalf("renderChatPresetMacros = %q, want %q", got, want)
	}

	// 配置了视觉代理时：视觉说明走代理文案
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m1": {VisionProxyModel: "gpt-4o"}}
	if got, want := renderChatPresetMacros("{{vision}}", "m1", ""), "不原生支持视觉，图片将由视觉代理模型 gpt-4o 识别"; got != want {
		t.Fatalf("renderChatPresetMacros = %q, want %q", got, want)
	}
}

func TestApplyChatPresetRelativeHistoryPositionsForGenerate(t *testing.T) {
	oldPreset := cfg.ChatPreset
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.ChatPreset = oldPreset
		cfg.ModelDetailedSettings = oldDetails
	}()

	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m1": {AllowChatPreset: true}}
	cfg.ChatPreset = ChatPresetConfig{
		Enable: true,
		Active: "relative",
		Presets: []ChatPreset{{
			Name: "relative",
			Entries: []ChatPresetEntry{
				{Enable: true, Role: "user", Content: "BEFORE", Position: "before_history"},
				{Enable: true, Role: "system", Content: "AFTER", Position: "after_history"},
			},
		}},
	}

	body := []byte(`{"prompt":"CURRENT"}`)
	out, changed := applyChatPreset(body, "/api/generate", "m1")
	if !changed {
		t.Fatal("expected preset to modify prompt")
	}
	var req map[string]interface{}
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal modified request: %v", err)
	}
	if got, want := req["prompt"], "BEFORE\n\nCURRENT\n\nAFTER"; got != want {
		t.Fatalf("prompt = %#v, want %#v", got, want)
	}
}

func TestChatPresetForModelGateAndBindingPriority(t *testing.T) {
	oldPreset, oldDetails := cfg.ChatPreset, cfg.ModelDetailedSettings
	defer func() {
		cfg.ChatPreset = oldPreset
		cfg.ModelDetailedSettings = oldDetails
	}()

	cfg.ChatPreset = ChatPresetConfig{
		Enable: true,
		Active: "panel",
		Presets: []ChatPreset{
			{Name: "panel", Entries: []ChatPresetEntry{{Enable: true, Role: "system", Content: "PANEL", Position: "before_history"}}},
			{Name: "bound", Entries: []ChatPresetEntry{{Enable: true, Role: "system", Content: "BOUND", Position: "before_history"}}},
		},
	}
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{
		"off":     {AllowChatPreset: false, ChatPreset: "bound"},
		"on":      {AllowChatPreset: true},
		"bound":   {AllowChatPreset: true, ChatPreset: "bound"},
		"missing": {AllowChatPreset: true, ChatPreset: "not-exist"},
	}

	inject := func(model string) string {
		body := []byte(`{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`)
		out, changed := applyChatPreset(body, "/v1/chat/completions", model)
		if !changed {
			return ""
		}
		var req struct {
			Messages []map[string]interface{} `json:"messages"`
		}
		if err := json.Unmarshal(out, &req); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, m := range req.Messages {
			if c, _ := m["content"].(string); c == "PANEL" || c == "BOUND" {
				return c
			}
		}
		return ""
	}

	if got := inject("off"); got != "" {
		t.Fatalf("allow=false model must not use chat preset, got %q", got)
	}
	if got := inject("unconfigured"); got != "" {
		t.Fatalf("unconfigured model (default allow=false) must not use chat preset, got %q", got)
	}
	if got := inject("on"); got != "PANEL" {
		t.Fatalf("allowed unbound model should use panel preset, got %q", got)
	}
	if got := inject("bound"); got != "BOUND" {
		t.Fatalf("bound model should use bound preset over panel, got %q", got)
	}
	if got := inject("missing"); got != "PANEL" {
		t.Fatalf("missing bound preset should fall back to panel, got %q", got)
	}

	cfg.ChatPreset.Enable = false
	if got := inject("on"); got != "" {
		t.Fatalf("panel disabled: unbound model should not use preset, got %q", got)
	}
	if got := inject("bound"); got != "BOUND" {
		t.Fatalf("panel disabled: model binding should still win, got %q", got)
	}
}
