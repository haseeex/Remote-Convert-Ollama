package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeWorldBook(t *testing.T) {
	in := WorldBookConfig{
		Enable: true,
		Books: []WorldBook{
			{
				Name: "  MyBook  ",
				Entries: []WorldBookEntry{
					{
						Name:         "  entry  ",
						Keys:         []string{"A, B", "b", "  ", "C"},
						Role:         "unknown",
						Position:     "after_system",
						Depth:        -3,
						Probability:  0,
						Order:        5,
						Group:        " g ",
						Selective:    true,
						SelectiveLogic: 9,
					},
				},
			},
			{Name: "MyBook"},
		},
	}
	out := normalizeWorldBook(in)
	if !out.Enable {
		t.Fatal("Enable should be preserved")
	}
	if out.ScanDepth != wbDefaultScanDepth {
		t.Errorf("ScanDepth = %d, want default %d", out.ScanDepth, wbDefaultScanDepth)
	}
	if len(out.Books) != 2 || out.Books[0].Name != "MyBook" || out.Books[1].Name != "MyBook (2)" {
		t.Fatalf("book names = %+v", out.Books)
	}
	e := out.Books[0].Entries[0]
	if want := []string{"A", "B", "b", "C"}; !reflect.DeepEqual(e.Keys, want) {
		t.Errorf("Keys = %#v, want %#v", e.Keys, want)
	}
	if e.Name != "entry" {
		t.Errorf("Name = %q", e.Name)
	}
	if e.Role != "system" {
		t.Errorf("Role = %q, want system", e.Role)
	}
	if e.Position != cpPosBeforeHistory {
		t.Errorf("Position = %q, want before_history", e.Position)
	}
	if e.Depth != 0 {
		t.Errorf("Depth = %d, want 0", e.Depth)
	}
	if e.Probability != 100 {
		t.Errorf("Probability = %d, want 100", e.Probability)
	}
	if e.SelectiveLogic != 0 {
		t.Errorf("SelectiveLogic = %d, want 0", e.SelectiveLogic)
	}
	if e.Group != "g" {
		t.Errorf("Group = %q, want g", e.Group)
	}
}

func TestWorldBookKeywordHit(t *testing.T) {
	tests := []struct {
		name          string
		text, key     string
		caseSensitive bool
		wholeWord     bool
		want          bool
	}{
		{"simple", "Hello World", "world", false, false, true},
		{"case sensitive miss", "Hello World", "world", true, false, false},
		{"case sensitive hit", "Hello World", "World", true, false, true},
		{"whole word hit", "the cat sat", "cat", false, true, true},
		{"whole word miss inside word", "concatenate", "cat", false, true, false},
		{"whole word punctuation", "cat, dog", "cat", false, true, true},
		{"whole word chinese", "我喜欢机器人", "机器人", false, true, true},
		{"whole word chinese adjacent ascii", "机器人abc", "机器人", false, true, false},
		{"empty key", "text", "", false, false, false},
	}
	for _, tt := range tests {
		if got := worldBookKeywordHit(tt.text, tt.key, tt.caseSensitive, tt.wholeWord); got != tt.want {
			t.Errorf("%s: worldBookKeywordHit(%q, %q, %v, %v) = %v, want %v", tt.name, tt.text, tt.key, tt.caseSensitive, tt.wholeWord, got, tt.want)
		}
	}
}

func TestWorldBookEntryTriggeredSelectiveLogic(t *testing.T) {
	text := "alpha beta gamma"
	base := WorldBookEntry{Enable: true, Keys: []string{"alpha"}, SecondaryKeys: []string{"beta", "delta"}, Selective: true}

	tests := []struct {
		logic int
		want  bool
	}{
		{0, true},  // AND ANY: beta hit
		{1, true},  // NOT ALL: beta hit, delta miss -> not all
		{2, false}, // NOT ANY: beta hit -> false
		{3, false}, // AND ALL: delta miss -> false
	}
	for _, tt := range tests {
		e := base
		e.SelectiveLogic = tt.logic
		if got := worldBookEntryTriggered(e, text); got != tt.want {
			t.Errorf("logic=%d: triggered = %v, want %v", tt.logic, got, tt.want)
		}
	}

	// 主关键词未命中时，任何逻辑都不触发
	e := base
	e.Keys = []string{"zzz"}
	if worldBookEntryTriggered(e, text) {
		t.Error("entry should not trigger when primary key misses")
	}

	// 常驻条目忽略关键词
	c := WorldBookEntry{Enable: true, Constant: true, Keys: []string{"zzz"}, Content: "always"}
	if !worldBookEntryTriggered(c, text) {
		t.Error("constant entry should always trigger")
	}

	// Selective 但未填次要关键词：主关键词命中即可
	s := WorldBookEntry{Enable: true, Keys: []string{"alpha"}, Selective: true}
	if !worldBookEntryTriggered(s, text) {
		t.Error("selective entry without secondary keys should trigger on primary hit")
	}
}

