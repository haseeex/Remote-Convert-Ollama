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
	defer func() { cfg.ChatPreset = oldPreset }()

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
	out, changed := applyChatPreset(body, "/v1/chat/completions")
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

func TestApplyChatPresetRelativeHistoryPositionsForGenerate(t *testing.T) {
	oldPreset := cfg.ChatPreset
	defer func() { cfg.ChatPreset = oldPreset }()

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
	out, changed := applyChatPreset(body, "/api/generate")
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