func TestCollectWorldBookEntriesOrderAndConstants(t *testing.T) {
	books := []WorldBook{{
		Name:   "book",
		Enable: true,
		Entries: []WorldBookEntry{
			{Enable: true, Name: "low", Content: "LOW", Order: 1, Constant: true},
			{Enable: true, Name: "high", Content: "HIGH", Order: 10, Constant: true},
			{Enable: false, Name: "off", Content: "OFF", Constant: true},
		},
	}}

	cands := collectWorldBookEntries(books, "hello", false, 0)
	var names []string
	for _, c := range cands {
		names = append(names, c.entry.Name)
	}
	if want := []string{"high", "low"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("activated order = %#v, want %#v", names, want)
	}
}

func TestCollectWorldBookEntriesRecursionAndExclude(t *testing.T) {
	books := []WorldBook{{
		Name:   "book",
		Enable: true,
		Entries: []WorldBookEntry{
			{Enable: true, Name: "first", Keys: []string{"start"}, Content: "contains second-trigger", Order: 2},
			{Enable: true, Name: "second", Keys: []string{"second-trigger"}, Content: "SECOND", Order: 1},
			{Enable: true, Name: "excluded", Keys: []string{"second-trigger"}, Content: "EXCLUDED", ExcludeRecursion: true},
		},
	}}

	// 不开启递归：只触发 first
	cands := collectWorldBookEntries(books, "start here", false, 0)
	if len(cands) != 1 || cands[0].entry.Name != "first" {
		t.Fatalf("recursion off: got %+v", cands)
	}

	// 开启递归：first 的内容触发 second，excluded 不被递归触发
	cands = collectWorldBookEntries(books, "start here", true, 0)
	names := map[string]bool{}
	for _, c := range cands {
		names[c.entry.Name] = true
	}
	if !names["first"] || !names["second"] || names["excluded"] {
		t.Fatalf("recursion on: names = %v", names)
	}
}

func TestCollectWorldBookEntriesGroupExclusive(t *testing.T) {
	books := []WorldBook{{
		Name:   "book",
		Enable: true,
		Entries: []WorldBookEntry{
			{Enable: true, Name: "a", Keys: []string{"hit"}, Content: "A", Group: "g1", Order: 1},
			{Enable: true, Name: "b", Keys: []string{"hit"}, Content: "B", Group: "g1", Order: 1},
			{Enable: true, Name: "c", Keys: []string{"hit"}, Content: "C", Group: "g2", Order: 1},
		},
	}}
	for i := 0; i < 20; i++ {
		cands := collectWorldBookEntries(books, "hit", false, 0)
		if len(cands) != 2 {
			t.Fatalf("group exclusive: got %d candidates, want 2", len(cands))
		}
		g1 := 0
		for _, c := range cands {
			if c.entry.Group == "g1" {
				g1++
			}
		}
		if g1 != 1 {
			t.Fatalf("group g1 keeper count = %d, want 1", g1)
		}
	}
}

func TestCollectWorldBookEntriesMaxTokens(t *testing.T) {
	books := []WorldBook{{
		Name:   "book",
		Enable: true,
		Entries: []WorldBookEntry{
			{Enable: true, Name: "huge", Content: strings.Repeat("字", 200), Order: 10, Constant: true},
			{Enable: true, Name: "small", Content: "small", Order: 1, Constant: true},
		},
	}}
	cands := collectWorldBookEntries(books, "text", false, 50)
	if len(cands) != 1 || cands[0].entry.Name != "small" {
		t.Fatalf("budget: got %+v", cands)
	}
}

func TestApplyWorldBookOpenAIMessages(t *testing.T) {
	old := cfg.WorldBook
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.WorldBook = old
		cfg.ModelDetailedSettings = oldDetails
	}()
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m": {AllowWorldBook: true}}

	cfg.WorldBook = WorldBookConfig{
		Enable:    true,
		ScanDepth: 4,
		Books: []WorldBook{{
			Name:   "lore",
			Enable: true,
			Entries: []WorldBookEntry{
				{Enable: true, Name: "keyword", Keys: []string{"dragon"}, Content: "DRAGON LORE", Role: "system", Position: cpPosBeforeHistory},
				{Enable: true, Name: "constant", Constant: true, Content: "ALWAYS", Role: "system", Position: cpPosAfterHistory},
				{Enable: true, Name: "unmatched", Keys: []string{"dragon"}, Content: "UNMATCHED", Role: "system", Position: cpPosBeforeHistory, Order: 100, Group: ""},
			},
		}},
	}
	// 用另一个关键词避免 unmatched 命中：把它的关键词改为不存在的词
	cfg.WorldBook.Books[0].Entries[2].Keys = []string{"nonexistent"}

	body := []byte(`{"model":"m","messages":[{"role":"system","content":"SYSTEM"},{"role":"user","content":"tell me about the Dragon"}]}`)
	out, changed := applyWorldBook(body, "/v1/chat/completions", "m")
	if !changed {
		t.Fatal("expected world book to modify request")
	}
	var req struct {
		Messages []map[string]interface{} `json:"messages"`
	}
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var got []string
	for _, m := range req.Messages {
		got = append(got, m["content"].(string))
	}
	want := []string{"SYSTEM", "DRAGON LORE", "tell me about the Dragon", "ALWAYS"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %#v, want %#v", got, want)
	}
}

func TestApplyWorldBookScanDepthLimits(t *testing.T) {
	old := cfg.WorldBook
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.WorldBook = old
		cfg.ModelDetailedSettings = oldDetails
	}()
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m": {AllowWorldBook: true}}

	cfg.WorldBook = WorldBookConfig{
		Enable:    true,
		ScanDepth: 1,
		Books: []WorldBook{{
			Name:   "lore",
			Enable: true,
			Entries: []WorldBookEntry{
				{Enable: true, Name: "old", Keys: []string{"dragon"}, Content: "OLD", Position: cpPosAfterHistory},
			},
		}},
	}
	// 关键词只出现在较早的消息中，扫描深度 1 不应命中
	body := []byte(`{"messages":[{"role":"user","content":"dragon"},{"role":"assistant","content":"ok"},{"role":"user","content":"hello"}]}`)
	if out, changed := applyWorldBook(body, "/v1/chat/completions", "m"); changed {
		t.Fatalf("expected no change, got %s", out)
	}
}

func TestApplyWorldBookDepthAndAnthropic(t *testing.T) {
	old := cfg.WorldBook
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.WorldBook = old
		cfg.ModelDetailedSettings = oldDetails
	}()
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m": {AllowWorldBook: true}}

	cfg.WorldBook = WorldBookConfig{
		Enable:    true,
		ScanDepth: 2,
		Books: []WorldBook{{
			Name:   "lore",
			Enable: true,
			Entries: []WorldBookEntry{
				{Enable: true, Keys: []string{"dragon"}, Content: "DEEP", Position: cpPosDepth, Depth: 1, Role: "system"},
			},
		}},
	}

	// OpenAI: depth=1 → 插到最后一条消息之前
	body := []byte(`{"messages":[{"role":"user","content":"dragon"},{"role":"assistant","content":"reply"}]}`)
	out, changed := applyWorldBook(body, "/v1/chat/completions", "m")
	if !changed {
		t.Fatal("expected change")
	}
	var req struct {
		Messages []map[string]interface{} `json:"messages"`
	}
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, m := range req.Messages {
		roles = append(roles, m["role"].(string))
	}
	if want := []string{"user", "system", "assistant"}; !reflect.DeepEqual(roles, want) {
		t.Fatalf("roles = %#v, want %#v", roles, want)
	}

	// Anthropic: system 条目合并进顶层 system
	abody := []byte(`{"model":"claude","system":"BASE","messages":[{"role":"user","content":"dragon"}]}`)
	aout, achanged := applyWorldBook(abody, "/v1/messages", "m")
	if !achanged {
		t.Fatal("expected anthropic change")
	}
	var areq map[string]interface{}
	if err := json.Unmarshal(aout, &areq); err != nil {
		t.Fatal(err)
	}
	sys, _ := areq["system"].(string)
	if !strings.Contains(sys, "BASE") || !strings.Contains(sys, "DEEP") {
		t.Fatalf("anthropic system = %q", sys)
	}

	// Ollama prompt
	pbody := []byte(`{"prompt":"CURRENT dragon"}`)
	pout, pchanged := applyWorldBook(pbody, "/api/generate", "m")
	if !pchanged {
		t.Fatal("expected prompt change")
	}
	var preq map[string]interface{}
	if err := json.Unmarshal(pout, &preq); err != nil {
		t.Fatal(err)
	}
	if got := preq["prompt"].(string); !strings.Contains(got, "DEEP") || !strings.Contains(got, "CURRENT dragon") {
		t.Fatalf("prompt = %q", got)
	}
}

func TestApplyWorldBookDisabled(t *testing.T) {
	old := cfg.WorldBook
	oldDetails := cfg.ModelDetailedSettings
	defer func() {
		cfg.WorldBook = old
		cfg.ModelDetailedSettings = oldDetails
	}()
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{"m": {AllowWorldBook: true}}

	cfg.WorldBook = WorldBookConfig{
		Enable: false,
		Books: []WorldBook{{
			Name:   "lore",
			Enable: true,
			Entries: []WorldBookEntry{
				{Enable: true, Constant: true, Content: "ALWAYS", Position: cpPosAfterHistory},
			},
		}},
	}
	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	if out, changed := applyWorldBook(body, "/v1/chat/completions", "m"); changed {
		t.Fatalf("disabled world book should not modify request: %s", out)
	}
}

func TestWorldBooksForModelGateAndBindingPriority(t *testing.T) {
	oldWB, oldDetails := cfg.WorldBook, cfg.ModelDetailedSettings
	defer func() {
		cfg.WorldBook = oldWB
		cfg.ModelDetailedSettings = oldDetails
	}()

	if got, want := normalizeBoundWorldBooks([]string{" a ", "", "b", "a"}), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeBoundWorldBooks = %#v, want %#v", got, want)
	}

	cfg.WorldBook = WorldBookConfig{
		Enable: true,
		Books: []WorldBook{
			{Name: "panel", Enable: true, Entries: []WorldBookEntry{{Enable: true, Constant: true, Content: "PANEL"}}},
			{Name: "bound", Enable: false, Entries: []WorldBookEntry{{Enable: true, Constant: true, Content: "BOUND"}}},
			{Name: "bound2", Enable: true, Entries: []WorldBookEntry{{Enable: true, Constant: true, Content: "BOUND2"}}},
		},
	}
	cfg.ModelDetailedSettings = map[string]ModelDetailedSetting{
		"off":     {AllowWorldBook: false, WorldBooks: []string{"bound"}},
		"on":      {AllowWorldBook: true},
		"bound":   {AllowWorldBook: true, WorldBooks: []string{"bound", "bound2"}},
		"missing": {AllowWorldBook: true, WorldBooks: []string{"not-exist"}},
	}

	names := func(model string) []string {
		var got []string
		for _, b := range worldBooksForModel(model) {
			got = append(got, b.Name)
		}
		return got
	}

	if got := names("off"); len(got) != 0 {
		t.Fatalf("allow=false model must not use world books, got %v", got)
	}
	if got := names("unconfigured"); len(got) != 0 {
		t.Fatalf("unconfigured model (default allow=false) must not use world books, got %v", got)
	}
	if got, want := names("on"), []string{"panel", "bound2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("allowed unbound model should use panel enabled books: got %v, want %v", got, want)
	}
	if got, want := names("bound"), []string{"bound", "bound2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("bound model should use bound books over panel: got %v, want %v", got, want)
	}
	if got, want := names("missing"), []string{"panel", "bound2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing bound books should fall back to panel: got %v, want %v", got, want)
	}

	// 面板总开关关闭：未绑定模型回退面板无结果，绑定模型仍优先生效
	cfg.WorldBook.Enable = false
	if got := names("on"); len(got) != 0 {
		t.Fatalf("panel disabled: unbound model should not use world books, got %v", got)
	}
	if got, want := names("bound"), []string{"bound", "bound2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("panel disabled: model binding should still win, got %v, want %v", got, want)
	}
}
