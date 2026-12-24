/*
接口提供的字段兼容性优先适配 Visual Studio Code Copilot Chat
https://github.com/microsoft/vscode-copilot-chat/blob/main/src/extension/byok/vscode-node/ollamaProvider.ts#L137C2-L137C124
Ollama 官方文档关于思考模式的说明
https://docs.ollama.com/capabilities/thinking
*/
package main

import (
	"bufio"
	"bytes"
	"container/list"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math/big"
	mrand "math/rand"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

type ModelDetailedSetting struct {
	ContextLength   int64    `json:"ContextLength"`
	MaxOutputTokens int64    `json:"MaxOutputTokens"`
	Capabilities    []string `json:"Capabilities,omitempty"`
	// VisionProxyModel 视觉代理模型：主模型不支持图片时，指定一个支持视觉的上游模型 ID，
	// 收到图片请求时先用它识别图片，再把识别文本合并进主模型请求（图片本身不再转发给主模型）
	VisionProxyModel string `json:"VisionProxyModel,omitempty"`
	// VisionProxyPrompt 视觉代理自定义提示词：帮助代理模型更好地识别图片（可留空使用默认提示词）
	VisionProxyPrompt string `json:"VisionProxyPrompt,omitempty"`
	// VisionImageQuality 本模型图片质量配置：优先于全局 VisionImageQuality（留空=使用全局）
	VisionImageQuality *VisionQuality `json:"VisionImageQuality,omitempty"`
	// GifNormalize 本模型是否把 GIF 动图转换为 PNG 首帧再转发给主模型（部分上游不接受 GIF）
	// 三态：nil=跟随全局 Config.GifNormalize（默认关闭）/ true=开启 / false=关闭
	GifNormalize *bool `json:"GifNormalize,omitempty"`
	// AllowChatPreset 是否允许该模型使用聊天预设（默认关闭）。
	// 关闭时该模型不会使用任何聊天预设（模型绑定与聊天预设面板均不生效）。
	AllowChatPreset bool `json:"AllowChatPreset,omitempty"`
	// ChatPreset 模型绑定的聊天预设名（空=未绑定，使用聊天预设面板当前激活的预设）。
	// 仅在 AllowChatPreset=true 时生效；优先级：模型绑定 > 聊天预设面板。
	ChatPreset string `json:"ChatPreset,omitempty"`
	// AllowWorldBook 是否允许该模型使用世界书（默认关闭）。
	// 关闭时该模型不会使用任何世界书（模型绑定与世界书面板均不生效）。
	AllowWorldBook bool `json:"AllowWorldBook,omitempty"`
	// WorldBooks 模型绑定的世界书列表（空=未绑定，使用世界书面板中启用的世界书）。
	// 仅在 AllowWorldBook=true 时生效；优先级：模型绑定 > 世界书面板。
	WorldBooks []string `json:"WorldBooks,omitempty"`
}

// PromptReplaceRule 定义客户端请求提示词原文替换规则
type PromptReplaceRule struct {
	Enable  bool   `json:"enable"`
	Mode    string `json:"mode,omitempty"`  // 替换模式枚举：normal=普通替换（默认）/ whole=匹配整段替换 / force=强制替换
	Index   *int   `json:"index,omitempty"` // 消息索引（nil=未指定, 0=第1条），与 role 配合使用
	Role    string `json:"role,omitempty"`  // 按角色定位（如 "system"）
	Prompt  string `json:"prompt"`
	Replace string `json:"replace"`
}

// ChatPresetEntry 聊天预设条目（类似 SillyTavern 提示词管理器中的一条 prompt）
type ChatPresetEntry struct {
	Enable   bool   `json:"Enable"`          // 是否启用该条目
	Name     string `json:"Name,omitempty"`  // 条目名称（仅用于页面显示与日志）
	Role     string `json:"Role"`            // 角色：system / user / assistant（prefill 固定 assistant）
	Content  string `json:"Content"`         // 内容，支持占位符 {{model}} {{date}} {{time}} {{datetime}} {{last_user}} {{context_length}} {{max_output_tokens}} {{capabilities}} {{vision}}
	Position string `json:"Position"`        // 位置：start=最前 / before_history=聊天历史之前 / after_history=聊天历史之后 / depth=聊天内深度 / prefill=预填充
	Depth    int    `json:"Depth,omitempty"` // 聊天内深度（Position=depth 时生效：0=最后一条之后，1=最后一条之前，依次类推）
	Merge    bool   `json:"Merge,omitempty"` // true=合并到相邻同角色消息（prefill 合并到末尾 assistant 消息），false=新建消息
}

// ChatPreset 聊天预设（类似 SillyTavern 的 Chat Completion 预设）
type ChatPreset struct {
	Name    string            `json:"Name"`    // 预设名（唯一）
	Entries []ChatPresetEntry `json:"Entries"` // 条目列表（按顺序执行/插入）
}

// ChatPresetConfig 聊天预设配置：总开关 + 激活预设 + 预设库
type ChatPresetConfig struct {
	Enable  bool         `json:"Enable"`            // 总开关
	Active  string       `json:"Active,omitempty"`  // 当前激活的预设名（空=使用第一个预设）
	Presets []ChatPreset `json:"Presets,omitempty"` // 预设列表
}

// 聊天预设条目位置枚举
const (
	cpPosStart         = "start"          // messages 最前
	cpPosBeforeHistory = "before_history" // 领先 system 消息之后、聊天历史之前
	cpPosAfterHistory  = "after_history"  // 聊天历史之后（messages 末尾）
	cpPosAfterSystem   = "after_system"   // 兼容旧值：before_history
	cpPosBottom        = "bottom"         // 兼容旧值：after_history
	cpPosDepth         = "depth"          // 聊天内深度（从末尾往前数 Depth 条）
	cpPosPrefill       = "prefill"        // 预填充：末尾 assistant 消息（模型接着续写；工具调用轮次自动跳过）
)

const (
	cpMaxPresets          = 50
	cpMaxEntriesPerPreset = 200
)

// normalizeChatPresetRole 规范化条目角色，未知值回退为 system
func normalizeChatPresetRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "system":
		return "system"
	case "user":
		return "user"
	case "assistant":
		return "assistant"
	}
	return "system"
}

// normalizeChatPresetPos 规范化条目位置，并兼容旧版位置名称
func normalizeChatPresetPos(pos string) string {
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case cpPosStart:
		return cpPosStart
	case cpPosBeforeHistory, cpPosAfterSystem:
		return cpPosBeforeHistory
	case cpPosAfterHistory, cpPosBottom:
		return cpPosAfterHistory
	case cpPosDepth:
		return cpPosDepth
	case cpPosPrefill:
		return cpPosPrefill
	}
	return cpPosAfterHistory
}

// normalizeChatPreset 规范化聊天预设配置：清理名称、重名去重、枚举回退、数量上限
func normalizeChatPreset(cp ChatPresetConfig) ChatPresetConfig {
	out := ChatPresetConfig{Enable: cp.Enable}
	seen := map[string]bool{}
	for _, p := range cp.Presets {
		if len(out.Presets) >= cpMaxPresets {
			break
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		if seen[name] {
			base := name
			for i := 2; ; i++ {
				cand := fmt.Sprintf("%s (%d)", base, i)
				if !seen[cand] {
					name = cand
					break
				}
			}
		}
		seen[name] = true
		np := ChatPreset{Name: name, Entries: []ChatPresetEntry{}}
		for _, e := range p.Entries {
			if len(np.Entries) >= cpMaxEntriesPerPreset {
				break
			}
			e.Name = strings.TrimSpace(e.Name)
			e.Role = normalizeChatPresetRole(e.Role)
			e.Position = normalizeChatPresetPos(e.Position)
			if e.Position == cpPosPrefill {
				e.Role = "assistant"
			}
			if e.Depth < 0 {
				e.Depth = 0
			}
			np.Entries = append(np.Entries, e)
		}
		out.Presets = append(out.Presets, np)
	}
	active := strings.TrimSpace(cp.Active)
	found := false
	for _, p := range out.Presets {
		if p.Name == active {
			found = true
			break
		}
	}
	if !found {
		active = ""
		if len(out.Presets) > 0 {
			active = out.Presets[0].Name
		}
	}
	out.Active = active
	return out
}

// activeChatPreset 返回聊天预设面板中当前生效的聊天预设；总开关关闭或预设库为空时返回 nil
func activeChatPreset() *ChatPreset {
	if !cfg.ChatPreset.Enable || len(cfg.ChatPreset.Presets) == 0 {
		return nil
	}
	active := strings.TrimSpace(cfg.ChatPreset.Active)
	if active != "" {
		for i := range cfg.ChatPreset.Presets {
			if cfg.ChatPreset.Presets[i].Name == active {
				return &cfg.ChatPreset.Presets[i]
			}
		}
	}
	return &cfg.ChatPreset.Presets[0]
}

// chatPresetForModel 返回指定模型最终生效的聊天预设：
//  1. 模型未开启「允许使用聊天预设」（默认关闭）→ nil，不使用任何聊天预设
//  2. 模型绑定的聊天预设存在 → 使用绑定预设（优先级高于聊天预设面板）
//  3. 未绑定或绑定的预设不存在 → 回退到聊天预设面板当前激活的预设
func chatPresetForModel(modelID string) *ChatPreset {
	setting, ok := cfg.ModelDetailedSettings[modelID]
	if !ok || !setting.AllowChatPreset {
		return nil
	}
	if bound := strings.TrimSpace(setting.ChatPreset); bound != "" {
		for i := range cfg.ChatPreset.Presets {
			if cfg.ChatPreset.Presets[i].Name == bound {
				return &cfg.ChatPreset.Presets[i]
			}
		}
		fmt.Printf("⚠️ 模型 [%s] 绑定的聊天预设 [%s] 不存在，回退到聊天预设面板设置\n", modelID, bound)
	}
	return activeChatPreset()
}

// WorldBookEntry 世界书条目（类似 SillyTavern 的 World Info / Lorebook 条目）
type WorldBookEntry struct {
	Enable           bool     `json:"Enable"`                     // 是否启用该条目
	Name             string   `json:"Name,omitempty"`             // 条目名称（显示与日志用）
	Keys             []string `json:"Keys,omitempty"`             // 主关键词：任一命中即触发（Constant=true 时忽略）
	SecondaryKeys    []string `json:"SecondaryKeys,omitempty"`    // 次要关键词：Selective=true 时参与判定
	Selective        bool     `json:"Selective,omitempty"`        // 是否启用次要关键词判定
	SelectiveLogic   int      `json:"SelectiveLogic,omitempty"`   // 0=AND ANY / 1=NOT ALL / 2=NOT ANY / 3=AND ALL
	Constant         bool     `json:"Constant,omitempty"`         // 常驻条目：始终触发（不检查关键词）
	Content          string   `json:"Content"`                    // 注入内容（支持占位符）
	Role             string   `json:"Role,omitempty"`             // 注入角色：system / user / assistant（默认 system）
	Position         string   `json:"Position,omitempty"`         // 位置：start / before_history / after_history / depth
	Depth            int      `json:"Depth,omitempty"`            // Position=depth 时的深度（0=最后一条之后）
	Order            int      `json:"Order,omitempty"`            // 同位置排序：数值大的先插入
	Probability      int      `json:"Probability,omitempty"`      // 触发概率 1-100（0 视为 100）
	CaseSensitive    bool     `json:"CaseSensitive,omitempty"`    // 关键词大小写敏感
	MatchWholeWords  bool     `json:"MatchWholeWords,omitempty"`  // 整词匹配（前后不能是字母/数字）
	Group            string   `json:"Group,omitempty"`            // 互斥分组：同组同时命中只随机保留一条
	ExcludeRecursion bool     `json:"ExcludeRecursion,omitempty"` // 不允许被其它条目的内容递归触发
}

// WorldBook 世界书（一本书 = 一组条目）
type WorldBook struct {
	Enable  bool             `json:"Enable"`            // 是否启用该世界书
	Name    string           `json:"Name"`              // 世界书名（唯一）
	Entries []WorldBookEntry `json:"Entries,omitempty"` // 条目列表
}

// WorldBookConfig 世界书配置：总开关 + 全局扫描参数 + 世界书库
type WorldBookConfig struct {
	Enable    bool        `json:"Enable"`              // 总开关
	ScanDepth int         `json:"ScanDepth,omitempty"` // 扫描最近 N 条消息（0=默认 4，上限 50）
	MaxTokens int         `json:"MaxTokens,omitempty"` // 触发内容总 token 预算（0=不限制）
	Recursion bool        `json:"Recursion,omitempty"` // 递归触发：已触发条目的内容可再触发其它条目
	Books     []WorldBook `json:"Books,omitempty"`     // 世界书列表
}

// 世界书常量
const (
	wbMaxBooks          = 50
	wbMaxEntriesPerBook = 1000
	wbDefaultScanDepth  = 4
	wbMaxScanDepth      = 50
	wbRecursionRounds   = 4 // 递归触发最大轮数
)

// normalizeWorldBookKeywords 规范化关键词列表：支持单个元素内逗号分隔、清理空白、去重保持顺序
func normalizeWorldBookKeywords(keys []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range keys {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r'
		}) {
			k := strings.TrimSpace(part)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// normalizeWorldBookPos 规范化世界书条目位置（不支持 prefill；旧值 after_system/bottom 兼容）
func normalizeWorldBookPos(pos string) string {
	switch strings.ToLower(strings.TrimSpace(pos)) {
	case cpPosStart:
		return cpPosStart
	case cpPosBeforeHistory, cpPosAfterSystem:
		return cpPosBeforeHistory
	case cpPosAfterHistory, cpPosBottom, cpPosPrefill:
		return cpPosAfterHistory
	case cpPosDepth:
		return cpPosDepth
	}
	return cpPosBeforeHistory
}

// normalizeWorldBookEntry 规范化世界书条目：关键词/角色/位置/枚举/概率
func normalizeWorldBookEntry(e WorldBookEntry) WorldBookEntry {
	e.Name = strings.TrimSpace(e.Name)
	e.Keys = normalizeWorldBookKeywords(e.Keys)
	e.SecondaryKeys = normalizeWorldBookKeywords(e.SecondaryKeys)
	e.Role = normalizeChatPresetRole(e.Role)
	e.Position = normalizeWorldBookPos(e.Position)
	if e.Depth < 0 {
		e.Depth = 0
	}
	if e.SelectiveLogic < 0 || e.SelectiveLogic > 3 {
		e.SelectiveLogic = 0
	}
	if e.Probability <= 0 || e.Probability > 100 {
		e.Probability = 100
	}
	e.Group = strings.TrimSpace(e.Group)
	return e
}

// normalizeWorldBook 规范化世界书配置：清理书名、重名去重、数量上限、扫描参数
func normalizeWorldBook(wb WorldBookConfig) WorldBookConfig {
	out := WorldBookConfig{Enable: wb.Enable, Recursion: wb.Recursion}
	out.ScanDepth = wb.ScanDepth
	if out.ScanDepth <= 0 {
		out.ScanDepth = wbDefaultScanDepth
	}
	if out.ScanDepth > wbMaxScanDepth {
		out.ScanDepth = wbMaxScanDepth
	}
	out.MaxTokens = wb.MaxTokens
	if out.MaxTokens < 0 {
		out.MaxTokens = 0
	}
	seen := map[string]bool{}
	for _, b := range wb.Books {
		if len(out.Books) >= wbMaxBooks {
			break
		}
		name := strings.TrimSpace(b.Name)
		if name == "" {
			continue
		}
		if seen[name] {
			base := name
			for i := 2; ; i++ {
				cand := fmt.Sprintf("%s (%d)", base, i)
				if !seen[cand] {
					name = cand
					break
				}
			}
		}
		seen[name] = true
		nb := WorldBook{Enable: b.Enable, Name: name, Entries: []WorldBookEntry{}}
		for _, e := range b.Entries {
			if len(nb.Entries) >= wbMaxEntriesPerBook {
				break
			}
			nb.Entries = append(nb.Entries, normalizeWorldBookEntry(e))
		}
		out.Books = append(out.Books, nb)
	}
	return out
}

// activeWorldBooks 返回世界书面板中当前启用的世界书；总开关关闭或没有启用的世界书时返回 nil
func activeWorldBooks() []WorldBook {
	if !cfg.WorldBook.Enable {
		return nil
	}
	var out []WorldBook
	for _, b := range cfg.WorldBook.Books {
		if b.Enable && len(b.Entries) > 0 {
			out = append(out, b)
		}
	}
	return out
}

// normalizeBoundWorldBooks 规范化模型绑定的世界书列表：清理空白、去重并保持顺序
func normalizeBoundWorldBooks(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// worldBooksForModel 返回指定模型最终生效的世界书：
//  1. 模型未开启「允许使用世界书」（默认关闭）→ nil，不使用任何世界书
//  2. 模型绑定的世界书列表中至少有一本存在 → 使用绑定的世界书（优先级高于世界书面板，不受面板总开关与启用状态影响）
//  3. 未绑定或绑定的世界书全部不存在 → 回退到世界书面板中启用的世界书
func worldBooksForModel(modelID string) []WorldBook {
	setting, ok := cfg.ModelDetailedSettings[modelID]
	if !ok || !setting.AllowWorldBook {
		return nil
	}
	boundNames := normalizeBoundWorldBooks(setting.WorldBooks)
	if len(boundNames) == 0 {
		return activeWorldBooks()
	}
	var bound []WorldBook
	var missing []string
	for _, name := range boundNames {
		found := false
		for _, b := range cfg.WorldBook.Books {
			if b.Name != name {
				continue
			}
			found = true
			if len(b.Entries) > 0 {
				bound = append(bound, b)
			}
			break
		}
		if !found {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		fmt.Printf("⚠️ 模型 [%s] 绑定的世界书不存在: %s\n", modelID, strings.Join(missing, ", "))
	}
	if len(bound) > 0 {
		return bound
	}
	return activeWorldBooks()
}

// ModelContextPrompt 配置：在请求中自动注入当前模型信息（模型ID/上下文长度/最大输出），
// 让 AI 模型了解自身运行环境，帮助更合理地规划回复。
// Position 支持：prepend（插入到首条 system 消息开头，无 system 则创建一条）/ append（追加到末尾）
type ModelContextPrompt struct {
	Enable   bool   `json:"Enable"`
	Position string `json:"Position,omitempty"` // 插入位置：prepend（默认）/ append
	Template string `json:"Template,omitempty"` // 模板，占位符 {model} {context_length} {max_output_tokens}
}

// DoomLoopProtection 配置：末日循环保护（上游内容重复检测 + 熔断 + 跨请求提醒 AI）
// 上游（模型/中转网关）可能重复发送相同内容块或整个响应，导致客户端误判模型复读而
// 陷入「重试 → 再收到重复 → 再重试」的死循环。本配置提供：
//   - 相邻块去重：与上一块完全相同的 content 直接跳过（上游整块重复 bug）
//   - 全文尾部去重：新内容与已发送全文尾部重复时截断（上游整个响应重发 bug）
//   - 连续重复熔断：连续 MaxRepeat 次重复时强制收尾当前流（末日循环保护）
//   - 跨请求提醒（C 方案）：熔断后下一轮请求自动注入 system 警告，让 AI 停止复读
//     （独立子开关 Warn，默认关闭）
//   - 跨请求复读检测（RepeatCheck）：请求签名 + 回复全文与上一轮相同 → 判定复读并提醒
//     （独立子开关，默认关闭：需记录每轮回复全文，且"相同请求+相同回复"可能误伤
//     用户重复提问的正常场景）
//   - 思考标签消毒（ThinkTag）：ollama cloud 死循环根因防护（ollama/ollama#17617）——
//     deepseek 系思考模型在长上下文退化时会把字面 </thinking> 标签泄漏进 text 正文通道，
//     客户端把含裸 </thinking> 的 assistant 消息回放给上游后，上游 prompt 渲染器会在裸
//     </thinking> 处截断该消息历史 → 模型丢上下文 → 复现垃圾输出 → 死循环。
//     本开关在转发边界把裸标签替换为 [THINK-START]/[THINK-END]：响应侧防脏历史进入客户端，
//     请求侧防上游截断历史。只处理裸闭标签（无配对开标签的 </thinking>），
//     裸开标签与配对完整的 <thinking>...</thinking> 不影响上游渲染，无需处理。
//     （独立于 Enable 生效，默认开启：正常对话零影响，只替换异常泄漏）
type DoomLoopProtection struct {
	Enable      bool   `json:"Enable"`               // 总开关
	Dedup       bool   `json:"Dedup"`                // 内容去重（相邻块 + 全文尾部）
	RepeatCheck bool   `json:"RepeatCheck"`          // 跨请求复读检测（请求+回复与上一轮相同）
	Warn        bool   `json:"Warn"`                 // 跨请求警告注入（C 方案）：熔断/复读后下一轮注入 system 警告
	MaxRepeat   int    `json:"MaxRepeat,omitempty"`  // 连续重复熔断阈值（>=2 生效，默认 3）
	WarnPrompt  string `json:"WarnPrompt,omitempty"` // 跨请求注入的警告提示词（留空=内置默认）
	// ThinkTag 思考标签消毒总开关：裸 <thinking>/</thinking> 泄漏替换为 [THINK-START]/[THINK-END]
	// （ollama cloud 死循环防护，独立于 Enable 生效，默认开启）
	// ⚠️ 不能用 omitempty：bool 零值 false 会被省略 → 用户关闭后保存，
	// config.json 里没有该字段 → 前端重新加载拿到 undefined 被 "!== false" 误判为开启
	// （开关"关不掉"），且重启时"旧配置升级"逻辑还会把缺失字段补回默认开启
	ThinkTag bool `json:"ThinkTag"`
	// ThinkTagRequest 请求侧消毒开关（客户端历史 → 上游）。
	// 作用：客户端把已污染的裸标签回放给上游前替换掉，防止上游 prompt 渲染器截断 assistant 历史。
	// 关掉它可避免「客户端历史里本来就有裸标签」时每轮都被处理（只保留响应侧根治）。
	ThinkTagRequest bool `json:"ThinkTagRequest"`
	// ThinkTagResponse 响应侧消毒开关（上游 → 客户端）。
	// 作用：上游泄漏的裸标签在进入客户端会话前替换掉，阻止脏数据污染历史（根治源头）。
	ThinkTagResponse bool `json:"ThinkTagResponse"`
	// 请求侧消毒的生效角色（仅 ThinkTagRequest=true 时有效）。
	// 为什么可配：死循环的真正污染源是 assistant 历史被回放后遭上游截断；
	// 而 tool（工具输出）/user（用户提问）/system 里出现的裸标签多属内容的一部分
	// （如技术文档、功能说明、读取源码时工具返回的文本），
	// 一并处理会频繁误触发。
	// 默认只处理 assistant，需要彻底清扫时再勾选其他角色。
	ThinkTagRoleAssistant bool `json:"ThinkTagRoleAssistant"` // 只清 AI 自己回放的历史（默认开启）
	ThinkTagRoleUser      bool `json:"ThinkTagRoleUser"`      // 用户消息（默认关闭）
	ThinkTagRoleSystem    bool `json:"ThinkTagRoleSystem"`    // system 消息（含 Anthropic 顶层 system，默认关闭）
	ThinkTagRoleTool      bool `json:"ThinkTagRoleTool"`      // tool / function 工具结果（默认关闭）
	// RepeatMaxEntries 跨请求复读记录的会话数上限（LimitRepeatEntries=true 时生效）
	LimitRepeatEntries bool `json:"LimitRepeatEntries"` // true=限制条数 / false=不限条数（map 可无限增长）
	RepeatMaxEntries   int  `json:"RepeatMaxEntries"`   // 会话数上限（0=默认 256，上限 10000；记录只存 SHA-256 摘要）
	// RepeatTTLMin 跨请求复读记录的有效期
	LimitRepeatTTL bool `json:"LimitRepeatTTL"` // true=按 RepeatTTLMin 过期 / false=永不过期
	RepeatTTLMin   int  `json:"RepeatTTLMin"`   // 有效期分钟（0=默认 30，上限 1440）
}

// defaultDoomLoopWarnPrompt 默认跨请求警告提示词
const defaultDoomLoopWarnPrompt = "【系统警告】你上一轮回复出现了内容重复（疑似陷入死循环）。请立即停止重复输出，直接给出最终答案，不要复读任何已输出的内容。"

// 跨请求复读记录的默认上限（配置缺失/非法时的兜底值）
const (
	defaultRepeatMaxEntries = 256     // 最多跟踪的会话数
	defaultRepeatTTLMin     = 30      // 记录有效期（分钟）
	maxRepeatMaxEntries     = 10000   // 会话数上限（防误配置吃内存）
	maxRepeatTTLMin         = 24 * 60 // 有效期上限（分钟，24 小时）
)

// normalizeDoomLoop 规范化配置：
// MaxRepeat 非法值回退为 3；复读记录上限 0/越界回退默认；旧版 -1 迁移为「不限制」
func normalizeDoomLoop(d DoomLoopProtection) DoomLoopProtection {
	if d.MaxRepeat < 2 || d.MaxRepeat > 20 {
		d.MaxRepeat = 3
	}
	// 请求侧角色不做强制回退：若用户把四个角色全关，等于主动放弃请求侧消毒
	// （仍有 ThinkTagRequest 总开关兜底），尊重用户的显式选择；
	// 旧配置缺字段的情况在 loadConfig 的迁移逻辑里补默认（assistant）。
	// 旧版用 -1 表示不限制（负数），迁移为布尔开关
	if d.RepeatMaxEntries < 0 {
		d.LimitRepeatEntries = false
		d.RepeatMaxEntries = defaultRepeatMaxEntries
	} else if d.RepeatMaxEntries == 0 || d.RepeatMaxEntries > maxRepeatMaxEntries {
		d.RepeatMaxEntries = defaultRepeatMaxEntries
	}
	if d.RepeatTTLMin < 0 {
		d.LimitRepeatTTL = false
		d.RepeatTTLMin = defaultRepeatTTLMin
	} else if d.RepeatTTLMin == 0 || d.RepeatTTLMin > maxRepeatTTLMin {
		d.RepeatTTLMin = defaultRepeatTTLMin
	}
	return d
}

// thinkTagRequestEnabled 请求侧思考标签消毒是否生效（总开关 + 请求侧子开关）。
func thinkTagRequestEnabled() bool {
	return cfg.DoomLoopProtection.ThinkTag && cfg.DoomLoopProtection.ThinkTagRequest
}

// thinkTagResponseEnabled 响应侧思考标签消毒是否生效（总开关 + 响应侧子开关）。
func thinkTagResponseEnabled() bool {
	return cfg.DoomLoopProtection.ThinkTag && cfg.DoomLoopProtection.ThinkTagResponse
}

// thinkTagRoles 请求侧消毒的生效角色集合（运行时读配置）。
type thinkTagRoles struct {
	Assistant bool
	User      bool
	System    bool
	Tool      bool
}

// currentThinkTagRoles 读取当前配置的生效角色。
func currentThinkTagRoles() thinkTagRoles {
	d := cfg.DoomLoopProtection
	return thinkTagRoles{
		Assistant: d.ThinkTagRoleAssistant,
		User:      d.ThinkTagRoleUser,
		System:    d.ThinkTagRoleSystem,
		Tool:      d.ThinkTagRoleTool,
	}
}

// allows 判断某 role 的消息是否参与请求侧消毒。
// role 缺失（异常客户端）按 assistant 处理——那是最需要防护的对象，宁可多清一次。
func (t thinkTagRoles) allows(role string) bool {
	switch role {
	case "user":
		return t.User
	case "system":
		return t.System
	case "tool", "function":
		return t.Tool
	default: // assistant / developer / 空 role
		return t.Assistant
	}
}

// repeatEntryLimit 复读记录会话数上限（运行时读配置）。
// 第二个返回值 false 表示不限制条数（LimitRepeatEntries 关闭）。
func repeatEntryLimit() (int, bool) {
	if !cfg.DoomLoopProtection.LimitRepeatEntries {
		return 0, false
	}
	n := cfg.DoomLoopProtection.RepeatMaxEntries
	if n <= 0 || n > maxRepeatMaxEntries {
		n = defaultRepeatMaxEntries
	}
	return n, true
}

// repeatTTL 复读记录有效期（运行时读配置）。
// 第二个返回值 false 表示不过期（LimitRepeatTTL 关闭）。
func repeatTTL() (time.Duration, bool) {
	if !cfg.DoomLoopProtection.LimitRepeatTTL {
		return 0, false
	}
	n := cfg.DoomLoopProtection.RepeatTTLMin
	if n <= 0 || n > maxRepeatTTLMin {
		n = defaultRepeatTTLMin
	}
	return time.Duration(n) * time.Minute, true
}

// 末日循环保护：跨请求提醒状态（C 方案）
// key = 客户端地址 + 模型ID，标记该会话发生过重复熔断，下一轮请求注入警告后清除
var repeatWarned = struct {
	sync.Mutex
	m map[string]bool
}{m: make(map[string]bool)}

// markRepeatWarning 标记某会话发生过重复熔断（下一轮请求注入警告）
func markRepeatWarning(key string) {
	if key == "" {
		return
	}
	repeatWarned.Lock()
	repeatWarned.m[key] = true
	repeatWarned.Unlock()
}

// clientIP 提取客户端纯 IP（去掉端口），用于会话级 key。
// 注意：不能用 r.RemoteAddr 直接做 key——客户端每次请求的源端口都不同，
// 带端口会导致跨请求的警告标记永远匹配不上（C 方案失效）。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clientSessionKey 生成会话级 key：客户端 IP + User-Agent 指纹。
// 为什么不用纯 IP：同一台机器上多个客户端（VS Code / VS2026 / Cherry Studio 等）
// 共享同一个出口 IP，纯 IP 会让它们的跨请求保护状态互相污染：
//   - A 熔断后的警告可能被 B 的下一轮"偷走"（B 收到莫名警告、A 丢失警告）
//   - A 触发 assistant-loop 警告后，B 在冷却期内得不到提醒
//
// 加入 UA 指纹后，不同客户端互相隔离；同一客户端多窗口仍共享（同一"用户"，可接受）。
// UA 为空时退化为纯 IP（保持向后兼容）。
func clientSessionKey(r *http.Request) string {
	ip := clientIP(r)
	ua := strings.TrimSpace(r.Header.Get("User-Agent"))
	if ua == "" {
		return ip
	}
	sum := sha256.Sum256([]byte(ua))
	return ip + "|" + hex.EncodeToString(sum[:8])
}

// consumeRepeatWarning 消费警告标记：有则返回 true 并清除（只提醒一次）
func consumeRepeatWarning(key string) bool {
	if key == "" {
		return false
	}
	repeatWarned.Lock()
	defer repeatWarned.Unlock()
	if repeatWarned.m[key] {
		delete(repeatWarned.m, key)
		return true
	}
	return false
}

// 模型上下文注入位置常量
const ctxPosPrepend = "prepend"
const ctxPosAppend = "append"

// normalizeCtxPos 规范化插入位置，非法值回退为 prepend
func normalizeCtxPos(pos string) string {
	if strings.ToLower(strings.TrimSpace(pos)) == ctxPosAppend {
		return ctxPosAppend
	}
	return ctxPosPrepend
}

// defaultModelContextTemplate 默认模型上下文信息模板
// 占位符：{model} 模型ID · {context_length} 上下文长度 · {max_output_tokens} 最大输出 · {capabilities} 能力列表 · {vision} 视觉能力说明
const defaultModelContextTemplate = "当前你运行在 {model} 模型上，上下文窗口长度 {context_length} tokens，单次最大输出 {max_output_tokens} tokens，支持的能力：{capabilities}。{vision}。请据此合理分配你的思考和输出长度。"

// getModelCapabilities 获取指定模型的能力列表：优先用 ModelDetailedSettings 中的 Capabilities，否则用全局 Capabilities
func getModelCapabilities(model string) []string {
	if setting, ok := cfg.ModelDetailedSettings[model]; ok && len(setting.Capabilities) > 0 {
		return setting.Capabilities
	}
	return cfg.Capabilities
}

// buildVisionNote 生成视觉能力说明文本，区分原生支持 / 靠代理模型识别 / 不支持
// 优先级：VisionProxyModel 优先——用户显式配置了视觉代理，说明实际视觉处理走代理
// （Capabilities 声明 vision 可能只是为了客户端允许发图片，不代表模型原生支持）
func buildVisionNote(model string) string {
	if proxyModel, _, ok := getVisionProxySetting(model); ok {
		return "不原生支持视觉，图片将由视觉代理模型 " + proxyModel + " 识别"
	}
	caps := getModelCapabilities(model)
	if hasCapability(caps, "vision") {
		return "视觉为原生支持"
	}
	return "不支持视觉"
}

// renderModelContextTemplate 将模板占位符替换为实际模型信息
func renderModelContextTemplate(model string, ctxLen, maxOut int64, capsList, visionNote string) string {
	tpl := strings.TrimSpace(cfg.ModelContextPrompt.Template)
	if tpl == "" {
		tpl = defaultModelContextTemplate
	}
	tpl = strings.ReplaceAll(tpl, "{model}", model)
	tpl = strings.ReplaceAll(tpl, "{context_length}", fmt.Sprintf("%d", ctxLen))
	tpl = strings.ReplaceAll(tpl, "{max_output_tokens}", fmt.Sprintf("%d", maxOut))
	tpl = strings.ReplaceAll(tpl, "{capabilities}", capsList)
	tpl = strings.ReplaceAll(tpl, "{vision}", visionNote)
	return tpl
}

// 替换模式枚举常量
const (
	replaceModeNormal = "normal" // 普通替换：仅替换 prompt 匹配片段
	replaceModeWhole  = "whole"  // 匹配整段替换：匹配到 prompt 后将整条消息替换为 replace
	replaceModeForce  = "force"  // 强制替换：不检查匹配，直接整条替换
)

// normalizeReplaceMode 规范化替换模式枚举，非法值回退为 normal
func normalizeReplaceMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case replaceModeForce:
		return replaceModeForce
	case replaceModeWhole:
		return replaceModeWhole
	default:
		return replaceModeNormal
	}
}

// migrateRequestPromptReplace 将旧版替换规则的 force / replaceWhole 布尔字段迁移为 mode 枚举。
// 返回是否发生了迁移（需要写回 config.json）。
// 旧字段已被 json.Unmarshal 丢弃，因此从原始 rawMap 读取。
// 兼容规则：force=true → mode=force；否则 replaceWhole=true → mode=whole；其余保持 normal。
func migrateRequestPromptReplace(stored *Config, rawMap map[string]interface{}) bool {
	rawRules, _ := rawMap["RequestPromptReplace"].(map[string]interface{})
	migrated := false
	for name, rule := range stored.RequestPromptReplace {
		// 规则已显式指定 mode → 仅规范化
		if strings.TrimSpace(rule.Mode) != "" {
			rule.Mode = normalizeReplaceMode(rule.Mode)
			stored.RequestPromptReplace[name] = rule
			continue
		}
		// 从原始 JSON 读取旧布尔字段
		mode := replaceModeNormal
		if rawRule, ok := rawRules[name].(map[string]interface{}); ok {
			if f, _ := rawRule["force"].(bool); f {
				mode = replaceModeForce
			} else if w, _ := rawRule["replaceWhole"].(bool); w {
				mode = replaceModeWhole
			}
		}
		if mode != replaceModeNormal {
			rule.Mode = mode
			stored.RequestPromptReplace[name] = rule
			migrated = true
		}
	}
	return migrated
}

type Config struct {
	IP            string   `json:"IP"`
	PORT          string   `json:"PORT"`
	Log_Limit     int64    `json:"Log_Limit"`
	Log_Responses bool     `json:"Log_Responses"`
	Log_Headers   bool     `json:"Log_Headers"`
	Log_Body      bool     `json:"Log_Body"`
	OpenAIPrefix  string   `json:"OpenAI_Prefix"`
	OpenAISuffix  string   `json:"OpenAI_Suffix"`
	StreamMode    string   `json:"StreamMode"`
	Capabilities  []string `json:"Capabilities"`
	// DefaultContextLength / DefaultMaxOutputTokens 全局默认上下文长度 / 最大输出 token。
	// 用途：上游没有返回模型元数据、且 ModelDetailedSettings 未单独配置该模型时，
	// 作为 /v1/models、/api/tags、/api/show、/api/ps 与模型上下文注入的兜底值。
	// 为什么可配置：不同上游（或中转网关）的模型上下文差别很大（8K / 128K / 1M），
	// 写死 1M 会让客户端误以为可以塞百万 token，既可能被上游拒绝又白烧 token。
	// 0 或负数 = 使用内置默认值（1000000 / 384000）。
	DefaultContextLength   int64  `json:"DefaultContextLength"`
	DefaultMaxOutputTokens int64  `json:"DefaultMaxOutputTokens"`
	OpenAIBase             string `json:"OPENAI_BASE"`
	OpenAIKey              string `json:"OPENAI_KEY"`
	WebConfigPassword      string `json:"WebConfigPassword,omitempty"` // 配置管理页面访问密码（空=不启用）
	// ProxyAPIKey 旧版单密钥字段（已迁移到 ProxyAPIKeys 列表；保留仅用于读取旧配置）
	ProxyAPIKey string `json:"ProxyAPIKey,omitempty"`
	// ProxyAPIKeys 代理请求密钥列表（多密钥入站鉴权）：每个客户端可分配独立密钥，
	// 便于区分请求来源、单独启用/禁用。密钥加密存储（与 OPENAI_KEY 相同算法）
	ProxyAPIKeys []ProxyAPIKeyEntry `json:"ProxyAPIKeys,omitempty"`
	// ProxyAPIKeyEnabled 代理请求密钥总开关：启用后客户端请求必须携带任一启用密钥，否则返回 401。
	// ⚠️ bool 字段不能加 omitempty（false 是零值会被静默丢弃，导致"关不掉"类 bug）
	ProxyAPIKeyEnabled    bool                            `json:"ProxyAPIKeyEnabled"`
	ModelAlias            map[string]string               `json:"ModelAlias"`
	ModelDetailedSettings map[string]ModelDetailedSetting `json:"ModelDetailedSettings"`
	RequestPromptReplace  map[string]PromptReplaceRule    `json:"RequestPromptReplace,omitempty"`
	// ChatPreset 聊天预设（类似 SillyTavern 提示词管理器）：按激活预设向客户端请求 messages
	// 注入 system/user/assistant 条目，支持位置/深度插入与 assistant 预填充（prefill）
	ChatPreset ChatPresetConfig `json:"ChatPreset,omitempty"`
	// WorldBook 世界书（类似 SillyTavern 的 World Info / Lorebook）：按聊天历史关键词触发条目并注入
	WorldBook WorldBookConfig `json:"WorldBook,omitempty"`
	// VisionProxyPrompt 全局默认视觉代理提示词：模型未自定义 VisionProxyPrompt 时使用（留空=内置默认提示词）
	VisionProxyPrompt string `json:"VisionProxyPrompt,omitempty"`
	// VisionImageQuality 全局图片质量配置：视觉识别时图片的压缩策略。
	// 模型单独的 VisionImageQuality 优先；Quality 枚举：original=原图 / high=高质量 / balanced=平衡 / eco=节省流量 / custom=自定义
	VisionImageQuality *VisionQuality `json:"VisionImageQuality,omitempty"`
	// VisionProxyMemCacheSize 视觉代理图片内存缓存大小：视觉代理识别成功保存本地后同时放入内存，
	// 再次遇到相同图片直接命中内存（毫秒级），减少磁盘读取、延长固态寿命。
	// 0=禁用内存缓存（仅磁盘缓存）；启动时按修改时间预加载最近的 N 条到内存。
	VisionProxyMemCacheSize int `json:"VisionProxyMemCacheSize,omitempty"`
	// GifNormalize 主模型 GIF 转换开关（默认关闭）：主模型原生支持视觉、或未配置视觉代理时，
	// 请求体里的 GIF 动图会原样转发；部分上游/中转网关不接受 GIF（返回 400 invalid image input），
	// 开启后在转发前统一转为 PNG 首帧。可用 ModelDetailedSettings[模型].GifNormalize 单独覆盖。
	// ⚠️ bool 字段不能加 omitempty（false 是零值会被静默丢弃，导致"关不掉"类 bug）
	GifNormalize bool `json:"GifNormalize"`
	// ModelContextPrompt 模型上下文信息注入：自动附加当前模型信息到提示词，帮助模型自我认知
	ModelContextPrompt ModelContextPrompt `json:"ModelContextPrompt,omitempty"`
	// DoomLoopProtection 末日循环保护：上游内容重复检测 + 熔断 + 跨请求提醒 AI
	DoomLoopProtection DoomLoopProtection `json:"DoomLoopProtection,omitempty"`
	// ConnPool 上游连接池设置（HTTP/2 + keep-alive），保存后立即生效，无需重启
	ConnPool ConnPool `json:"ConnPool,omitempty"`
	// ProxyLimit 过载保护：并发闸门 + 请求体上限（防高并发 OOM），保存后立即生效
	ProxyLimit ProxyLimit `json:"ProxyLimit,omitempty"`
	// ServerTimeout 入站 HTTP 服务器超时（防慢速连接堆积），修改需重启程序生效
	ServerTimeout ServerTimeout `json:"ServerTimeout,omitempty"`
	// ServerTLS 入站 HTTPS 加密（自签名证书 / 自定义 CA），修改需重启程序生效
	ServerTLS ServerTLS `json:"ServerTLS,omitempty"`
	// RealtimeLog 实时请求查看：内存记录最近的请求与响应，供配置页面实时查看
	RealtimeLog RealtimeLog `json:"RealtimeLog,omitempty"`
}

// ProxyAPIKeyEntry 代理请求密钥条目（多密钥入站鉴权）：
// 每个客户端可分配独立密钥，日志与实时记录显示匹配的密钥名称以区分请求来源。
type ProxyAPIKeyEntry struct {
	Name   string `json:"Name"`          // 密钥名称（用于区分客户端，如 "VS Code"；空名称兜底为"默认"）
	Key    string `json:"Key,omitempty"` // 密钥（config.json 中加密存储；空=未设置）
	Enable bool   `json:"Enable"`        // 是否启用（仅启用且已设置密钥的条目参与鉴权比对）
	// KeyRef 密钥引用（加密值的 SHA-256 前 16 位十六进制）：仅用于前端↔后端传输——
	// 前端保存时「留空保持」回传 KeyRef，后端据此匹配原加密值；不写入 config.json
	KeyRef string `json:"KeyRef,omitempty"`
}

// RealtimeLog 实时请求查看：内存记录最近的请求与响应（含请求体/响应体，按 MaxBodyLen 截断），
// 供配置管理页面「实时请求」标签页实时查看。只存内存、不写磁盘，程序退出即清空。
type RealtimeLog struct {
	Enable     bool `json:"Enable"`     // 总开关
	MaxEntries int  `json:"MaxEntries"` // 保留条数（0 回退默认 100，上限 1000）
	MaxBodyLen int  `json:"MaxBodyLen"` // 请求/响应体截断长度（0=不截断；负数回退默认 8000；上限 5000000 字符）
}

// defaultRealtimeLog 实时请求查看默认配置
var defaultRealtimeLog = RealtimeLog{Enable: true, MaxEntries: 100, MaxBodyLen: 8000}

// normalizeRealtimeLog 规范化实时请求查看配置（非法值回退默认，限制上下界）。
// MaxBodyLen 特殊语义：0=不截断（保留 0，内存占用由用户自担）；负数回退默认；上限 5000000 字符
func normalizeRealtimeLog(rl RealtimeLog) RealtimeLog {
	if rl.MaxEntries <= 0 {
		rl.MaxEntries = defaultRealtimeLog.MaxEntries
	}
	if rl.MaxEntries > 1000 {
		rl.MaxEntries = 1000
	}
	if rl.MaxBodyLen < 0 {
		rl.MaxBodyLen = defaultRealtimeLog.MaxBodyLen
	}
	if rl.MaxBodyLen > 5000000 {
		rl.MaxBodyLen = 5000000
	}
	return rl
}

// ProxyLimit 过载保护：并发闸门 + 请求体上限。
//
// 为什么需要：高并发场景（尤其是带图片的请求）单个请求体可达数十 MB，
// 若没有任何上限，内存占用会随并发数线性增长，最终被系统当作 OOM 静默杀掉
// （进程直接消失、服务停止，日志里看不到任何错误）。两道闸门配合才能治本：
//   - 并发闸门：同时处理的请求数超过上限时排队，排队超时返回 503，避免内存无限堆积
//   - 请求体上限：超过限制直接返回 413，不做任何解析（连读都不读完）
//
// 两项均运行时立即生效（保存配置即可，无需重启）。
//
// 配置设计：「是否限制」用布尔开关表达，「限制值」用整数表达。
// 不用魔法数字（如 -1=不限制 / 0=默认）——那种写法人和 AI 都容易误判。
type ProxyLimit struct {
	Enable bool `json:"Enable"` // 总开关

	// 并发闸门：LimitConcurrency=false 时完全不限并发（所有请求直接放行）
	LimitConcurrency bool `json:"LimitConcurrency"` // true=按 MaxConcurrent 限制 / false=不限并发
	MaxConcurrent    int  `json:"MaxConcurrent"`    // 最大并发请求数（0=默认 32，上限 4096）

	// 排队超时：LimitQueueTimeout=false 时排队不限时（只等客户端断开）
	LimitQueueTimeout bool `json:"LimitQueueTimeout"` // true=排队超时返回 503 / false=不限时
	QueueTimeoutSec   int  `json:"QueueTimeoutSec"`   // 排队超时秒数（0=默认 60，上限 3600）

	// 请求体上限：LimitRequestBody=false 时完全不限请求体大小
	LimitRequestBody bool `json:"LimitRequestBody"` // true=超限返回 413 / false=不限大小
	MaxRequestBodyMB int  `json:"MaxRequestBodyMB"` // 单请求体上限 MB（0=默认 32，上限 4096）
}

// defaultProxyLimit 过载保护内置默认值。
// 默认不限制请求体大小：带图片的请求体本来就大，默认拦截反而可能误伤
var defaultProxyLimit = ProxyLimit{
	Enable:            false, // 默认关闭：不改变任何转发行为，用户主动开启才生效
	LimitConcurrency:  true,
	MaxConcurrent:     32,
	LimitQueueTimeout: true,
	QueueTimeoutSec:   60,
	LimitRequestBody:  false,
	MaxRequestBodyMB:  32,
}

// migrateProxyLimitSwitches 把旧版 ProxyLimit（用负数魔法值表示「不限制」）迁移为布尔开关结构。
// 只在旧配置（缺少 LimitXxx 字段）时生效，返回是否发生了迁移（需要写回 config.json）。
//
// 为什么必须迁移：LimitXxx 是本版新增的 bool 字段，旧配置里不存在 →
// 反序列化得到 false（= 不限制），若不修正会让原本「限制 32 并发」的配置
// 在升级后静默变成「不限并发」。推断规则按旧版语义：
//
//	旧值 < 0  → 开关 = false（旧版用它表示不限制）
//	旧值 >= 0 → 开关 = true （旧版有数值即视为限制，含 0=使用默认值）
func migrateProxyLimitSwitches(pl *ProxyLimit, raw interface{}) bool {
	rawMap, ok := raw.(map[string]interface{})
	if !ok {
		return false
	}
	migrated := false
	// 返回旧字段的数值（缺失视为 0 → 视为「限制」）
	oldNum := func(key string) float64 {
		if v, has := rawMap[key].(float64); has {
			return v
		}
		return 0
	}
	if _, has := rawMap["LimitConcurrency"]; !has {
		pl.LimitConcurrency = oldNum("MaxConcurrent") >= 0
		migrated = true
	}
	if _, has := rawMap["LimitQueueTimeout"]; !has {
		pl.LimitQueueTimeout = oldNum("QueueTimeoutSec") >= 0
		migrated = true
	}
	if _, has := rawMap["LimitRequestBody"]; !has {
		// ⚠️ 这一项特殊：MaxRequestBodyMB 在历史版本中出现过两种「不限制」写法
		// （早期版本 0=不限制，后改为 -1=不限制），所以 <= 0 一律视为不限制，
		// 只有正数才代表用户确实想限制请求体大小。
		pl.LimitRequestBody = oldNum("MaxRequestBodyMB") > 0
		migrated = true
	}
	return migrated
}

// migrateServerTimeoutSwitches 同 migrateProxyLimitSwitches，作用于 ServerTimeout 的三个开关
func migrateServerTimeoutSwitches(st *ServerTimeout, raw interface{}) bool {
	rawMap, ok := raw.(map[string]interface{})
	if !ok {
		return false
	}
	migrated := false
	oldNum := func(key string) float64 {
		if v, has := rawMap[key].(float64); has {
			return v
		}
		return 0
	}
	if _, has := rawMap["LimitReadHeader"]; !has {
		st.LimitReadHeader = oldNum("ReadHeaderTimeoutSec") >= 0
		migrated = true
	}
	if _, has := rawMap["LimitIdle"]; !has {
		st.LimitIdle = oldNum("IdleTimeoutSec") >= 0
		migrated = true
	}
	if _, has := rawMap["LimitMaxHeader"]; !has {
		st.LimitMaxHeader = oldNum("MaxHeaderMB") >= 0
		migrated = true
	}
	return migrated
}

// normalizeProxyLimit 规范化过载保护配置：数值 0/越界回退默认；旧版 -1 迁移为「不限制」
func normalizeProxyLimit(pl ProxyLimit) ProxyLimit {
	if pl.MaxConcurrent < 0 {
		pl.LimitConcurrency = false
		pl.MaxConcurrent = defaultProxyLimit.MaxConcurrent
	} else if pl.MaxConcurrent == 0 || pl.MaxConcurrent > 4096 {
		pl.MaxConcurrent = defaultProxyLimit.MaxConcurrent
	}
	if pl.QueueTimeoutSec < 0 {
		pl.LimitQueueTimeout = false
		pl.QueueTimeoutSec = defaultProxyLimit.QueueTimeoutSec
	} else if pl.QueueTimeoutSec == 0 || pl.QueueTimeoutSec > 3600 {
		pl.QueueTimeoutSec = defaultProxyLimit.QueueTimeoutSec
	}
	if pl.MaxRequestBodyMB < 0 {
		pl.LimitRequestBody = false
		pl.MaxRequestBodyMB = defaultProxyLimit.MaxRequestBodyMB
	} else if pl.MaxRequestBodyMB == 0 || pl.MaxRequestBodyMB > 4096 {
		pl.MaxRequestBodyMB = defaultProxyLimit.MaxRequestBodyMB
	}
	return pl
}

// ServerTimeout 入站 HTTP 服务器超时设置（防慢速连接堆积，需重启程序生效）。
// ⚠️ Go 的 http.Server 字段不允许在 Serve 之后修改，因此本组配置只在启动时读取。
// ⚠️ 不提供 WriteTimeout / ReadTimeout：会切断 SSE 流式对话与大请求体上传。
type ServerTimeout struct {
	LimitReadHeader      bool `json:"LimitReadHeader"`      // true=按 ReadHeaderTimeoutSec 超时 / false=不限时
	ReadHeaderTimeoutSec int  `json:"ReadHeaderTimeoutSec"` // 读请求头超时秒（0=默认 30，上限 3600）
	LimitIdle            bool `json:"LimitIdle"`            // true=按 IdleTimeoutSec 回收 / false=不回收
	IdleTimeoutSec       int  `json:"IdleTimeoutSec"`       // 空闲 keep-alive 连接回收秒（0=默认 120，上限 86400）
	LimitMaxHeader       bool `json:"LimitMaxHeader"`       // true=按 MaxHeaderMB 限制 / false=不限大小
	MaxHeaderMB          int  `json:"MaxHeaderMB"`          // 请求头上限 MB（0=默认 1，上限 64）
}

// defaultServerTimeout 服务器超时内置默认值（三项默认均启用）
var defaultServerTimeout = ServerTimeout{
	LimitReadHeader:      true,
	ReadHeaderTimeoutSec: 30,
	LimitIdle:            true,
	IdleTimeoutSec:       120,
	LimitMaxHeader:       true,
	MaxHeaderMB:          1,
}

// normalizeServerTimeout 规范化服务器超时配置：数值 0/越界回退默认；旧版 -1 迁移为「不限制」
func normalizeServerTimeout(st ServerTimeout) ServerTimeout {
	if st.ReadHeaderTimeoutSec < 0 {
		st.LimitReadHeader = false
		st.ReadHeaderTimeoutSec = defaultServerTimeout.ReadHeaderTimeoutSec
	} else if st.ReadHeaderTimeoutSec == 0 || st.ReadHeaderTimeoutSec > 3600 {
		st.ReadHeaderTimeoutSec = defaultServerTimeout.ReadHeaderTimeoutSec
	}
	if st.IdleTimeoutSec < 0 {
		st.LimitIdle = false
		st.IdleTimeoutSec = defaultServerTimeout.IdleTimeoutSec
	} else if st.IdleTimeoutSec == 0 || st.IdleTimeoutSec > 86400 {
		st.IdleTimeoutSec = defaultServerTimeout.IdleTimeoutSec
	}
	if st.MaxHeaderMB < 0 {
		st.LimitMaxHeader = false
		st.MaxHeaderMB = defaultServerTimeout.MaxHeaderMB
	} else if st.MaxHeaderMB == 0 || st.MaxHeaderMB > 64 {
		st.MaxHeaderMB = defaultServerTimeout.MaxHeaderMB
	}
	return st
}

// ==================== 入站 HTTPS 加密 ServerTLS ====================

// 入站端口角色（三种端口可同时启用，各自独立）
const (
	portRoleHTTP  = "http"  // 纯 HTTP 端口（明文）
	portRoleHTTPS = "https" // 纯 HTTPS 端口（加密；收到明文 HTTP 时自动重定向到 https://）
	portRoleMixed = "mixed" // 混合端口（同一端口按首字节自动识别 HTTP / HTTPS）
)

// 旧版单端口监听模式（仅用于迁移旧配置，新配置不再使用）
const (
	legacyListenModeHTTP  = "http"
	legacyListenModeBoth  = "both"
	legacyListenModeHTTPS = "https"
)

// 证书来源模式
const (
	certModeAuto = "auto" // 自动生成本机自签名 CA 与服务器证书（默认，可在配置页下载 CA）
	certModeFile = "file" // 使用用户提供的证书文件（如 XCA / OpenSSL 生成）
)

// defaultTLSCertDir 自动证书默认存放目录
const defaultTLSCertDir = "certs"

// ServerTLS 入站加密配置。
//
// 端口模型（三种端口各自独立，端口号互不相同）：
//   - HTTP 端口   ：就是 config.json 里的 PORT（主监听端口），永远是明文 HTTP，不可禁用
//   - HTTPS 端口  ：ServerTLS.HTTPSPort，纯加密；若客户端误用 http:// 访问本端口，
//     会自动返回 308 重定向到 https://同一端口（HTTPSRedirect 开关控制）
//   - 混合端口    ：ServerTLS.MixedPort，按连接首字节自动识别 HTTP / HTTPS，一个端口两种协议
//
// ⚠️ 三个端口号必须互不相同（保存时会校验）；HTTPS / 混合端口启用时必须填写有效端口号。
// ⚠️ 本组配置只在启动时读取（证书与监听器无法在运行中热切换），修改需重启程序生效。
type ServerTLS struct {
	Enable bool `json:"Enable"` // 总开关：关闭时完全保持原有 HTTP 行为
	// HTTPSPortEnable / HTTPSPort 纯 HTTPS 端口（明文访问自动重定向）
	HTTPSPortEnable bool   `json:"HTTPSPortEnable"`
	HTTPSPort       string `json:"HTTPSPort,omitempty"`
	// HTTPSRedirect HTTPS 端口收到明文 HTTP 请求时自动 308 重定向到 https://
	// （关闭后明文请求返回 400 提示，不再自动跳转）
	HTTPSRedirect bool `json:"HTTPSRedirect"`
	// MixedPortEnable / MixedPort 混合端口（同端口 HTTP + HTTPS 自动识别）
	MixedPortEnable bool   `json:"MixedPortEnable"`
	MixedPort       string `json:"MixedPort,omitempty"`
	// LegacyListenMode 旧版单端口监听模式（http/both/https），仅用于迁移旧配置，不再写盘
	LegacyListenMode string `json:"ListenMode,omitempty"`
	// LegacyHTTPPort 旧版 HTTP 端口（HTTP 端口已固定为 config.json 的 PORT），仅用于读取旧配置
	LegacyHTTPPort string `json:"HTTPPort,omitempty"`
	// CertMode 证书来源：auto=自动生成 / file=使用自定义证书文件
	CertMode string `json:"CertMode"`
	// CertDir 自动证书目录（CertMode=auto 时生效，留空=certs）
	CertDir string `json:"CertDir,omitempty"`
	// CertFile 服务器证书文件（PEM，CertMode=file 时必填，可包含中间证书）
	CertFile string `json:"CertFile,omitempty"`
	// KeyFile 服务器私钥文件（PEM，CertMode=file 时必填）
	KeyFile string `json:"KeyFile,omitempty"`
	// CAFile CA 证书文件（PEM）：既作为服务器证书链补充发送给客户端，
	// 也在 ClientAuth=true 时用于校验客户端证书（mTLS）。CertMode=auto 时留空=使用自动生成的 CA
	CAFile string `json:"CAFile,omitempty"`
	// CAKeyFile CA 私钥文件（PEM，需无密码）：配合 ReissueServerCert 使用——
	// 当现有证书缺少 SAN（可选名称）扩展时，Chrome/Edge 会报 NET::ERR_CERT_COMMON_NAME_INVALID，
	// 可用 CA 私钥重新签发一张带 SAN 的服务器证书（自动写入 CertDir）
	CAKeyFile string `json:"CAKeyFile,omitempty"`
	// ReissueServerCert 用 CA 私钥重新签发服务器证书（修正缺失 SAN / 过期 / 主机名不匹配问题）。
	// ⚠️ bool 字段不能加 omitempty
	ReissueServerCert bool `json:"ReissueServerCert"`
	// ClientAuth 要求客户端提供证书（mTLS）；开启时必须能读取到 CA 证书
	ClientAuth bool `json:"ClientAuth"`
}

// defaultServerTLS 入站加密内置默认值：默认关闭，保持原有透明转发行为
var defaultServerTLS = ServerTLS{
	Enable:          false,
	HTTPSPortEnable: false,
	HTTPSRedirect:   true, // HTTPS 端口遇到明文请求默认自动跳转
	MixedPortEnable: false,
	CertMode:        certModeAuto,
	CertDir:         defaultTLSCertDir,
}

// sanitizePort 只保留数字端口（非法返回空串）
func sanitizePort(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	for _, r := range p {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return p
}

// normalizeServerTLS 规范化入站加密配置：非法枚举回退默认值，端口只保留数字
func normalizeServerTLS(st ServerTLS) ServerTLS {
	switch strings.ToLower(strings.TrimSpace(st.CertMode)) {
	case certModeFile:
		st.CertMode = certModeFile
	default:
		st.CertMode = certModeAuto
	}
	st.CertDir = strings.TrimSpace(st.CertDir)
	if st.CertDir == "" {
		st.CertDir = defaultTLSCertDir
	}
	st.HTTPSPort = sanitizePort(st.HTTPSPort)
	st.MixedPort = sanitizePort(st.MixedPort)
	// 端口号为空却勾了启用 → 视为未启用（端口必填，不再有「留空=主端口」语义）
	if st.HTTPSPort == "" {
		st.HTTPSPortEnable = false
	}
	if st.MixedPort == "" {
		st.MixedPortEnable = false
	}
	st.CertFile = strings.TrimSpace(st.CertFile)
	st.KeyFile = strings.TrimSpace(st.KeyFile)
	st.CAFile = strings.TrimSpace(st.CAFile)
	st.CAKeyFile = strings.TrimSpace(st.CAKeyFile)
	if st.CertMode != certModeFile {
		// auto 模式不保存自定义路径（避免残留旧值造成困惑）
		st.CertFile = ""
		st.KeyFile = ""
	}
	st.LegacyListenMode = "" // 迁移后不再写盘
	st.LegacyHTTPPort = ""
	return st
}

// migrateServerTLSPorts 把旧版单端口 ListenMode 迁移为三端口模型。
// 返回是否发生了迁移（需要写回 config.json）。
//
// 新模型的 HTTP 端口固定就是 config.json 的 PORT，因此旧版的「主端口」语义只影响
// 加密端口的取舍：
//
//	http  → 不启用任何加密端口（主端口本来就是纯 HTTP）
//	both  → 旧版额外 HTTPSPort 若存在则启用为混合端口（同端口双协议），否则不启用
//	https → 旧版额外 HTTPSPort 若存在则启用为纯 HTTPS 端口，否则不启用
//
// ⚠️ 旧版 https 模式的加密是挂在主端口上的，新模型主端口固定为纯 HTTP，
// 因此旧 https 配置若没有额外 HTTPSPort，升级后需要用户自行填写一个 HTTPS 端口。
func migrateServerTLSPorts(st *ServerTLS, raw interface{}, mainPort string) bool {
	rawMap, ok := raw.(map[string]interface{})
	if !ok {
		return false
	}
	// 已有新字段 → 不需要迁移
	if _, has := rawMap["MixedPortEnable"]; has {
		st.LegacyListenMode = ""
		st.LegacyHTTPPort = ""
		return true
	}
	legacy := ""
	if v, has := rawMap["ListenMode"].(string); has {
		legacy = strings.ToLower(strings.TrimSpace(v))
	}
	extra := sanitizePort(st.HTTPSPort)
	if extra == strings.TrimSpace(mainPort) {
		extra = "" // 与主端口冲突的旧值直接丢弃
	}
	st.HTTPSPortEnable = false
	st.MixedPortEnable = false
	st.HTTPSPort = ""
	st.MixedPort = ""
	switch legacy {
	case legacyListenModeBoth:
		// 旧 both = 主端口双协议 → 用旧额外端口继续提供双协议
		if extra != "" {
			st.MixedPortEnable = true
			st.MixedPort = extra
		}
	case legacyListenModeHTTPS:
		if extra != "" {
			st.HTTPSPortEnable = true
			st.HTTPSPort = extra
		}
	default: // http 或字段缺失 → 保持原有纯 HTTP 行为
	}
	st.LegacyListenMode = ""
	st.LegacyHTTPPort = ""
	return true
}

// effectiveInboundPorts 计算实际要监听的端口列表。
//
// HTTP 端口固定为主监听端口 PORT 且始终监听；HTTPS / 混合端口各自独立启用。
// 若用户把两个端口配成同一个数字（保存时已校验拦截，这里做兜底）：
// 保留优先级更高的角色，避免同一端口被 Listen 两次而报错。
func effectiveInboundPorts(st ServerTLS, mainPort string) []inboundPortSpec {
	mainPort = strings.TrimSpace(mainPort)

	type candidate struct {
		role string
		port string
		prio int
	}
	// 优先级：mixed > https > http（端口号冲突时保留靠前的）
	cands := []candidate{{portRoleHTTP, mainPort, 1}}
	if st.MixedPortEnable && st.MixedPort != "" {
		cands = append(cands, candidate{portRoleMixed, st.MixedPort, 3})
	}
	if st.HTTPSPortEnable && st.HTTPSPort != "" {
		cands = append(cands, candidate{portRoleHTTPS, st.HTTPSPort, 2})
	}
	// 按优先级从高到低分配端口号，避免高优先级角色被低优先级抢占
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].prio > cands[j].prio })

	seen := make(map[string]bool, len(cands))
	out := make([]inboundPortSpec, 0, len(cands))
	for _, c := range cands {
		if c.port == "" || seen[c.port] {
			continue
		}
		seen[c.port] = true
		out = append(out, inboundPortSpec{Role: c.role, Port: c.port})
	}
	if len(out) == 0 {
		// 兜底：主端口纯 HTTP，保证服务始终可访问
		out = append(out, inboundPortSpec{Role: portRoleHTTP, Port: mainPort})
	}
	return out
}

// inboundPortSpec 一个实际监听的端口及其角色
type inboundPortSpec struct {
	Role string // http / https / mixed
	Port string
}

// needsTLS 该端口角色是否需要证书
func (s inboundPortSpec) needsTLS() bool {
	return s.Role == portRoleHTTPS || s.Role == portRoleMixed
}

// tlsHostList 生成自动证书需要覆盖的主机名/IP 列表（至少包含 localhost 与 127.0.0.1）
func tlsHostList(listenIP string) []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
		hosts = append(hosts, strings.TrimSpace(h))
	}
	if ip := strings.TrimSpace(listenIP); ip != "" {
		if parsed := net.ParseIP(ip); parsed != nil && !parsed.IsUnspecified() {
			hosts = append(hosts, ip)
		}
	}
	// 去重
	seen := make(map[string]bool, len(hosts))
	out := hosts[:0]
	for _, h := range hosts {
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

// autoCertPaths 自动证书文件路径
func autoCertPaths(dir string) (certFile, keyFile, caFile string) {
	if dir == "" {
		dir = defaultTLSCertDir
	}
	return filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"), filepath.Join(dir, "ca.crt")
}

// writePEMFile 以指定权限写入 PEM 文件（先写临时文件再原子替换，避免中断损坏）
func writePEMFile(path, blockType string, der []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		f.Close()
		os.Remove(path + ".tmp")
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(path + ".tmp")
		return err
	}
	return os.Rename(path+".tmp", path)
}

// loadCertFile 读取并解析 PEM 证书文件中的第一张证书
func loadCertFile(path string) (*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("不是有效的 PEM 证书文件: " + path)
	}
	return x509.ParseCertificate(block.Bytes)
}

// loadECKeyFile 读取 ECDSA 私钥（兼容 SEC1 与 PKCS#8）
func loadECKeyFile(path string) (*ecdsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			return nil, errors.New("不是有效的 PEM 私钥文件: " + path)
		}
		if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return k, nil
		}
		if k8, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if k, ok := k8.(*ecdsa.PrivateKey); ok {
				return k, nil
			}
		}
		data = rest
	}
}

// loadSignerFile 读取私钥文件，支持 ECDSA / RSA / Ed25519（SEC1 / PKCS#1 / PKCS#8）。
// ⚠️ 不支持带密码的私钥（Go 标准库不提供口令解密）——遇到时给出明确提示。
func loadSignerFile(path string) (crypto.Signer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	encrypted := false
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			break
		}
		if strings.Contains(block.Type, "ENCRYPTED") {
			encrypted = true
		}
		if !strings.Contains(block.Type, "PRIVATE KEY") {
			data = rest
			continue
		}
		if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return k, nil
		}
		if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			return k, nil
		}
		if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if signer, ok := k.(crypto.Signer); ok {
				return signer, nil
			}
			return nil, errors.New("私钥类型不受支持（仅支持 RSA / ECDSA / Ed25519）: " + path)
		}
		data = rest
	}
	if encrypted {
		return nil, errors.New("私钥被口令加密，无法直接使用——请在 XCA / OpenSSL 中导出「无密码（不加密）」的私钥: " + path)
	}
	return nil, errors.New("不是有效的 PEM 私钥文件: " + path)
}

// ecKeyMatchesCert 判断私钥是否与证书匹配
func ecKeyMatchesCert(cert *x509.Certificate, key *ecdsa.PrivateKey) bool {
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return false
	}
	return pub.X.Cmp(key.PublicKey.X) == 0 && pub.Y.Cmp(key.PublicKey.Y) == 0
}

// signerMatchesCert 判断任意私钥是否与证书公钥匹配
func signerMatchesCert(cert *x509.Certificate, signer crypto.Signer) bool {
	a, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil {
		return false
	}
	b, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return false
	}
	return bytes.Equal(a, b)
}

// randomSerial 生成 128 位随机证书序列号
func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}

// loadOrCreateCA 读取 CA 证书与私钥；不存在或损坏时重新生成（ECDSA P-256，有效期 10 年）
func loadOrCreateCA(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	if cert, err := loadCertFile(certPath); err == nil && cert.IsCA {
		if key, err := loadECKeyFile(keyPath); err == nil && ecKeyMatchesCert(cert, key) {
			return cert, key, nil
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Remote Convert Ollama Local CA", Organization: []string{"Remote Convert Ollama"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if err := writePEMFile(certPath, "CERTIFICATE", der, 0644); err != nil {
		return nil, nil, err
	}
	if err := writePEMFile(keyPath, "EC PRIVATE KEY", keyDER, 0600); err != nil {
		return nil, nil, err
	}
	fmt.Println("🔐 已生成自签名 CA 证书:", certPath)
	return cert, key, nil
}

// serverCertUsable 判断现有服务器证书能否继续复用（未临近过期 + 由当前 CA 签发 + 覆盖全部主机名）
func serverCertUsable(cert, ca *x509.Certificate, hosts []string) bool {
	if time.Now().After(cert.NotAfter.Add(-30 * 24 * time.Hour)) {
		return false
	}
	if err := cert.CheckSignatureFrom(ca); err != nil {
		return false
	}
	for _, h := range hosts {
		if err := cert.VerifyHostname(h); err != nil {
			return false
		}
	}
	return true
}

// createServerCert 用 CA 签发服务器证书（证书链 = 服务器证书 + CA 证书），有效期 3 年
func createServerCert(certPath, keyPath string, ca *x509.Certificate, caKey *ecdsa.PrivateKey, hosts []string) error {
	return createServerCertWith(certPath, keyPath, ca, caKey, nil, hosts)
}

// createServerCertWith 用任意类型的 CA 私钥签发服务器证书，并把 extraChain（中间证书等）一并写入证书链。
//
// 为什么需要它：XCA / OpenSSL 手工签发的证书常常**没有 SAN（Subject Alternative Name）**，
// 现代浏览器（Chrome 58+ / Edge）完全忽略 CN，只认 SAN → 必然报 NET::ERR_CERT_COMMON_NAME_INVALID。
// 这里用用户自己的 CA 私钥重签一张 SAN 完整、有效期 3 年的服务器证书，客户端无需重新信任 CA。
func createServerCertWith(certPath, keyPath string, ca *x509.Certificate, caKey crypto.Signer, extraChain [][]byte, hosts []string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := randomSerial()
	if err != nil {
		return err
	}
	cn := "localhost"
	if len(hosts) > 0 {
		cn = hosts[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Remote Convert Ollama"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(3, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}

	// 证书链文件：服务器证书 + CA 证书 + 额外中间证书
	var chain bytes.Buffer
	if err := pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		return err
	}
	if err := pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}); err != nil {
		return err
	}
	for _, extra := range extraChain {
		if len(extra) == 0 || bytes.Equal(extra, ca.Raw) {
			continue
		}
		if err := pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: extra}); err != nil {
			return err
		}
	}
	if err := os.WriteFile(certPath+".tmp", chain.Bytes(), 0644); err != nil {
		return err
	}
	if err := os.Rename(certPath+".tmp", certPath); err != nil {
		return err
	}
	return writePEMFile(keyPath, "EC PRIVATE KEY", keyDER, 0600)
}

// loadCAChain 读取 CA 文件：返回第一张证书（用于签名校验 / mTLS）与其余证书（仅用于补链）
func loadCAChain(path string) (*x509.Certificate, [][]byte, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, nil, err
	}
	var first *x509.Certificate
	var rest [][]byte
	raw := data
	for {
		block, next := pem.Decode(raw)
		if block == nil {
			break
		}
		raw = next
		if block.Type != "CERTIFICATE" {
			continue
		}
		if first == nil {
			c, perr := x509.ParseCertificate(block.Bytes)
			if perr != nil {
				return nil, nil, nil, perr
			}
			first = c
			continue
		}
		rest = append(rest, block.Bytes)
	}
	if first == nil {
		return nil, nil, nil, errors.New("CA 文件不含有效证书: " + path)
	}
	return first, rest, data, nil
}

// reissueServerCertIfNeeded 用用户提供的 CA 证书 + CA 私钥，重新签发一张 SAN 完整的服务器证书。
// 输出到 dir/server.crt 与 dir/server.key，返回实际使用的证书路径。
func reissueServerCertIfNeeded(st ServerTLS, dir string, hosts []string) (certFile, keyFile string, warnings []string, err error) {
	if st.CAFile == "" {
		return "", "", nil, errors.New("「用 CA 重签服务器证书」需要配置 CA 证书 CAFile")
	}
	if st.CAKeyFile == "" {
		return "", "", nil, errors.New("「用 CA 重签服务器证书」需要配置 CA 私钥 CAKeyFile（需无密码）")
	}
	caCert, extraChain, _, err := loadCAChain(st.CAFile)
	if err != nil {
		return "", "", nil, fmt.Errorf("读取 CA 证书失败: %w", err)
	}
	if !caCert.IsCA {
		return "", "", nil, errors.New("CAFile 里的第一张证书不是 CA 证书（缺少 BasicConstraints CA:TRUE）")
	}
	caKey, err := loadSignerFile(st.CAKeyFile)
	if err != nil {
		return "", "", nil, fmt.Errorf("读取 CA 私钥失败: %w", err)
	}
	if !signerMatchesCert(caCert, caKey) {
		return "", "", nil, errors.New("CA 私钥与 CA 证书不匹配，请检查是否选错了文件")
	}

	if dir == "" {
		dir = defaultTLSCertDir
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", "", nil, fmt.Errorf("创建证书目录失败: %w", err)
	}
	certFile = filepath.Join(dir, "server.crt")
	keyFile = filepath.Join(dir, "server.key")

	// 已存在由同一 CA 签发且 SAN 完整的证书 → 直接复用（避免每次启动都换证书）
	if existing, err := loadCertFile(certFile); err == nil {
		if existing.CheckSignatureFrom(caCert) == nil && serverCertUsable(existing, caCert, hosts) {
			return certFile, keyFile, nil, nil
		}
	}
	if err := createServerCertWith(certFile, keyFile, caCert, caKey, extraChain, hosts); err != nil {
		return "", "", nil, fmt.Errorf("重签服务器证书失败: %w", err)
	}
	fmt.Println("🔐 已用自定义 CA 重签服务器证书:", certFile)
	return certFile, keyFile, nil, nil
}

// serverCertWarnings 诊断服务器证书的常见问题（返回可直接展示给用户的中文提示）
func serverCertWarnings(leaf *x509.Certificate, chainLen int) []string {
	var warns []string
	now := time.Now()
	if len(leaf.DNSNames) == 0 && len(leaf.IPAddresses) == 0 {
		warns = append(warns, "证书缺少「使用者可选名称 SAN」扩展：Chrome / Edge 只认 SAN 不认 CN，访问时会报 NET::ERR_CERT_COMMON_NAME_INVALID。请开启「用 CA 重签服务器证书」，或用 XCA 重新签发并在「Subject Alternative Name」里填写 127.0.0.1 / localhost")
	}
	if now.After(leaf.NotAfter) {
		warns = append(warns, "服务器证书已过期（"+leaf.NotAfter.Format("2006-01-02")+"），请重签或续期")
	} else if now.Before(leaf.NotBefore) {
		warns = append(warns, "服务器证书尚未生效（生效时间 "+leaf.NotBefore.Format("2006-01-02 15:04")+"），请检查系统时间或证书")
	} else if leaf.NotAfter.Sub(now) < 30*24*time.Hour {
		warns = append(warns, "服务器证书将在 30 天内过期（"+leaf.NotAfter.Format("2006-01-02")+"），建议提前重签")
	}
	if chainLen <= 1 && !bytes.Equal(leaf.RawIssuer, leaf.RawSubject) {
		warns = append(warns, "服务器证书未携带中间证书：若客户端未预装中间 CA，会报「证书链不完整」。请把中间 CA 与根 CA 合并写入 CAFile")
	}
	if len(leaf.CRLDistributionPoints) == 0 && len(leaf.OCSPServer) == 0 {
		warns = append(warns, "证书不含吊销信息（CRL / OCSP）：Windows schannel 客户端（如 curl、.NET）可能报 CRYPT_E_NO_REVOCATION_CHECK；浏览器一般不受影响，命令行验证可加 --ssl-no-revoke")
	}
	return warns
}

// ensureAutoCert 确保自动证书存在且可用（必要时自动生成 / 续期），返回证书、私钥与 CA 路径
func ensureAutoCert(dir string, hosts []string) (certFile, keyFile, caFile string, err error) {
	if dir == "" {
		dir = defaultTLSCertDir
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", "", "", fmt.Errorf("创建证书目录失败: %w", err)
	}
	certFile, keyFile, caFile = autoCertPaths(dir)
	caCertPath := filepath.Join(dir, "ca.crt")
	caKeyPath := filepath.Join(dir, "ca.key")

	caCert, caKey, err := loadOrCreateCA(caCertPath, caKeyPath)
	if err != nil {
		return "", "", "", fmt.Errorf("加载/生成 CA 失败: %w", err)
	}

	// 现有服务器证书仍可用则不重建（避免每次启动都换证书导致客户端信任失效）
	if cert, err := loadCertFile(certFile); err == nil {
		if _, err := tls.LoadX509KeyPair(certFile, keyFile); err == nil && serverCertUsable(cert, caCert, hosts) {
			return certFile, keyFile, caFile, nil
		}
	}

	if err := createServerCert(certFile, keyFile, caCert, caKey, hosts); err != nil {
		return "", "", "", fmt.Errorf("签发服务器证书失败: %w", err)
	}
	fmt.Println("🔐 已生成服务器证书:", certFile)
	return certFile, keyFile, caFile, nil
}

// buildInboundTLSConfig 根据配置构建入站 TLS 配置。
// listenIP 用于自动证书生成时确定需要覆盖的 IP。
func buildInboundTLSConfig(st ServerTLS, listenIP string) (*tls.Config, error) {
	st = normalizeServerTLS(st)
	hosts := tlsHostList(listenIP)

	certFile, keyFile, caFile := st.CertFile, st.KeyFile, st.CAFile
	if st.CertMode == certModeAuto {
		var err error
		certFile, keyFile, caFile, err = ensureAutoCert(st.CertDir, hosts)
		if err != nil {
			return nil, err
		}
	} else {
		if certFile == "" || keyFile == "" {
			return nil, errors.New("证书文件与私钥文件路径不能为空")
		}
		// 用自定义 CA 重签：修正「缺少 SAN / 过期 / 主机名不匹配」的证书
		// （XCA 手动签发常常没有 SAN，浏览器会直接拒绝）
		if st.ReissueServerCert {
			newCert, newKey, warns, err := reissueServerCertIfNeeded(st, st.CertDir, hosts)
			if err != nil {
				return nil, err
			}
			certFile, keyFile = newCert, newKey
			for _, w := range warns {
				fmt.Println("⚠️ " + w)
			}
		}
	}
	if _, err := os.Stat(certFile); err != nil {
		return nil, fmt.Errorf("证书文件不可读: %w", err)
	}
	if _, err := os.Stat(keyFile); err != nil {
		return nil, fmt.Errorf("私钥文件不可读: %w", err)
	}

	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("加载证书失败（私钥可能带密码或格式不匹配）: %w", err)
	}

	var caPool *x509.CertPool
	if caFile != "" {
		if _, err := os.Stat(caFile); err != nil {
			return nil, fmt.Errorf("CA 证书文件不可读: %w", err)
		}
		caFirst, caRest, caPEM, err := loadCAChain(caFile)
		if err != nil {
			return nil, fmt.Errorf("读取 CA 证书失败: %w", err)
		}
		caPool = x509.NewCertPool()
		if !caPool.AppendCertsFromPEM(caPEM) {
			return nil, errors.New("CA 证书文件不是有效的 PEM 证书")
		}
		// 证书链里只有服务器证书时，把 CAFile 中的全部证书（CA + 中间证书）追加进去，
		// 客户端才能完整验证；注意跳过与链中已有的重复项。
		if len(cert.Certificate) == 1 {
			cert.Certificate = append(cert.Certificate, caFirst.Raw)
			for _, extra := range caRest {
				if !bytes.Equal(extra, caFirst.Raw) {
					cert.Certificate = append(cert.Certificate, extra)
				}
			}
		}
	}

	cfgTLS := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"h2", "http/1.1"},
	}
	if st.ClientAuth {
		if caPool == nil {
			return nil, errors.New("开启「要求客户端证书」时必须配置 CA 证书")
		}
		cfgTLS.ClientAuth = tls.RequireAndVerifyClientCert
		cfgTLS.ClientCAs = caPool
	}
	return cfgTLS, nil
}

// certFingerprint 返回证书 SHA-256 指纹（AA:BB:CC 形式，便于人工核对）
func certFingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	hexStr := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(hexStr)/2)
	for i := 0; i+1 < len(hexStr); i += 2 {
		parts = append(parts, hexStr[i:i+2])
	}
	return strings.Join(parts, ":")
}

// tlsCAInfo 证书状态视图（供配置页展示 CA 指纹与下载入口）
type tlsCAInfo struct {
	Available      bool     `json:"Available"`
	CertMode       string   `json:"CertMode"`
	CertFile       string   `json:"CertFile,omitempty"`
	KeyFile        string   `json:"KeyFile,omitempty"`
	CAFile         string   `json:"CAFile,omitempty"`
	Subject        string   `json:"Subject,omitempty"`
	Issuer         string   `json:"Issuer,omitempty"`
	Fingerprint    string   `json:"Fingerprint,omitempty"`
	NotAfter       string   `json:"NotAfter,omitempty"`
	ServerDomains  []string `json:"ServerDomains,omitempty"`
	ServerNotAfter string   `json:"ServerNotAfter,omitempty"`
	ServerSubject  string   `json:"ServerSubject,omitempty"`
	ServerIssuer   string   `json:"ServerIssuer,omitempty"`
	ChainLength    int      `json:"ChainLength,omitempty"`
	Reissued       bool     `json:"Reissued"`
	Warnings       []string `json:"Warnings,omitempty"`
	Error          string   `json:"Error,omitempty"`
	Downloadable   bool     `json:"Downloadable"`
}

// buildTLSInfo 读取证书文件并生成配置页展示信息（不生成证书，仅在保存/启动时生成）
func buildTLSInfo(st ServerTLS, listenIP string) tlsCAInfo {
	st = normalizeServerTLS(st)
	info := tlsCAInfo{Available: false, CertMode: st.CertMode, CertFile: st.CertFile, KeyFile: st.KeyFile, CAFile: st.CAFile}
	certFile, caFile := st.CertFile, st.CAFile
	if st.CertMode == certModeAuto {
		certFile, _, caFile = autoCertPaths(st.CertDir)
		info.CertFile = certFile
		info.CAFile = caFile
	} else if st.ReissueServerCert {
		// 重签模式：运行时实际使用的是 CertDir 下的重签证书
		dir := st.CertDir
		if dir == "" {
			dir = defaultTLSCertDir
		}
		if reissued := filepath.Join(dir, "server.crt"); fileExists(reissued) {
			certFile = reissued
			info.CertFile = reissued
			info.Reissued = true
		}
	}

	leaf, err := loadCertFile(certFile)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Available = true
	info.Subject = leaf.Subject.String()
	info.Issuer = leaf.Issuer.String()
	info.ServerSubject = leaf.Subject.String()
	info.ServerIssuer = leaf.Issuer.String()
	info.ServerNotAfter = leaf.NotAfter.Format("2006-01-02")
	info.ServerDomains = append(leaf.DNSNames, func() []string {
		out := make([]string, 0, len(leaf.IPAddresses))
		for _, ip := range leaf.IPAddresses {
			out = append(out, ip.String())
		}
		return out
	}()...)

	// 统计证书链长度（文件里写了多少张证书）
	chainLen := 1
	if data, err := os.ReadFile(certFile); err == nil {
		chainLen = bytes.Count(data, []byte("-----BEGIN CERTIFICATE-----"))
	}
	info.ChainLength = chainLen
	info.Warnings = serverCertWarnings(leaf, chainLen)

	caCert := leaf
	if caFile != "" {
		if c, err := loadCertFile(caFile); err == nil {
			caCert = c
			info.Downloadable = true
		}
	}
	info.Fingerprint = certFingerprint(caCert)
	info.NotAfter = caCert.NotAfter.Format("2006-01-02")
	return info
}

// fileExists 判断文件是否存在（不区分是否可读）
func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// ==================== 同端口 HTTP / HTTPS 自适应监听 ====================

// peekedConn 把已经预读过的字节回放给上层（用于协议探测后的明文 HTTP 连接）
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(b []byte) (int, error) { return c.r.Read(b) }

// detectListener 同端口协议自适应监听器：
// 读首个字节判断是否为 TLS 握手记录（0x16），是则按 TLS 处理，否则按明文 HTTP 处理。
//
// 两种用途：
//   - 混合端口（mode=portRoleMixed）：明文照常交给 HTTP 服务，一个端口两用
//   - HTTPS 端口（mode=portRoleHTTPS）：明文请求不发服务，而是返回 308 重定向到
//     https://同一端口（redirect=true 时），这样用户误用 http:// 访问也能自动跳转
//
// ⚠️ 协议探测在独立 goroutine 中完成：若在 Accept 里同步 Peek，
// 一个只连不发数据的慢连接就会卡住整个 Accept 循环（其它客户端全部排队）。
type detectListener struct {
	net.Listener
	tlsCfg    *tls.Config
	mode      string // portRoleMixed / portRoleHTTPS
	redirect  bool   // HTTPS 端口遇到明文时是否 308 重定向
	portLabel string // 用于拼接重定向地址
	connCh    chan detectResult
	done      chan struct{}
	closeOnce sync.Once
}

// detectResult 协议探测结果
type detectResult struct {
	conn net.Conn
	err  error
}

// newMixedListener 创建混合端口监听器（同端口 HTTP + HTTPS）
func newMixedListener(ln net.Listener, tlsCfg *tls.Config, port string) *detectListener {
	return newDetectListener(ln, tlsCfg, portRoleMixed, true, port)
}

// newHTTPSPortListener 创建纯 HTTPS 端口监听器（明文请求自动重定向，或返回 400）
func newHTTPSPortListener(ln net.Listener, tlsCfg *tls.Config, redirect bool, port string) *detectListener {
	return newDetectListener(ln, tlsCfg, portRoleHTTPS, redirect, port)
}

func newDetectListener(ln net.Listener, tlsCfg *tls.Config, mode string, redirect bool, port string) *detectListener {
	l := &detectListener{
		Listener:  ln,
		tlsCfg:    tlsCfg,
		mode:      mode,
		redirect:  redirect,
		portLabel: port,
		connCh:    make(chan detectResult, 256),
		done:      make(chan struct{}),
	}
	go l.loop()
	return l
}

func (l *detectListener) loop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			select {
			case <-l.done:
				return
			case l.connCh <- detectResult{err: err}:
			}
			// Accept 连续报错时稍作退避，避免忙循环
			select {
			case <-l.done:
				return
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		go func(c net.Conn) {
			conn, ok := l.wrap(c)
			if !ok {
				return // wrap 内部已处理（重定向 / 直接关闭）
			}
			select {
			case <-l.done:
				_ = conn.Close()
			case l.connCh <- detectResult{conn: conn}:
			default:
				_ = conn.Close() // 队列满（极端情况）：丢弃连接，让客户端重连
			}
		}(c)
	}
}

// Accept 从探测结果队列取已就绪的连接
func (l *detectListener) Accept() (net.Conn, error) {
	select {
	case <-l.done:
		return nil, net.ErrClosed
	case res := <-l.connCh:
		if res.err != nil {
			return nil, res.err
		}
		return res.conn, nil
	}
}

func (l *detectListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	return l.Listener.Close()
}

// wrap 探测首字节：TLS 握手 → 按 TLS 处理；否则按明文处理
func (l *detectListener) wrap(c net.Conn) (net.Conn, bool) {
	// 首个字节探测：TLS 1.x 握手记录类型为 0x16（SSLv2 ClientHello 为 0x80，极为罕见，按明文处理）
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReaderSize(c, 4096)
	first, err := br.Peek(1)
	_ = c.SetReadDeadline(time.Time{})
	if err != nil {
		_ = c.Close()
		return nil, false
	}
	pc := &peekedConn{Conn: c, r: br}
	if first[0] == 0x16 {
		return tls.Server(pc, l.tlsCfg), true
	}
	// 明文 HTTP
	if l.mode == portRoleHTTPS {
		go l.handlePlainHTTP(c, br)
		return nil, false
	}
	return pc, true // 混合端口：明文照常交给 HTTP 服务
}

// handlePlainHTTP 处理「用 http:// 访问 HTTPS 端口」的明文请求：
// 默认返回 308 永久重定向到 https://同一端口（保留原始路径与查询串），
// 关闭重定向时返回 400 并说明原因。响应后立即关闭连接。
func (l *detectListener) handlePlainHTTP(c net.Conn, br *bufio.Reader) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))

	// 读请求行：METHOD SP request-target SP HTTP/x.y
	line, err := br.ReadString('\n')
	if err != nil {
		return
	}
	// 丢弃剩余请求头（最多 64KB，避免被恶意连接拖住），同时记下 Host 头
	hostHeader := ""
	for total := 0; total < 64<<10; {
		h, err := br.ReadString('\n')
		if err != nil {
			break
		}
		total += len(h)
		if h == "\r\n" || h == "\n" {
			break
		}
		if i := strings.IndexByte(h, ':'); i > 0 {
			if strings.EqualFold(strings.TrimSpace(h[:i]), "Host") {
				hostHeader = strings.TrimSpace(strings.TrimRight(h[i+1:], "\r\n"))
			}
		}
	}

	fields := strings.Fields(strings.TrimRight(line, "\r\n"))
	method, target := "GET", "/"
	if len(fields) >= 1 {
		method = fields[0]
	}
	if len(fields) >= 2 {
		target = fields[1]
	}

	if !l.redirect {
		msg := "此端口仅提供 HTTPS 加密服务，请改用 https:// 访问（明文 HTTP 已被拒绝）\n"
		fmt.Fprintf(c, "HTTP/1.1 400 Bad Request\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			len(msg), msg)
		return
	}

	// 绝对形式（GET http://host/path HTTP/1.1）时取其中的 path
	path := target
	if i := strings.Index(path, "://"); i >= 0 {
		if j := strings.Index(path[i+3:], "/"); j >= 0 {
			path = path[i+3+j:]
		} else {
			path = "/"
		}
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	// 重定向目标主机：优先用客户端请求的 Host 头（保留它访问用的 IP / 域名），
	// 去掉其中原有端口后换成 HTTPS 端口 —— 这样局域网 IP 访问也能跳到正确的地址
	host := l.portLabel
	if hostHeader != "" {
		h := hostHeader
		if strings.HasPrefix(h, "[") { // IPv6 字面量 [::1]:port
			if end := strings.Index(h, "]"); end > 0 {
				h = h[:end+1]
			}
		} else if i := strings.LastIndex(h, ":"); i > 0 {
			h = h[:i] // 去掉端口
		}
		if strings.TrimSpace(h) != "" {
			host = strings.TrimSpace(h)
		}
	}
	// 没有 Host 头时退回配置的监听 IP；0.0.0.0 / :: 这类通配地址对客户端无意义，用 localhost
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = cfg.IP
		if host == "" || host == "0.0.0.0" || host == "::" {
			host = "localhost"
		}
	}
	location := "https://" + joinHostPort(host, l.portLabel) + path

	body := ""
	status := "308 Permanent Redirect"
	if method == "HEAD" {
		body = ""
	} else {
		body = "Redirecting to " + location + "\n"
	}
	fmt.Fprintf(c, "HTTP/1.1 %s\r\nLocation: %s\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		status, location, len(body), body)
	fmt.Printf("🔁 明文访问 HTTPS 端口 %s → 已重定向至 %s\n", l.portLabel, location)
}

// joinHostPort 拼接 host:port（IP 含冒号时加方括号，默认端口省略）
func joinHostPort(host, port string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "localhost"
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	if port == "" {
		return host
	}
	if port == "443" {
		return host
	}
	return host + ":" + port
}

// ==================== 过载保护：并发闸门 ====================
// proxySem 并发信号量（带缓冲 channel 充当计数信号量）。
//
// 热更新策略：容量变化时换一个新的 channel，老 channel 不关闭——
// 已经持有旧槽位的请求在 releaseProxySlot 时归还到自己当初获取的那个 channel，
// 因此调整并发数既不会 panic，也不会阻塞任何在途请求。
var (
	proxySemMu sync.RWMutex
	proxySem   = make(chan struct{}, defaultProxyLimit.MaxConcurrent)
)

// getProxySem 取当前并发信号量（读锁保护引用替换）
func getProxySem() chan struct{} {
	proxySemMu.RLock()
	defer proxySemMu.RUnlock()
	return proxySem
}

// applyProxyLimitConfig 应用并发上限：容量变化时重建信号量，立即生效。
// 不限制并发时建容量 1 的占位信号量（acquireProxySlot 不会用到它）。
func applyProxyLimitConfig(pl ProxyLimit) {
	pl = normalizeProxyLimit(pl)
	size := pl.MaxConcurrent
	if !pl.LimitConcurrency || size <= 0 || size > 4096 {
		size = 1
	}
	proxySemMu.Lock()
	if cap(proxySem) != size {
		proxySem = make(chan struct{}, size)
	}
	proxySemMu.Unlock()
}

// acquireProxySlot 获取一个并发槽位。返回的 channel 必须原样传给 releaseProxySlot。
// 排队超过 QueueTimeoutSec 或客户端断开时返回 false。
//
// 两个开关均为 false 时不限制：
//   - LimitConcurrency=false：直接放行，返回 nil channel（releaseProxySlot 对 nil 安全）
//   - LimitQueueTimeout=false：排队不限时，只等客户端断开
func acquireProxySlot(ctx context.Context) (chan struct{}, bool) {
	// 不限并发：不占任何槽位，直接放行
	if !cfg.ProxyLimit.LimitConcurrency {
		return nil, true
	}
	ch := getProxySem()
	if !cfg.ProxyLimit.LimitQueueTimeout {
		// 排队不限时：只等槽位或客户端断开
		select {
		case ch <- struct{}{}:
			return ch, true
		case <-ctx.Done():
			return nil, false
		}
	}
	timeoutSec := cfg.ProxyLimit.QueueTimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultProxyLimit.QueueTimeoutSec
	}
	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()
	select {
	case ch <- struct{}{}:
		return ch, true
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}

// releaseProxySlot 归还并发槽位（必须用 acquireProxySlot 返回的那个 channel）
func releaseProxySlot(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case <-ch:
	default:
		// 槽位已被归还（理论上不会发生）：静默忽略，绝不阻塞请求收尾
	}
}

// errRequestBodyTooLarge 请求体超过 ProxyLimit.MaxRequestBodyMB
var errRequestBodyTooLarge = errors.New("request body too large")

// drainMaxBytes 超限时最多丢弃的请求体字节数（让客户端能读到 413 响应）。
//
// 为什么要丢：客户端还在发送大请求体时，若服务端直接返回并关连接，
// Go 的 net/http 只能读掉 256KB，剩余部分会导致连接被 RST，
// 客户端看到的是“连接被重置”而不是我们的 413 +中文提示。
// 丢到 Discard 不占内存（内置 32KB 缓冲区），但会消耗带宽，因此设上限。
const drainMaxBytes = 64 << 20 // 最多丢弃 64MB

// drainRequestBody 丢弃请求体剩余部分（有上限），确保错误响应能被客户端读到
func drainRequestBody(r *http.Request) {
	if r == nil || r.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, drainMaxBytes))
}

// readRequestBodyLimited 读取请求体，超过 ProxyLimit.MaxRequestBodyMB 时返回 errRequestBodyTooLarge。
// LimitRequestBody=false 表示不限制。
// 同时防住两种形态：① 声明了超大 Content-Length（直接拒绝，一字节不读）
// ② 未声明长度（chunked）的超大请求（LimitReader 多读 1 字节判断是否超限）
func readRequestBodyLimited(r *http.Request) ([]byte, error) {
	if !cfg.ProxyLimit.LimitRequestBody {
		return io.ReadAll(r.Body)
	}
	limitMB := cfg.ProxyLimit.MaxRequestBodyMB
	if limitMB <= 0 {
		limitMB = defaultProxyLimit.MaxRequestBodyMB
	}
	limitBytes := int64(limitMB) * 1024 * 1024
	if r.ContentLength > limitBytes {
		return nil, errRequestBodyTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limitBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limitBytes {
		return nil, errRequestBodyTooLarge
	}
	return body, nil
}

// writeOverloadError 返回过载保护拒绝响应（按端点风格选择错误格式，与鉴权失败保持一致）。
// status 取 503（并发排队超时）或 413（请求体过大）。
func writeOverloadError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if status == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "5")
	}
	w.WriteHeader(status)
	if strings.HasPrefix(r.URL.Path, "/v1/messages") {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"type": "error",
			"error": map[string]string{
				"type":    "overloaded_error",
				"message": msg,
			},
		})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/") {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]interface{}{
				"message": msg,
				"type":    "server_error",
				"param":   nil,
				"code":    "overloaded",
			},
		})
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// ConnPool 上游连接池设置（HTTP/2 + keep-alive 连接复用）
// 各字段为 0 时回退为内置默认值；保存后立即生效（重建连接池，无需重启）
type ConnPool struct {
	MaxIdleConns           int  `json:"MaxIdleConns"`           // 全局最大空闲连接数
	MaxIdleConnsPerHost    int  `json:"MaxIdleConnsPerHost"`    // 每上游主机最大空闲连接数
	MaxConnsPerHost        int  `json:"MaxConnsPerHost"`        // 每上游主机最大并发连接数
	IdleConnTimeoutSec     int  `json:"IdleConnTimeoutSec"`     // 空闲连接回收时间（秒）
	TLSHandshakeTimeoutSec int  `json:"TLSHandshakeTimeoutSec"` // TLS 握手超时（秒）
	ForceHTTP2             bool `json:"ForceHTTP2"`             // 强制协商 HTTP/2（HTTPS 上游）
}

// defaultConnPool 连接池内置默认值
var defaultConnPool = ConnPool{
	MaxIdleConns:           100,
	MaxIdleConnsPerHost:    32,
	MaxConnsPerHost:        64,
	IdleConnTimeoutSec:     90,
	TLSHandshakeTimeoutSec: 10,
	ForceHTTP2:             true,
}

// normalizeConnPool 将 0 值字段回退为默认值，保证配置合法
func normalizeConnPool(cp ConnPool) ConnPool {
	if cp.MaxIdleConns <= 0 {
		cp.MaxIdleConns = defaultConnPool.MaxIdleConns
	}
	if cp.MaxIdleConnsPerHost <= 0 {
		cp.MaxIdleConnsPerHost = defaultConnPool.MaxIdleConnsPerHost
	}
	if cp.MaxConnsPerHost <= 0 {
		cp.MaxConnsPerHost = defaultConnPool.MaxConnsPerHost
	}
	if cp.IdleConnTimeoutSec <= 0 {
		cp.IdleConnTimeoutSec = defaultConnPool.IdleConnTimeoutSec
	}
	if cp.TLSHandshakeTimeoutSec <= 0 {
		cp.TLSHandshakeTimeoutSec = defaultConnPool.TLSHandshakeTimeoutSec
	}
	return cp
}

var requestCount int64
var clear map[string]func() //创建一个用于存储清除函数的映射

var cfg Config

// sharedTransport 全局共享 HTTP 传输层（连接池）：
// 所有 http.Client 共用，最大化连接复用（keep-alive），
// 支持 HTTP/2 自动协商（ForceAttemptHTTP2），避免高并发时频繁重建 TCP/TLS 连接。
// 连接池参数可通过配置页 ConnPool 调整，保存后由 applyConnPoolConfig 重建替换。
var (
	sharedTransport   = newTransportFromConnPool(defaultConnPool)
	sharedTransportMu sync.RWMutex
)

// newTransportFromConnPool 按连接池配置构建 http.Transport
func newTransportFromConnPool(cp ConnPool) *http.Transport {
	return &http.Transport{
		MaxIdleConns:          cp.MaxIdleConns,
		MaxIdleConnsPerHost:   cp.MaxIdleConnsPerHost,
		MaxConnsPerHost:       cp.MaxConnsPerHost,
		IdleConnTimeout:       time.Duration(cp.IdleConnTimeoutSec) * time.Second,
		TLSHandshakeTimeout:   time.Duration(cp.TLSHandshakeTimeoutSec) * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     cp.ForceHTTP2,
	}
}

// getSharedTransport 获取当前共享 Transport（读锁保护引用替换）
func getSharedTransport() *http.Transport {
	sharedTransportMu.RLock()
	defer sharedTransportMu.RUnlock()
	return sharedTransport
}

// applyConnPoolConfig 应用连接池配置：重建 Transport 并原子替换引用，
// 旧连接池的空闲连接被关闭，正在进行的请求不受影响（继续用旧 Transport）。
// 每次请求创建 client 时通过 getSharedTransport 读取，新请求立即用新参数。
func applyConnPoolConfig(cp ConnPool) {
	cp = normalizeConnPool(cp)
	t := newTransportFromConnPool(cp)
	sharedTransportMu.Lock()
	old := sharedTransport
	sharedTransport = t
	sharedTransportMu.Unlock()
	old.CloseIdleConnections()
	fmt.Printf("🔌 连接池已更新: 空闲=%d 每主机空闲=%d 每主机上限=%d 空闲超时=%ds TLS超时=%ds HTTP2=%v\n",
		cp.MaxIdleConns, cp.MaxIdleConnsPerHost, cp.MaxConnsPerHost,
		cp.IdleConnTimeoutSec, cp.TLSHandshakeTimeoutSec, cp.ForceHTTP2)
}

// modelMetaCache 上游模型元数据缓存，避免每次请求都调用 /v1/models。
// 配置加载/保存时刷新（getModelMetaCache 内部按需惰性刷新 + 配置变更时主动失效）。
var (
	modelMetaCache     map[string]upstreamModelMeta
	modelMetaCacheInit bool
	modelMetaCacheMu   sync.Mutex
)

// invalidateModelMetaCache 使模型元数据缓存失效，下次请求时重新获取
func invalidateModelMetaCache() {
	modelMetaCacheMu.Lock()
	modelMetaCacheInit = false
	modelMetaCacheMu.Unlock()
}

// getModelMetaCache 获取模型元数据缓存（惰性初始化；配置变更后可调用 invalidateModelMetaCache 刷新）
func getModelMetaCache() map[string]upstreamModelMeta {
	modelMetaCacheMu.Lock()
	defer modelMetaCacheMu.Unlock()
	if !modelMetaCacheInit {
		modelMetaCache = fetchUpstreamModelMeta()
		modelMetaCacheInit = true
	}
	return modelMetaCache
}

// getModelMetaFor 获取指定模型的元数据，未知模型返回默认值
func getModelMetaFor(model string) (int64, int64) {
	meta := getModelMetaCache()[model]
	ctxLen := meta.ContextLength
	maxOut := meta.MaxOutputTokens
	if ctxLen <= 0 {
		ctxLen = defaultContextLength()
	}
	if maxOut <= 0 {
		maxOut = defaultMaxOutputTokens()
	}
	return ctxLen, maxOut
}

// storedOpenAIKey 保存 config.json 中持久化的 OPENAI_KEY（加密格式），
// 供配置管理页面在用户未修改密钥时原样写回，避免密钥丢失
var storedOpenAIKey string

// storedWebConfigPassword 保存 config.json 中持久化的 WebConfigPassword（加密格式），
// 供配置管理页面在用户未修改密码时原样写回，避免密码丢失
var storedWebConfigPassword string

// storedProxyAPIKeys 保存 config.json 中持久化的 ProxyAPIKeys（加密格式），
// 供配置管理页面保存时按 KeyRef 匹配「留空保持」的原加密值，避免密钥丢失
var storedProxyAPIKeys []ProxyAPIKeyEntry

// defaultProxyKeyName 代理密钥名称缺省值（旧配置迁移/空名称兜底）
const defaultProxyKeyName = "默认"

// proxyKeyRef 计算加密密钥的引用值（SHA-256 前 16 位十六进制）。
// 前端保存时「留空保持」回传该引用，后端据此匹配原加密值（前端不接触加密值本身）。
func proxyKeyRef(encrypted string) string {
	if encrypted == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(encrypted))
	return hex.EncodeToString(sum[:])[:16]
}

// proxyKeysHasValid 是否存在启用且已设置密钥的条目（总开关开启但无有效密钥时鉴权不生效）
func proxyKeysHasValid() bool {
	for _, e := range cfg.ProxyAPIKeys {
		if e.Enable && e.Key != "" {
			return true
		}
	}
	return false
}

// ==================== DeepSeek 思考模式：reasoning_content 跨请求追踪 ====================
//
// 背景：DeepSeek 思考模式要求客户端下次请求时把上一轮的 reasoning_content 传回上游，
// 但部分客户端（Cherry Studio 等）不会自动带上，因此网关在转发时做兜底注入。
//
// ⚠️ 旧实现是一个全局字符串变量，存在三个严重问题：
//
//	① 多模型串号：deepseek 的推理内容会被注入给 gpt-4o 等不相干的模型
//	② 多客户端串号：A 客户端的推理内容会注入到 B 客户端的请求里
//	③ 历史污染：给所有 assistant 消息都塞同一段推理（应只给最后一条）
//
// 现改为按 【会话(IP+UA指纹) | 模型ID】 隔离：
//   - 按模型隔离 → 推理内容绝不会跨模型串号（按模型ID严格匹配）
//   - 保留有效期 → 思考内容只对紧接的下一轮有意义，超时自动失效
//   - 条数上限   → 防止长期运行后 map 无限增长
const (
	reasoningMaxEntries = 256              // 最多跟踪的「会话|模型」组合数
	reasoningTTL        = 30 * time.Minute // 记录有效期（超过则视为陈旧，不再注入）
)

// 上游推理文本的字段名候选（按优先级从高到低）：
//
//	reasoning_content —— DeepSeek 官方 API 与多数中转使用
//	reasoning         —— ollama / 部分自建网关使用（本机实测占样本 90%+）
//
// 此前只认 reasoning_content，导致 reasoning 类型的上游思考内容完全不被
// 网关感知：不累积、不做 reasoning_text 兼容映射、不计入输出 token 估算、
// 也无法进入跨请求兜底注入。统一在此归一化，所有调用点共用同一套判定。
var reasoningFieldNames = []string{"reasoning_content", "reasoning"}

// reasoningFieldOf 从 delta / message 等 map 中提取推理文本。
// 返回实际命中的字段名与文本；两者都没命中返回 ("", "")。
// 空字符串一律跳过——上游常以空串占位，不应视为有效推理内容。
func reasoningFieldOf(m map[string]interface{}) (key string, text string) {
	if m == nil {
		return "", ""
	}
	for _, k := range reasoningFieldNames {
		if v, ok := m[k].(string); ok && v != "" {
			return k, v
		}
	}
	return "", ""
}

// hasReasoningField 判断消息里是否已经带有推理字段（键存在即算，含空串），
// 用于「客户端自带就不覆盖」的判断，兼容 reasoning_content / reasoning 两种命名。
func hasReasoningField(m map[string]interface{}) bool {
	if m == nil {
		return false
	}
	for _, k := range reasoningFieldNames {
		if _, has := m[k]; has {
			return true
		}
	}
	return false
}

type reasoningEntry struct {
	content string
	at      time.Time
}

var lastReasoning = struct {
	sync.Mutex
	m map[string]reasoningEntry
}{m: make(map[string]reasoningEntry)}

// reasoningKey 生成 reasoning 记录的键：会话(IP+UA指纹) + 模型ID。
// 返回空串表示无法定位（缺少请求或模型），调用方应跳过存取。
func reasoningKey(r *http.Request, model string) string {
	if r == nil || model == "" {
		return ""
	}
	return clientSessionKey(r) + "|" + model
}

// setLastReasoning 保存某会话某模型最近一轮的 reasoning_content。
// 超上限时先清理过期项，仍超限则淘汰最旧的一条。
func setLastReasoning(r *http.Request, model, rc string) {
	if rc == "" {
		return
	}
	key := reasoningKey(r, model)
	if key == "" {
		return
	}
	now := time.Now()

	lastReasoning.Lock()
	defer lastReasoning.Unlock()
	if len(lastReasoning.m) >= reasoningMaxEntries {
		for k, e := range lastReasoning.m {
			if now.Sub(e.at) > reasoningTTL {
				delete(lastReasoning.m, k)
			}
		}
		if len(lastReasoning.m) >= reasoningMaxEntries {
			oldestKey := ""
			var oldestAt time.Time
			first := true
			for k, e := range lastReasoning.m {
				if first || e.at.Before(oldestAt) {
					oldestKey, oldestAt, first = k, e.at, false
				}
			}
			if oldestKey != "" {
				delete(lastReasoning.m, oldestKey)
			}
		}
	}
	lastReasoning.m[key] = reasoningEntry{content: rc, at: now}
}

// getLastReasoning 取某会话某模型最近一轮的 reasoning_content，
// 取不到或已超过有效期时返回空串（调用方据此跳过注入）。
func getLastReasoning(r *http.Request, model string) string {
	key := reasoningKey(r, model)
	if key == "" {
		return ""
	}
	lastReasoning.Lock()
	defer lastReasoning.Unlock()
	e, ok := lastReasoning.m[key]
	if !ok {
		return ""
	}
	if time.Since(e.at) > reasoningTTL {
		delete(lastReasoning.m, key)
		return ""
	}
	return e.content
}

const encryptedKeyPrefix = "已加密|"

const (
	streamModePreserve    = "preserve"
	streamModeForceStream = "force_stream"
	streamModeForceClose  = "force_close"
)

// 这个 UUID 是用来增强加密安全性的，确保同一台机器上的加密结果不同于其他机器。它不会泄露任何敏感信息。
// 推荐生成网站 https://www.uuidgenerator.net/ 生成一个随机的 UUID 来替换这个值。
const secretUUID = "vancat-10a8bca6-fe6f-4bcd-8c9a-9a27d6ec1b16"

// 上下文默认值，当上游 API 未返回模型元数据时使用（内置兜底值）。
// 用户可在 config.json / 配置页的 DefaultContextLength、DefaultMaxOutputTokens 覆盖，
// 运行时统一通过 defaultContextLength() / defaultMaxOutputTokens() 读取。
const (
	builtinDefaultContextLength   int64 = 1000000
	builtinDefaultMaxOutputTokens int64 = 384000
)

// defaultContextLength 返回全局默认上下文长度（配置优先，未配置/非法时回退内置值）。
func defaultContextLength() int64 {
	if cfg.DefaultContextLength > 0 {
		return cfg.DefaultContextLength
	}
	return builtinDefaultContextLength
}

// defaultMaxOutputTokens 返回全局默认最大输出 token（配置优先，未配置/非法时回退内置值）。
func defaultMaxOutputTokens() int64 {
	if cfg.DefaultMaxOutputTokens > 0 {
		return cfg.DefaultMaxOutputTokens
	}
	return builtinDefaultMaxOutputTokens
}

// normalizeDefaultModelLimits 规范化全局默认上下文/输出上限：<=0 回退内置默认值。
func normalizeDefaultModelLimits(c *Config) {
	if c.DefaultContextLength <= 0 {
		c.DefaultContextLength = builtinDefaultContextLength
	}
	if c.DefaultMaxOutputTokens <= 0 {
		c.DefaultMaxOutputTokens = builtinDefaultMaxOutputTokens
	}
}

// OllamaToolCall 是 Ollama 格式的工具调用
// ID 非标准 Ollama 字段（omitempty），用于在响应中保留上游 tool_call id：
// 客户端回传 assistant 消息时可直接配对，避免 tool 消息与 tool_calls 关联断裂导致 Agent 死循环
type OllamaToolCall struct {
	ID       string `json:"id,omitempty"`
	Function struct {
		Name      string      `json:"name"`
		Arguments interface{} `json:"arguments"` // JSON 对象（非字符串）
	} `json:"function"`
}

// OpenAIToolCall 是 OpenAI 格式的工具调用
type OpenAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // JSON 字符串
	} `json:"function"`
}

// Choice 用于非流式响应的 choice
type Choice struct {
	Index        int                    `json:"index"`
	Message      map[string]interface{} `json:"message"`
	Text         string                 `json:"text"`
	Delta        map[string]interface{} `json:"delta,omitempty"`
	FinishReason *string                `json:"finish_reason"`
}

// OpenAIResp 用于非流式响应
type OpenAIResp struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Created int64    `json:"created"`
	Model   string   `json:"model"`
	Choices []Choice `json:"choices"`
}

// -------------------- Anthropic Messages API 类型 --------------------

type AnthropicReq struct {
	Model         string                 `json:"model"`
	Messages      []AnthropicMessage     `json:"messages"`
	System        interface{}            `json:"system,omitempty"` // string 或 []{type, text}
	MaxTokens     int                    `json:"max_tokens"`
	Stream        bool                   `json:"stream,omitempty"`
	Temperature   *float64               `json:"temperature,omitempty"`
	TopP          *float64               `json:"top_p,omitempty"`
	StopSequences []string               `json:"stop_sequences,omitempty"`
	Metadata      map[string]interface{} `json:"metadata,omitempty"`
	Tools         []interface{}          `json:"tools,omitempty"`
	ToolChoice    interface{}            `json:"tool_choice,omitempty"`
}

type AnthropicMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"` // string 或 []AnthropicContentBlock
}

type AnthropicContentBlock struct {
	Type   string              `json:"type"`
	Text   string              `json:"text,omitempty"`
	Source *AnthropicImgSource `json:"source,omitempty"` // 图片块
}

type AnthropicImgSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type AnthropicResp struct {
	ID           string               `json:"id"`
	Type         string               `json:"type"`
	Role         string               `json:"role"`
	Content      []AnthropicRespBlock `json:"content"`
	Model        string               `json:"model"`
	StopReason   string               `json:"stop_reason"`
	StopSequence *string              `json:"stop_sequence"`
	Usage        AnthropicUsage       `json:"usage"`
}

type AnthropicRespBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type AnthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// OpenAI 标准响应结构（含 usage）
type OpenAIUsageResp struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// OpenAI 流式 chunk
type OpenAIChunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role    string `json:"role,omitempty"`
			Content string `json:"content,omitempty"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		// 缓存命中 token 数（OpenAI 规范：usage.prompt_tokens_details.cached_tokens）
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details,omitempty"`
		// DeepSeek 官方 API 缓存命中字段
		PromptCacheHitTokens int `json:"prompt_cache_hit_tokens,omitempty"`
		// Anthropic 规范缓存命中字段
		CacheReadInputTokens int `json:"cache_read_input_tokens,omitempty"`
	} `json:"usage,omitempty"`
}

// OpenAIDeltaToolCall 是流式 delta 中的 tool_call 片段
type OpenAIDeltaToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

func extractContent(resp *OpenAIResp) string {
	if len(resp.Choices) == 0 {
		return ""
	}
	ch := resp.Choices[0]

	if msg, ok := ch.Message["content"].(string); ok && msg != "" {
		return msg
	}
	if ch.Text != "" {
		return ch.Text
	}
	if delta, ok := ch.Delta["content"].(string); ok && delta != "" {
		return delta
	}
	return ""
}

// extractToolCalls 从 OpenAI 响应中提取 tool_calls 并转为 Ollama 格式
// 保留上游 tool_call id（空则生成 call_N 兜底），客户端回传 assistant 消息时
// 可与 tool 消息的 tool_call_id 严格配对，避免 Agent 死循环
func extractToolCalls(msg map[string]interface{}) []OllamaToolCall {
	tcRaw, ok := msg["tool_calls"]
	if !ok {
		return nil
	}

	tcList, ok := tcRaw.([]interface{})
	if !ok {
		return nil
	}

	var result []OllamaToolCall
	seq := 0
	for _, tc := range tcList {
		tcMap, ok := tc.(map[string]interface{})
		if !ok {
			continue
		}
		// 提取 function
		funcRaw, ok := tcMap["function"]
		if !ok {
			continue
		}
		funcMap, ok := funcRaw.(map[string]interface{})
		if !ok {
			continue
		}

		var otc OllamaToolCall
		otc.ID, _ = tcMap["id"].(string)
		if otc.ID == "" {
			seq++
			otc.ID = fmt.Sprintf("call_%d", seq)
		}
		name, _ := funcMap["name"].(string)
		otc.Function.Name = name

		// arguments 在 OpenAI 中是 JSON 字符串，需要反序列化为对象
		if argsStr, ok := funcMap["arguments"].(string); ok {
			var argsObj interface{}
			if err := json.Unmarshal([]byte(argsStr), &argsObj); err == nil {
				otc.Function.Arguments = argsObj
			} else {
				otc.Function.Arguments = argsStr
			}
		} else {
			otc.Function.Arguments = funcMap["arguments"]
		}
		result = append(result, otc)
	}
	return result
}

// injectReasoningIntoOpenAIBody 给 OpenAI 协议的请求体补齐 reasoning_content。
//
// 为什么需要单独的函数：openaiChat / openaiChatStream 是【透传模式】，
// 原样把客户端 body 转发上游，不经过 convertMessagesToOpenAI（那是 Ollama 协议专用），
// 所以 reasoning_content 的兜底注入在 OpenAI 路径上原本完全缺失。
//
// 规则与 convertMessagesToOpenAI 保持一致：
//   - 只给【最后一条】assistant 消息补齐（历史消息带旧推理会污染语义、白涨 token）
//   - 客户端已自带 reasoning_content 时不覆盖
//   - 按【会话+模型】取，不同模型/不同客户端互不串号
//
// [高并发内存安全] 先用字节标记预检，无 assistant 消息（如首轮）直接返回，不反序列化。
func injectReasoningIntoOpenAIBody(body []byte, r *http.Request, model string) []byte {
	if len(body) == 0 || model == "" {
		return body
	}
	if !bytes.Contains(body, []byte(`"assistant"`)) {
		return body // 没有 assistant 消息，无需注入
	}
	rc := getLastReasoning(r, model)
	if rc == "" {
		return body
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body
	}
	messages, ok := req["messages"].([]interface{})
	if !ok || len(messages) == 0 {
		return body
	}

	// 定位最后一条 assistant 消息
	lastIdx := -1
	for i, raw := range messages {
		if m, ok := raw.(map[string]interface{}); ok {
			if role, _ := m["role"].(string); role == "assistant" {
				lastIdx = i
			}
		}
	}
	if lastIdx < 0 {
		return body
	}
	target, ok := messages[lastIdx].(map[string]interface{})
	if !ok {
		return body
	}
	if hasReasoningField(target) {
		return body // 客户端已经带了（reasoning_content 或 reasoning），尊重客户端值
	}
	target["reasoning_content"] = rc
	req["messages"] = messages

	newBody, err := json.Marshal(req)
	if err != nil {
		return body
	}
	fmt.Printf("🧠 reasoning 兜底注入 [%s]: 已补齐最后一条 assistant 消息\n", model)
	return newBody
}

// convertMessagesToOpenAI 将 Ollama 格式的消息列表转为 OpenAI 格式
// 关键：维护 tool_call_id 闭环 —— assistant.tool_calls[].id 与后续 tool 消息的
// tool_call_id 必须严格配对，否则上游 API 无法关联工具结果，
// 模型会认为"调用没有返回结果"而反复重试同一调用（Agent 死循环的根源）
//
// r / model 用于 DeepSeek 思考模式的 reasoning_content 兜底注入：
// 按【会话+模型】取本轮的推理内容，只给【最后一条】assistant 消息注入。
func convertMessagesToOpenAI(messages []interface{}, r *http.Request, model string) []interface{} {
	var result []interface{}
	toolCallSeq := 0            // 本请求内 tool_call id 生成序号
	var pendingToolIDs []string // 待消费的 tool_call id 队列（assistant 声明 → tool 消息按序消费）

	// 定位最后一条 assistant 消息的下标：
	// 思考内容只属于最近一轮，旧实现给所有历史 assistant 消息都塞同一段推理，
	// 既让上下文白涨（推理文本常几千字 × N 条），又让早期回复带上后期推理而语义错乱。
	lastAssistantIdx := -1
	for i, msg := range messages {
		if m, ok := msg.(map[string]interface{}); ok {
			if role, _ := m["role"].(string); role == "assistant" {
				lastAssistantIdx = i
			}
		}
	}
	// 按【会话+模型】取本轮的 reasoning；取不到（无记录/已过期/模型不匹配）则为空，不注入
	pendingReasoning := getLastReasoning(r, model)

	for idx, msg := range messages {
		msgMap, ok := msg.(map[string]interface{})
		if !ok {
			result = append(result, msg)
			continue
		}

		role, _ := msgMap["role"].(string)

		// 处理 tool 角色消息：补齐 tool_call_id（按顺序消费前面 assistant 声明的 id）
		if role == "tool" {
			newMsg := make(map[string]interface{})
			for k, v := range msgMap {
				newMsg[k] = v
			}
			if id, hasID := newMsg["tool_call_id"].(string); !hasID || id == "" {
				if len(pendingToolIDs) > 0 {
					// 从队列头部取对应的 tool_call id
					newMsg["tool_call_id"] = pendingToolIDs[0]
					pendingToolIDs = pendingToolIDs[1:]
				} else {
					toolCallSeq++
					newMsg["tool_call_id"] = fmt.Sprintf("call_%d", toolCallSeq)
				}
			}
			result = append(result, newMsg)
			continue
		}

		// 非 tool 消息出现时清空待消费队列（assistant 无 tool_calls / user / system）
		if role != "assistant" {
			pendingToolIDs = nil
		}

		// 处理 assistant 消息中的 tool_calls（转换为 OpenAI 格式）
		if role == "assistant" {
			// DeepSeek 思考模式：只给最后一条 assistant 消息补齐 reasoning_content
			// （客户端未带、且本会话本模型确有上一轮推理时才补）
			if idx == lastAssistantIdx && pendingReasoning != "" {
				if !hasReasoningField(msgMap) {
					// 创建一个新 map 避免修改原始 msg 的 map
					newMsg := make(map[string]interface{})
					for k, v := range msgMap {
						newMsg[k] = v
					}
					newMsg["reasoning_content"] = pendingReasoning
					msgMap = newMsg
				}
			}

			tcRaw, hasTC := msgMap["tool_calls"]
			if !hasTC {
				// assistant 无 tool_calls：清空待消费队列，避免旧 id 错误配对到后面的 tool 消息
				pendingToolIDs = nil
				result = append(result, msgMap) // ← 修复：用 msgMap（可能含注入的 reasoning_content）
				continue
			}

			newMsg := make(map[string]interface{})
			for k, v := range msgMap {
				if k != "tool_calls" {
					newMsg[k] = v
				}
			}

			tcList, ok := tcRaw.([]interface{})
			if !ok {
				pendingToolIDs = nil
				result = append(result, msgMap) // ← 修复：用 msgMap
				continue
			}

			var openaiTCs []map[string]interface{}
			for _, tc := range tcList {
				tcMap, ok := tc.(map[string]interface{})
				if !ok {
					continue
				}

				// 检查是否已经有 id 字段 → 已经是 OpenAI 格式（仅需转换 arguments）
				if existingID, hasID := tcMap["id"].(string); hasID && existingID != "" {
					openaiTC := map[string]interface{}{
						"id":   existingID,
						"type": "function",
					}
					if funcRaw, ok := tcMap["function"]; ok {
						if funcMap, ok := funcRaw.(map[string]interface{}); ok {
							fn := map[string]interface{}{}
							if n, ok := funcMap["name"]; ok {
								fn["name"] = n
							}
							// arguments 是对象就序列化为字符串
							if args, ok := funcMap["arguments"]; ok {
								switch a := args.(type) {
								case string:
									fn["arguments"] = a
								default:
									argsBytes, _ := json.Marshal(a)
									fn["arguments"] = string(argsBytes)
								}
							}
							openaiTC["function"] = fn
						}
					}
					// 记录已声明的 id，供后续 tool 消息按序配对
					pendingToolIDs = append(pendingToolIDs, existingID)
					openaiTCs = append(openaiTCs, openaiTC)
				} else {
					// Ollama 格式（无 id）：生成确定性 id 并登记到待消费队列
					funcRaw, ok := tcMap["function"]
					if !ok {
						continue
					}
					funcMap, ok := funcRaw.(map[string]interface{})
					if !ok {
						continue
					}

					toolCallSeq++
					genID := fmt.Sprintf("call_%d", toolCallSeq)
					pendingToolIDs = append(pendingToolIDs, genID)

					openaiTC := map[string]interface{}{
						"id":   genID,
						"type": "function",
						"function": map[string]interface{}{
							"name": funcMap["name"],
						},
					}

					if args, ok := funcMap["arguments"]; ok {
						switch a := args.(type) {
						case string:
							openaiTC["function"].(map[string]interface{})["arguments"] = a
						default:
							argsBytes, _ := json.Marshal(a)
							openaiTC["function"].(map[string]interface{})["arguments"] = string(argsBytes)
						}
					}
					openaiTCs = append(openaiTCs, openaiTC)
				}
			}
			newMsg["tool_calls"] = openaiTCs
			// assistant 带 tool_calls 时不清空 pendingToolIDs（刚登记的 id 等待 tool 消息消费）
			result = append(result, newMsg)
			continue
		}

		// 处理 user/其他角色消息中的图片（Ollama 格式）
		// Ollama 支持两种图片格式：
		// 1. images 数组: {"role":"user","content":"文本","images":["base64..."]}
		// 2. content 数组中的 image 块: {"role":"user","content":[{"type":"image","image_base64":"base64..."}]}
		if role == "user" || role == "system" {
			newMsg := make(map[string]interface{})
			for k, v := range msgMap {
				newMsg[k] = v
			}

			// 情况1: 检查 images 数组字段
			hasImagesArray := false
			if imagesRaw, hasImages := newMsg["images"]; hasImages {
				if imagesList, ok := imagesRaw.([]interface{}); ok && len(imagesList) > 0 {
					hasImagesArray = true
					// 从 newMsg 移除 images 字段（OpenAI 不支持）
					delete(newMsg, "images")

					// 获取文本内容
					textContent, _ := newMsg["content"].(string)

					// 构建 content 数组
					var contentArray []interface{}
					if textContent != "" {
						contentArray = append(contentArray, map[string]interface{}{
							"type": "text",
							"text": textContent,
						})
					}
					for _, img := range imagesList {
						if imgStr, ok := img.(string); ok && imgStr != "" {
							mime := detectImageMIME(imgStr)
							contentArray = append(contentArray, map[string]interface{}{
								"type": "image_url",
								"image_url": map[string]interface{}{
									"url": "data:" + mime + ";base64," + imgStr,
								},
							})
						}
					}
					if len(contentArray) > 0 {
						newMsg["content"] = contentArray
					}
				}
			}

			// 情况2: 检查 content 是否为数组且包含 type:"image" 块
			if !hasImagesArray {
				if contentArray, ok := newMsg["content"].([]interface{}); ok {
					hasImageBlock := false
					for _, block := range contentArray {
						if blockMap, ok := block.(map[string]interface{}); ok {
							if t, _ := blockMap["type"].(string); t == "image" {
								hasImageBlock = true
								break
							}
						}
					}
					if hasImageBlock {
						var newContent []interface{}
						for _, block := range contentArray {
							if blockMap, ok := block.(map[string]interface{}); ok {
								if t, _ := blockMap["type"].(string); t == "image" {
									// Ollama image 块 → OpenAI image_url 块
									imgBase64, _ := blockMap["image_base64"].(string)
									if imgBase64 != "" {
										mime := detectImageMIME(imgBase64)
										newContent = append(newContent, map[string]interface{}{
											"type": "image_url",
											"image_url": map[string]interface{}{
												"url": "data:" + mime + ";base64," + imgBase64,
											},
										})
									}
								} else {
									newContent = append(newContent, block)
								}
							} else {
								newContent = append(newContent, block)
							}
						}
						if len(newContent) > 0 {
							newMsg["content"] = newContent
						}
					}
				}
			}

			result = append(result, newMsg)
			continue
		}

		result = append(result, msg)
	}
	return result
}

// hasToolCalls 判断响应中是否包含 tool_calls
func hasToolCalls(msg map[string]interface{}) bool {
	tc, ok := msg["tool_calls"]
	return ok && tc != nil
}

// detectImageMIME 根据 Base64 数据的前几个字符猜测图片 MIME 类型
func detectImageMIME(b64 string) string {
	if len(b64) < 4 {
		return "image/png"
	}
	// 常见图片格式的 Base64 头部特征
	switch {
	case strings.HasPrefix(b64, "/9j/"):
		return "image/jpeg"
	case strings.HasPrefix(b64, "iVBOR"):
		return "image/png"
	case strings.HasPrefix(b64, "R0lG"):
		return "image/gif"
	case strings.HasPrefix(b64, "UklGR"):
		return "image/webp"
	case strings.HasPrefix(b64, "SUk"):
		return "image/tiff"
	case strings.HasPrefix(b64, "Qk"):
		return "image/bmp"
	case strings.HasPrefix(b64, "PHI"):
		return "image/vnd.adobe.photoshop"
	default:
		return "image/png"
	}
}

// normalizeVisionImage 把可能不被视觉模型支持的 GIF 动图转换为 PNG 首帧，
// 因为很多视觉模型（尤其中转网关）只接受静态 JPG/PNG/WebP，收到 GIF 会报 invalid image input。
// 返回 (转换后的图, 是否发生了 GIF→PNG 转换)。
// 若图片不是 GIF 或转换失败，原样返回（base64 不变，MIME 不变），converted=false。
func normalizeVisionImage(img visionImage) (visionImage, bool) {
	if img.MIME != "image/gif" {
		return img, false
	}
	raw, err := base64.StdEncoding.DecodeString(img.Base64)
	if err != nil {
		return img, false // 解码失败，交给上游判断
	}
	in := bytes.NewReader(raw)
	frame, err := gif.Decode(in)
	if err != nil {
		// 解码失败（可能 GIF 有特殊帧/格式），交给上游判断
		return img, false
	}
	// 提取第一帧（gif.Decode 返回 image.Image 即首帧）并转为 RGBA 保证 PNG 编码完整。
	// 用 draw.Draw 整体拷贝（比逐像素 At/Set 快一个数量级，带图高并发下差异明显）
	rgba := image.NewRGBA(frame.Bounds())
	draw.Draw(rgba, rgba.Bounds(), frame, frame.Bounds().Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return img, false
	}
	return visionImage{
		Base64: base64.StdEncoding.EncodeToString(buf.Bytes()),
		MIME:   "image/png",
	}, true
}

// ==================== 主模型 GIF 转换（可选，默认关闭） ====================
//
// 背景：视觉代理路径（applyVisionProxy）本来就会把 GIF 转成 PNG 首帧，
// 但「主模型直收图片」的路径——主模型声明支持 vision、或没有配置 VisionProxyModel 时——
// 图片会被原样转发，GIF 也就裸奔到上游。部分中转网关/视觉模型不接受 GIF，
// 直接返回 400 invalid image input。
//
// 是否转换由两层配置决定（默认都关闭，保持透明转发）：
//   - Config.GifNormalize                        全局开关
//   - ModelDetailedSettings[model].GifNormalize  模型级覆盖（nil=跟随全局）
//
// 只处理主模型直收图片的请求，视觉代理路径不受本开关影响（它始终转换）。

// gifNormalizeEnabled 判断指定模型是否启用「主模型 GIF 转换」：
// 模型级配置优先，未指定则跟随全局开关。
func gifNormalizeEnabled(modelID string) bool {
	if setting, ok := cfg.ModelDetailedSettings[modelID]; ok && setting.GifNormalize != nil {
		return *setting.GifNormalize
	}
	return cfg.GifNormalize
}

// normalizeGifInBody 把请求体中的 GIF 动图统一转换为 PNG 首帧（主模型直收图片时生效）。
// 支持四种图片载体：
//  1. Ollama images 数组（裸 base64 字符串）
//  2. Ollama image 块   {"type":"image","image_base64":"..."}
//  3. Anthropic image 块 {"type":"image","source":{"media_type":"...","data":"..."}}
//  4. OpenAI image_url 块 {"type":"image_url","image_url":{"url":"data:image/gif;base64,..."}}
//
// 返回 (处理后的请求体, 是否发生了转换)。
// [高并发内存安全] 先用字节标记预检，请求体里没有 GIF 特征时直接返回，不做整体反序列化。
func normalizeGifInBody(body []byte, modelID string) ([]byte, bool) {
	if len(body) == 0 || modelID == "" || !gifNormalizeEnabled(modelID) {
		return body, false
	}
	// base64 编码的 GIF 一定以 "R0lG" 开头（"GIF8" 的 base64 前缀）；
	// data URI 里则带 image/gif。两者任一命中才需要进一步解析。
	if !bytes.Contains(body, []byte("image/gif")) && !bytes.Contains(body, []byte(`"R0lG`)) {
		return body, false
	}

	var req map[string]interface{}
	if json.Unmarshal(body, &req) != nil {
		return body, false
	}
	messages, ok := req["messages"].([]interface{})
	if !ok {
		return body, false
	}

	converted := 0
	// convertOne 就地转换一张 base64 图片，返回新的 (base64, mime)；未转换时原样返回
	convertOne := func(b64, mime string) (string, string) {
		if b64 == "" {
			return b64, mime
		}
		if mime == "" {
			mime = detectImageMIME(b64)
		}
		if mime != "image/gif" && !strings.HasPrefix(b64, "R0lG") {
			return b64, mime
		}
		out, done := normalizeVisionImage(visionImage{Base64: b64, MIME: "image/gif"})
		if !done {
			return b64, mime
		}
		converted++
		return out.Base64, out.MIME
	}

	for _, rawMsg := range messages {
		msg, ok := rawMsg.(map[string]interface{})
		if !ok {
			continue
		}

		// 载体 1：Ollama images 数组（裸 base64 字符串，无 MIME 字段）
		if imgs, ok := msg["images"].([]interface{}); ok && len(imgs) > 0 {
			for i, v := range imgs {
				s, ok := v.(string)
				if !ok || s == "" {
					continue
				}
				if nb, _ := convertOne(s, detectImageMIME(s)); nb != s {
					imgs[i] = nb
				}
			}
		}

		// 载体 2～4：content 数组中的图片块
		blocks, ok := msg["content"].([]interface{})
		if !ok {
			continue
		}
		for _, b := range blocks {
			bm, ok := b.(map[string]interface{})
			if !ok {
				continue
			}
			switch bm["type"] {
			case "image":
				// Ollama：{"type":"image","image_base64":"..."}
				if b64, ok := bm["image_base64"].(string); ok && b64 != "" {
					if nb, _ := convertOne(b64, detectImageMIME(b64)); nb != b64 {
						bm["image_base64"] = nb
					}
					continue
				}
				// Anthropic：{"type":"image","source":{"type":"base64","media_type":"...","data":"..."}}
				if src, ok := bm["source"].(map[string]interface{}); ok {
					data, _ := src["data"].(string)
					mt, _ := src["media_type"].(string)
					if nb, nmt := convertOne(data, mt); nb != data {
						src["data"] = nb
						src["media_type"] = nmt
					}
				}
			case "image_url":
				// OpenAI：{"type":"image_url","image_url":{"url":"data:image/gif;base64,..."}}
				if iu, ok := bm["image_url"].(map[string]interface{}); ok {
					urlStr, _ := iu["url"].(string)
					idx := strings.Index(urlStr, ";base64,")
					if idx < 0 {
						continue
					}
					mime := strings.TrimPrefix(urlStr[:idx], "data:")
					b64 := urlStr[idx+len(";base64,"):]
					if nb, nmt := convertOne(b64, mime); nb != b64 {
						iu["url"] = "data:" + nmt + ";base64," + nb
					}
				}
			}
		}
	}

	if converted == 0 {
		return body, false
	}
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Printf("🎞️ 主模型 GIF 转换 [%s]: 已把 %d 张 GIF 动图转换为 PNG 首帧\n", modelID, converted)
	return newBody, true
}

// ==================== 视觉代理模型（Vision Proxy） ====================
// 当主模型不支持图片（Capabilities 无 vision）但配置了 VisionProxyModel 时，
// 先用视觉代理模型识别图片内容，再把识别文本合并进主模型请求，图片本身不再转发给主模型。
// 识别结果按「图片内容 + 提示词」哈希缓存到本地 vision_cache/ 目录，重复图片直接命中缓存，不浪费 token。

// 图片质量枚举（视觉识别时的图片压缩策略）
// 枚举值小写存储，兼容 config.json 手写配置
const (
	visionQualityOriginal = "original" // 原图：不压缩，原样发送
	visionQualityHigh     = "high"     // 高质量：压缩质量 90
	visionQualityBalanced = "balanced" // 平衡：压缩质量 70（默认）
	visionQualityEco      = "eco"      // 节省流量：压缩质量 40 + 最长边 1024
	visionQualityCustom   = "custom"   // 自定义：使用 VisionImageQualityPercent 指定的压缩质量百分比（1-100）
)

// VisionQuality 全局图片质量配置：视觉识别时图片的压缩策略
// 优先级：模型单独的 VisionImageQuality > 全局 VisionImageQuality
// Quality 枚举：original / high / balanced / eco / custom
// CustomPercent 仅当 Quality=custom 时生效：压缩质量百分比（1-100）
type VisionQuality struct {
	Quality       string `json:"Quality,omitempty"`       // 图片质量枚举：original=原图 / high=高质量 / balanced=平衡 / eco=节省流量 / custom=自定义
	CustomPercent int    `json:"CustomPercent,omitempty"` // 自定义压缩质量百分比（1-100），仅 Quality=custom 时生效
}

// normalizeVisionQuality 规范化图片质量配置，非法值回退为 balanced
func normalizeVisionQuality(vq VisionQuality) VisionQuality {
	q := strings.ToLower(strings.TrimSpace(vq.Quality))
	switch q {
	case visionQualityOriginal, visionQualityHigh, visionQualityBalanced, visionQualityEco, visionQualityCustom:
		// 合法枚举
	default:
		q = visionQualityBalanced
	}
	vq.Quality = q
	if vq.CustomPercent < 1 {
		vq.CustomPercent = 1
	}
	if vq.CustomPercent > 100 {
		vq.CustomPercent = 100
	}
	return vq
}

// ptrOrZero 指针为 nil 时返回零值
func ptrOrZero(p *VisionQuality) VisionQuality {
	if p == nil {
		return VisionQuality{}
	}
	return *p
}

// getVisionQualitySetting 获取指定模型的图片质量配置：优先模型单独配置，否则用全局配置
func getVisionQualitySetting(modelID string) VisionQuality {
	if setting, ok := cfg.ModelDetailedSettings[modelID]; ok && setting.VisionImageQuality != nil && setting.VisionImageQuality.Quality != "" {
		return normalizeVisionQuality(*setting.VisionImageQuality)
	}
	if cfg.VisionImageQuality != nil {
		return normalizeVisionQuality(*cfg.VisionImageQuality)
	}
	return normalizeVisionQuality(VisionQuality{Quality: visionQualityBalanced})
}

// decodeImageData 将 base64 图片数据解码为 image.Image 与 MIME 类型
func decodeImageData(b64 string) (image.Image, string, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, "", err
	}
	mime := detectImageMIME(b64)
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, mime, err
	}
	return img, mime, nil
}

// compressVisionImage 按图片质量配置压缩图片：
// original 原样返回；其余档位转 JPEG（保留透明底）并按质量/尺寸缩放
// 返回 (新 base64, 新 MIME, 是否发生了转换)
func compressVisionImage(img visionImage, vq VisionQuality) (visionImage, bool) {
	img, _ = normalizeVisionImage(img) // 先做 GIF→PNG 首帧归一化，保证可解码
	vq = normalizeVisionQuality(vq)
	if vq.Quality == visionQualityOriginal {
		return img, false // 原图：不压缩（仍保留 GIF 首帧归一化结果）
	}

	decoded, mime, err := decodeImageData(img.Base64)
	if err != nil {
		return img, false // 解码失败，原样交给上游
	}

	// 计算压缩质量与目标最长边
	quality := 70
	maxEdge := 0 // 0 = 不缩放
	switch vq.Quality {
	case visionQualityHigh:
		quality = 90
	case visionQualityBalanced:
		quality = 70
	case visionQualityEco:
		quality = 40
		maxEdge = 1024
	case visionQualityCustom:
		quality = vq.CustomPercent
	}

	// 统一转为 RGBA，透明像素填充白色背景（JPEG 不支持透明通道）
	bounds := decoded.Bounds()
	rgba := image.NewRGBA(bounds)
	draw.Draw(rgba, bounds, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(rgba, bounds, decoded, bounds.Min, draw.Over)

	src := rgba
	srcBounds := bounds
	if maxEdge > 0 && (srcBounds.Dx() > maxEdge || srcBounds.Dy() > maxEdge) {
		// 等比缩放到最长边不超过 maxEdge（双线性插值）
		scale := float64(maxEdge) / float64(max(srcBounds.Dx(), srcBounds.Dy()))
		dw := int(float64(srcBounds.Dx()) * scale)
		dh := int(float64(srcBounds.Dy()) * scale)
		if dw < 1 {
			dw = 1
		}
		if dh < 1 {
			dh = 1
		}
		src = resizeBilinear(src, dw, dh)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: quality}); err != nil {
		return img, false
	}
	converted := visionImage{
		Base64: base64.StdEncoding.EncodeToString(buf.Bytes()),
		MIME:   "image/jpeg",
	}
	if converted.Base64 == img.Base64 && mime == img.MIME {
		return img, false
	}
	if maxEdge > 0 {
		fmt.Printf("🗜️ 视觉代理: 图片已压缩为 JPEG (质量=%d%%, 最长边=%d)\n", quality, maxEdge)
	} else {
		fmt.Printf("🗜️ 视觉代理: 图片已压缩为 JPEG (质量=%d%%)\n", quality)
	}
	return converted, true
}

// visionCacheDir 视觉识别结果缓存目录
const visionCacheDir = "vision_cache"

// resizeBilinear 双线性插值缩放 RGBA 图片到目标尺寸（纯标准库实现）
func resizeBilinear(src *image.RGBA, dw, dh int) *image.RGBA {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if sw < 1 || sh < 1 || dw < 1 || dh < 1 {
		return dst
	}
	xr := float64(sw) / float64(dw)
	yr := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		sy := float64(y) * yr
		y0 := int(sy)
		if y0 < 0 {
			y0 = 0
		}
		if y0 >= sh {
			y0 = sh - 1
		}
		y1 := y0 + 1
		if y1 >= sh {
			y1 = y0
		}
		fy := sy - float64(y0)
		for x := 0; x < dw; x++ {
			sx := float64(x) * xr
			x0 := int(sx)
			if x0 < 0 {
				x0 = 0
			}
			if x0 >= sw {
				x0 = sw - 1
			}
			x1 := x0 + 1
			if x1 >= sw {
				x1 = x0
			}
			fx := sx - float64(x0)
			c00 := src.RGBAAt(src.Bounds().Min.X+x0, src.Bounds().Min.Y+y0)
			c10 := src.RGBAAt(src.Bounds().Min.X+x1, src.Bounds().Min.Y+y0)
			c01 := src.RGBAAt(src.Bounds().Min.X+x0, src.Bounds().Min.Y+y1)
			c11 := src.RGBAAt(src.Bounds().Min.X+x1, src.Bounds().Min.Y+y1)
			// 双线性插值各通道（含 Alpha）
			r := lerpByte(lerpByte(c00.R, c10.R, fx), lerpByte(c01.R, c11.R, fx), fy)
			g := lerpByte(lerpByte(c00.G, c10.G, fx), lerpByte(c01.G, c11.G, fx), fy)
			b := lerpByte(lerpByte(c00.B, c10.B, fx), lerpByte(c01.B, c11.B, fx), fy)
			a := lerpByte(lerpByte(c00.A, c10.A, fx), lerpByte(c01.A, c11.A, fx), fy)
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}

// lerpByte 字节线性插值：c0 与 c1 按 t (0-1) 混合
func lerpByte(c0, c1 byte, t float64) byte {
	if t <= 0 {
		return c0
	}
	if t >= 1 {
		return c1
	}
	return byte(float64(c0) + (float64(c1)-float64(c0))*t + 0.5)
}

// defaultVisionProxyPrompt 默认视觉代理提示词
const defaultVisionProxyPrompt = "请仔细查看这张图片，用简体中文详细描述图片中的全部内容。包括：1) 图片中的文字（OCR，逐字提取）；2) 图片中的物体、场景、人物；3) 图表、表格、代码等结构化内容请完整还原。描述要详尽准确，不要遗漏任何细节。"

// visionCacheMutex 保护视觉缓存目录的并发读写
var visionCacheMutex sync.Mutex

// visionImage 表示请求中的一张图片（base64 数据 + MIME 类型）
type visionImage struct {
	Base64 string
	MIME   string
}

// ==================== 视觉代理识别结果内存缓存（LRU） ====================
// 视觉代理识别成功保存本地后同时放入内存，再次遇到相同图片直接命中内存（毫秒级），
// 减少磁盘读取、延长固态寿命。容量由 Config.VisionProxyMemCacheSize 控制（0=禁用），
// 启动时按修改时间预加载最近的 N 条到内存。

// visionMemCache 内存 LRU 缓存：key=缓存文件路径（含哈希），value=识别结果
var visionMemCache = struct {
	sync.Mutex
	cap   int
	items map[string]*list.Element
	lru   *list.List // 队首=最近使用，队尾=最久未使用
}{
	items: make(map[string]*list.Element),
	lru:   list.New(),
}

// visionMemCacheEntry LRU 链表节点值
type visionMemCacheEntry struct {
	key   string
	value string
}

// setVisionMemCacheCap 设置内存缓存容量（0=禁用），并裁剪超出部分
func setVisionMemCacheCap(cap int) {
	if cap < 0 {
		cap = 0
	}
	visionMemCache.Lock()
	defer visionMemCache.Unlock()
	visionMemCache.cap = cap
	// 裁剪超出容量的最久未使用项
	for visionMemCache.cap > 0 && visionMemCache.lru.Len() > visionMemCache.cap {
		back := visionMemCache.lru.Back()
		if back == nil {
			break
		}
		visionMemCache.lru.Remove(back)
		delete(visionMemCache.items, back.Value.(*visionMemCacheEntry).key)
	}
}

// visionMemCacheGet 从内存缓存读取，命中返回 true 和内容（并标记为最近使用）
func visionMemCacheGet(key string) (string, bool) {
	visionMemCache.Lock()
	defer visionMemCache.Unlock()
	if visionMemCache.cap <= 0 {
		return "", false
	}
	el, ok := visionMemCache.items[key]
	if !ok {
		return "", false
	}
	visionMemCache.lru.MoveToFront(el)
	return el.Value.(*visionMemCacheEntry).value, true
}

// visionMemCachePut 写入内存缓存（容量 0 时直接忽略）
func visionMemCachePut(key string, value string) {
	visionMemCache.Lock()
	defer visionMemCache.Unlock()
	if visionMemCache.cap <= 0 {
		return
	}
	if el, ok := visionMemCache.items[key]; ok {
		// 已存在：更新值并移到队首
		el.Value.(*visionMemCacheEntry).value = value
		visionMemCache.lru.MoveToFront(el)
		return
	}
	el := visionMemCache.lru.PushFront(&visionMemCacheEntry{key: key, value: value})
	visionMemCache.items[key] = el
	// 超出容量：淘汰最久未使用项
	for visionMemCache.lru.Len() > visionMemCache.cap {
		back := visionMemCache.lru.Back()
		if back == nil {
			break
		}
		visionMemCache.lru.Remove(back)
		delete(visionMemCache.items, back.Value.(*visionMemCacheEntry).key)
	}
}

// preloadVisionMemCache 启动时预加载：扫描 vision_cache/ 目录，
// 按修改时间取最近的 cap 条识别结果加载进内存（跳过损坏/空文件）
func preloadVisionMemCache(cap int) {
	if cap <= 0 {
		fmt.Println("💾 视觉代理: 内存缓存已禁用 (VisionProxyMemCacheSize=0)，仅使用磁盘缓存")
		return
	}
	entries, err := os.ReadDir(visionCacheDir)
	if err != nil {
		fmt.Println("💾 视觉代理: 内存缓存预加载跳过 (vision_cache/ 目录不存在或不可读)")
		return // 目录不存在或不可读，跳过预加载
	}
	type fileInfo struct {
		path string
		mod  time.Time
	}
	var files []fileInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".txt") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: filepath.Join(visionCacheDir, name), mod: info.ModTime()})
	}
	// 按修改时间倒序（最新在前）
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	total := len(files)
	if len(files) > cap {
		files = files[:cap]
	}
	loaded := 0
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil || len(data) == 0 {
			continue
		}
		visionMemCachePut(f.path, string(data))
		loaded++
	}
	fmt.Printf("💾 视觉代理: 内存缓存预加载完成: 实际读取 %d 条 (磁盘缓存共 %d 条, 最大支持 %d 条)\n", loaded, total, cap)
}

// visionCachePath 计算图片识别结果的缓存文件路径
// 缓存键 = SHA256(图片base64 + 提示词)，命中缓存则直接复用识别结果，不重复调用代理模型
// 注意：图片 base64 是压缩后的数据，不同质量档位压缩结果不同 → 缓存键天然区分档位
func visionCachePath(img visionImage, prompt string) string {
	sum := sha256.Sum256([]byte(img.Base64 + "\x00" + prompt))
	return filepath.Join(visionCacheDir, hex.EncodeToString(sum[:])+".txt")
}

// loadVisionCache 读取视觉识别缓存，命中返回 true 和缓存内容
// 优先命中内存缓存（毫秒级，不读磁盘），未命中再读本地文件
// 返回 (内容, 是否命中, 来源) 来源: "内存" / "磁盘"
func loadVisionCache(img visionImage, prompt string) (string, bool, string) {
	path := visionCachePath(img, prompt)
	// 1. 内存缓存优先
	if data, ok := visionMemCacheGet(path); ok {
		return data, true, "内存"
	}
	// 2. 磁盘缓存兜底
	visionCacheMutex.Lock()
	defer visionCacheMutex.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, ""
	}
	// 3. 磁盘命中 → 同步进内存，下次直接命中内存
	visionMemCachePut(path, string(data))
	return string(data), true, "磁盘"
}

// saveVisionCache 保存视觉识别结果到本地缓存（同时写入内存缓存）
func saveVisionCache(img visionImage, prompt string, result string) {
	path := visionCachePath(img, prompt)
	visionCacheMutex.Lock()
	if err := os.MkdirAll(visionCacheDir, 0755); err != nil {
		visionCacheMutex.Unlock()
		return
	}
	_ = os.WriteFile(path, []byte(result), 0644)
	visionCacheMutex.Unlock()
	// 写入内存缓存（容量 0 时自动忽略）
	visionMemCachePut(path, result)
}

// recognizeImageWithProxy 调用视觉代理模型识别单张图片，返回识别文本
// 优先命中本地缓存；未命中则调用上游视觉模型，成功后写入缓存
// ctx 绑定客户端上下文：客户端断开时自动取消上游识别请求，避免继续烧 token
func recognizeImageWithProxy(ctx context.Context, img visionImage, proxyModel string, prompt string) (string, error) {
	// 1. 尝试命中本地缓存
	if cached, ok, src := loadVisionCache(img, prompt); ok {
		fmt.Printf("💾 视觉代理: 命中%s缓存，跳过识别 (命中缓存)\n", src)
		return cached, nil
	}

	// 2. 构建识别请求（只发图片 + 提示词，不携带历史消息，节省 token）
	userContent := []interface{}{
		map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url": "data:" + img.MIME + ";base64," + img.Base64,
			},
		},
		map[string]interface{}{
			"type": "text",
			"text": prompt,
		},
	}
	payload := map[string]interface{}{
		"model": proxyModel,
		"messages": []interface{}{
			map[string]interface{}{"role": "user", "content": userContent},
		},
		"stream": false,
	}
	b, _ := json.Marshal(payload)

	httpReq, err := http.NewRequestWithContext(ctx, "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(b))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport(), Timeout: 120 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("视觉代理模型返回 HTTP %d: %s", resp.StatusCode, string(raw))
	}

	// 3. 解析识别结果（支持 content 为 string 或数组两种格式）
	var upstreamResp struct {
		Choices []struct {
			Message struct {
				Content interface{} `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &upstreamResp); err != nil {
		return "", err
	}
	if len(upstreamResp.Choices) == 0 {
		return "", errors.New("视觉代理模型无返回内容")
	}

	var result string
	switch c := upstreamResp.Choices[0].Message.Content.(type) {
	case string:
		result = c
	case []interface{}:
		var parts []string
		for _, block := range c {
			if blockMap, ok := block.(map[string]interface{}); ok {
				if t, _ := blockMap["type"].(string); t == "text" {
					if text, ok := blockMap["text"].(string); ok {
						parts = append(parts, text)
					}
				}
			}
		}
		result = strings.Join(parts, "\n")
	default:
		result = fmt.Sprintf("%v", c)
	}
	result = strings.TrimSpace(result)
	if result == "" {
		return "", errors.New("视觉代理模型返回空内容")
	}

	// 4. 保存缓存
	saveVisionCache(img, prompt, result)
	return result, nil
}

// getVisionProxySetting 获取指定模型的视觉代理配置（代理模型ID + 提示词）
// 返回 (代理模型ID, 提示词, 是否启用)
// 提示词优先级：模型自定义 VisionProxyPrompt > 全局 VisionProxyPrompt > 内置默认提示词
func getVisionProxySetting(modelID string) (string, string, bool) {
	setting, ok := cfg.ModelDetailedSettings[modelID]
	if !ok || strings.TrimSpace(setting.VisionProxyModel) == "" {
		return "", "", false
	}
	prompt := strings.TrimSpace(setting.VisionProxyPrompt)
	if prompt == "" {
		prompt = strings.TrimSpace(cfg.VisionProxyPrompt)
	}
	if prompt == "" {
		prompt = defaultVisionProxyPrompt
	}
	return setting.VisionProxyModel, prompt, true
}

// applyVisionProxy 视觉代理主入口：若请求包含图片且主模型配置了视觉代理，
// 则用代理模型识别所有图片，将识别文本合并进请求（图片本身移除），返回处理后的请求体。
// 返回 (新请求体, 是否发生了代理处理)
// ctx 绑定客户端上下文：客户端断开时取消识别，避免继续烧 token
//
// 重要：识别结果只追加到「包含该图片的那条消息」中，不能全局合并后追加到所有含图片的消息。
// 否则第二次对话时（客户端会携带历史消息），历史图片消息会被追加新图片的描述，
// 导致 AI 混淆不同图片（例如把图片 B 误认为图片 A）。
func applyVisionProxy(ctx context.Context, body []byte, modelID string) ([]byte, bool) {
	proxyModel, prompt, ok := getVisionProxySetting(modelID)
	if !ok {
		return body, false
	}

	// 解析请求体
	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	messages, _ := req["messages"].([]interface{})
	modified := false

	for _, msg := range messages {
		msgMap, _ := msg.(map[string]interface{})
		if msgMap == nil {
			continue
		}

		// 提取本条消息中的图片（支持四种格式）
		var msgImages []visionImage
		hasImagesArray := false
		hasImageBlock := false

		// 格式1: Ollama images 数组
		if imagesRaw, ok := msgMap["images"].([]interface{}); ok && len(imagesRaw) > 0 {
			hasImagesArray = true
			for _, img := range imagesRaw {
				if imgStr, ok := img.(string); ok && imgStr != "" {
					msgImages = append(msgImages, visionImage{Base64: imgStr, MIME: detectImageMIME(imgStr)})
				}
			}
		}

		// 格式2/3/4: content 数组中的图片块
		if contentArr, ok := msgMap["content"].([]interface{}); ok {
			for _, block := range contentArr {
				blockMap, _ := block.(map[string]interface{})
				if blockMap == nil {
					continue
				}
				switch blockMap["type"] {
				case "image":
					// Ollama: {"type":"image","image_base64":"..."}
					if b64, ok := blockMap["image_base64"].(string); ok && b64 != "" {
						msgImages = append(msgImages, visionImage{Base64: b64, MIME: detectImageMIME(b64)})
						hasImageBlock = true
						continue
					}
					// Anthropic: {"type":"image","source":{"type":"base64","media_type":"...","data":"..."}}
					if source, ok := blockMap["source"].(map[string]interface{}); ok {
						data, _ := source["data"].(string)
						if data != "" {
							mediaType, _ := source["media_type"].(string)
							if mediaType == "" {
								mediaType = detectImageMIME(data)
							}
							msgImages = append(msgImages, visionImage{Base64: data, MIME: mediaType})
							hasImageBlock = true
						}
					}
				case "image_url":
					// OpenAI: {"type":"image_url","image_url":{"url":"data:image/png;base64,..."}}
					if iu, ok := blockMap["image_url"].(map[string]interface{}); ok {
						urlStr, _ := iu["url"].(string)
						if urlStr != "" {
							if idx := strings.Index(urlStr, ";base64,"); idx >= 0 {
								mime := strings.TrimPrefix(urlStr[:idx], "data:")
								msgImages = append(msgImages, visionImage{Base64: urlStr[idx+len(";base64,"):], MIME: mime})
								hasImageBlock = true
							}
						}
					}
				}
			}
		}

		if len(msgImages) == 0 {
			continue
		}

		// GIF 动图先转为 PNG 首帧（很多视觉模型/网关不接受 GIF，会报 invalid image input），
		// 再按图片质量配置统一压缩（转 JPEG + 可选缩放），转换后再统一做缓存判断与识别，
		// 保证缓存键和识别数据一致；缓存键含压缩参数，切换质量档位不会命中旧缓存。
		vq := getVisionQualitySetting(modelID)
		for gi := range msgImages {
			normalized, converted := normalizeVisionImage(msgImages[gi])
			if converted {
				fmt.Printf("🎞️ 视觉代理: 第 %d 张图片为 GIF 动图，已转换首帧为 PNG 再识别\n", gi+1)
			}
			msgImages[gi] = normalized
			// 非原图档位才压缩；original 档位保留归一化后的结果（GIF 仍转 PNG 首帧）
			if vq.Quality != visionQualityOriginal {
				if compressed, done := compressVisionImage(msgImages[gi], vq); done {
					msgImages[gi] = compressed
				}
			}
		}

		// 统一处理：每条含图片的消息都「缓存优先，未命中则识别」。
		// 注意：不能只识别最后一条 user 消息的图片——图片可能出现在 system 消息、
		// 或非最后一条 user 消息中（先发图 → AI 回复 → 文字追问），跳过会导致图片不识别。
		// 历史图片命中缓存时直接复用（毫秒级），未命中才调用代理模型。
		var descriptions []string
		var pending []visionImage
		cachedCount := 0
		memCount := 0
		diskCount := 0
		for _, img := range msgImages {
			if desc, ok, src := loadVisionCache(img, prompt); ok {
				descriptions = append(descriptions, desc)
				cachedCount++
				if src == "内存" {
					memCount++
				} else {
					diskCount++
				}
			} else {
				pending = append(pending, img)
			}
		}
		if cachedCount > 0 {
			fmt.Printf("💾 视觉代理: 本条消息 %d 张图片中 %d 张命中缓存，直接复用 (内存 %d 张 + 磁盘 %d 张)\n", len(msgImages), cachedCount, memCount, diskCount)
		}
		if len(pending) > 0 {
			fmt.Printf("🖼️ 视觉代理: 本条消息 %d 张图片中 %d 张未命中缓存，并发识别中...\n", len(msgImages), len(pending))
			// 并发识别（限制最多 3 个并发，避免打爆上游限流）
			concurrency := 3
			if len(pending) < concurrency {
				concurrency = len(pending)
			}
			sem := make(chan struct{}, concurrency)
			var wg sync.WaitGroup
			results := make([]string, len(pending))
			for i, img := range pending {
				wg.Add(1)
				sem <- struct{}{}
				go func(idx int, img visionImage) {
					defer wg.Done()
					defer func() { <-sem }()
					// [进程存活兜底] 这是本程序自己起的 goroutine，net/http 只会 recover
					// handler 主 goroutine，兜不住这里：任一 panic（图片解码越界等）
					// 都会直接终止整个进程，表现为服务「突然消失」。
					defer func() {
						if r := recover(); r != nil {
							fmt.Printf("⚠️ 视觉代理: 第 %d 张图片识别发生 panic，已拦截: %v\n", idx+1, r)
						}
					}()
					desc, err := recognizeImageWithProxy(ctx, img, proxyModel, prompt)
					if err != nil {
						fmt.Printf("⚠️ 视觉代理: 第 %d 张图片识别失败: %v\n", idx+1, err)
						return
					}
					results[idx] = desc
				}(i, img)
			}
			wg.Wait()
			for _, desc := range results {
				if desc != "" {
					descriptions = append(descriptions, desc)
				}
			}
		}
		if len(descriptions) == 0 {
			continue
		}

		mergedText := strings.Join(descriptions, "\n\n")

		// 移除 images 数组
		if hasImagesArray {
			delete(msgMap, "images")
			modified = true
		}

		// 移除 content 数组中的图片块，识别文本合并进本条消息
		if hasImageBlock || hasImagesArray {
			switch c := msgMap["content"].(type) {
			case string:
				// content 为纯字符串：识别文本直接追加到字符串末尾
				msgMap["content"] = c + "\n\n[图片内容识别结果]\n" + mergedText
			case []interface{}:
				// content 为数组：移除图片块，识别文本作为 text 块追加
				var newContent []interface{}
				for _, block := range c {
					blockMap, _ := block.(map[string]interface{})
					if blockMap == nil {
						newContent = append(newContent, block)
						continue
					}
					switch blockMap["type"] {
					case "image", "image_url":
						// 图片块移除
					default:
						newContent = append(newContent, block)
					}
				}
				newContent = append(newContent, map[string]interface{}{
					"type": "text",
					"text": "\n\n[图片内容识别结果]\n" + mergedText,
				})
				msgMap["content"] = newContent
			default:
				// content 缺失或为空：直接设置为识别文本
				msgMap["content"] = "[图片内容识别结果]\n" + mergedText
			}
			modified = true
		}
	}

	if !modified {
		return body, false
	}

	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Println("✅ 视觉代理: 图片已替换为识别文本，请求体已更新")
	return newBody, true
}

// makeOllamaMessage 构建 Ollama 格式的消息响应
func makeOllamaMessage(role string, content string, toolCalls []OllamaToolCall, thinkingContent string) map[string]interface{} {
	msg := map[string]interface{}{
		"role":    role,
		"content": content,
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	if thinkingContent != "" {
		msg["thinking"] = thinkingContent
	}
	return msg
}

func getDefaultConfig() Config {
	return Config{
		IP:                      "0.0.0.0",
		PORT:                    "11434",
		Log_Limit:               100,
		Log_Responses:           true,
		Log_Headers:             true,
		Log_Body:                true,
		OpenAIPrefix:            "[VC反代] ",
		OpenAISuffix:            "",
		StreamMode:              streamModePreserve,
		Capabilities:            []string{"tools", "vision"},   // vs2026 需要这个字段才能启用工具功能
		DefaultContextLength:    builtinDefaultContextLength,   // 全局默认上下文长度（模型级配置优先）
		DefaultMaxOutputTokens:  builtinDefaultMaxOutputTokens, // 全局默认最大输出 token（模型级配置优先）
		OpenAIBase:              "https://api.openai.com/v1",
		OpenAIKey:               "",
		ProxyAPIKey:             "",                                             // 代理请求密钥（空=未设置，配合开关使用）
		ProxyAPIKeyEnabled:      false,                                          // 默认不启用入站鉴权（透明转发）
		ModelAlias:              map[string]string{},                            // 模型别名：key=上游模型ID, value=显示名称
		ModelDetailedSettings:   map[string]ModelDetailedSetting{},              // 模型详细设置：key=上游模型ID, value={ContextLength, MaxOutputTokens, Capabilities}
		RequestPromptReplace:    map[string]PromptReplaceRule{},                 // 客户端请求提示词原文替换规则
		ChatPreset:              ChatPresetConfig{},                             // 聊天预设（默认关闭、无预设）
		WorldBook:               WorldBookConfig{},                              // 世界书（默认关闭、无世界书）
		VisionProxyPrompt:       defaultVisionProxyPrompt,                       // 全局默认视觉代理提示词
		VisionImageQuality:      &VisionQuality{Quality: visionQualityBalanced}, // 全局图片质量配置（默认平衡）
		VisionProxyMemCacheSize: 200,                                            // 视觉代理图片内存缓存大小（默认 200，0=禁用）
		GifNormalize:            false,                                          // 直连路径 GIF→PNG 首帧转换（默认关闭，保持透明转发）
		ModelContextPrompt: ModelContextPrompt{
			Enable:   false,
			Position: ctxPosPrepend,
			Template: defaultModelContextTemplate,
		},
		DoomLoopProtection: DoomLoopProtection{
			Enable:      false, // 默认全关：不改变任何转发行为，用户主动开启才生效
			Dedup:       false,
			RepeatCheck: false, // 跨请求复读检测默认关闭（只存摘要、不存全文，但"相同请求+相同回复"仍可能误伤正常重复提问）
			Warn:        false, // 跨请求警告注入默认关闭
			MaxRepeat:   3,
			WarnPrompt:  defaultDoomLoopWarnPrompt,
			// 思考标签消毒默认开启（独立于 Enable 生效）：ollama cloud 死循环根因防护，
			// 只替换异常泄漏的裸标签，正常对话零影响
			ThinkTag:         true,
			ThinkTagRequest:  true, // 请求侧兜底：防止上游截断历史
			ThinkTagResponse: true, // 响应侧根治：防止脏标签污染客户端历史
			// 请求侧默认只清 assistant 历史（真正的死循环污染源），
			// tool/user/system 里的裸标签多属内容的一部分，默认不碰以免误触发
			ThinkTagRoleAssistant: true,
			ThinkTagRoleUser:      false,
			ThinkTagRoleSystem:    false,
			ThinkTagRoleTool:      false,
			LimitRepeatEntries:    true,
			RepeatMaxEntries:      defaultRepeatMaxEntries,
			LimitRepeatTTL:        true,
			RepeatTTLMin:          defaultRepeatTTLMin,
		},
		ConnPool:      defaultConnPool,
		ProxyLimit:    defaultProxyLimit,    // 过载保护（并发闸门 + 请求体上限），默认关闭
		ServerTimeout: defaultServerTimeout, // 入站服务器超时（需重启生效）
		ServerTLS:     defaultServerTLS,     // 入站 HTTPS 加密（默认关闭，需重启生效）
		RealtimeLog:   defaultRealtimeLog,
	}
}

func printConfigHelp() {
	fmt.Println("")
	fmt.Println("══════════════════════════════════════════════ 🪄 配置项说明 ═════════════════════════════════════════════════")
	fmt.Println(" ▼ IP              : 监听地址 (默认 0.0.0.0，本机测试用 127.0.0.1)")
	fmt.Println(" ▼ PORT            : 监听端口 (默认 11434，即 Ollama 默认端口)")
	fmt.Println(" ▼ Log_Limit       : 终端自动清理的日志行数阈值")
	fmt.Println(" ▼ Log_Responses   : 是否打印响应内容 (true/false)")
	fmt.Println(" ▼ Log_Headers     : 是否打印请求头 (true/false)")
	fmt.Println(" ▼ Log_Body        : 是否打印请求体 (true/false)")
	fmt.Println(" ▼ OpenAI_Prefix   : 返回给客户端的模型名称前缀,仅影响模型名字显示")
	fmt.Println(" ▼ OpenAI_Suffix   : 返回给客户端的模型名称后缀,仅影响模型名字显示")
	fmt.Println(" ▼ StreamMode      : 流式策略 = 不覆写/强制流式/强制关闭 (preserve/force_stream/force_close)")
	fmt.Println(" ▼ Capabilities    : 向客户端声明支持的能力列表 (tools, vision 等)")
	fmt.Println(" ▼ DefaultContextLength / DefaultMaxOutputTokens : 全局默认上下文长度 / 最大输出 token")
	fmt.Println("                     上游未返回模型元数据、且 ModelDetailedSettings 未单独配置该模型时使用(默认 1000000 / 384000)")
	fmt.Println("                     影响 /v1/models、/api/tags、/api/show、/api/ps 展示值与模型上下文注入; 0=使用内置默认值")
	fmt.Println(" ▼ OPENAI_BASE     : 上游 OpenAI 兼容 API 地址 (必填)")
	fmt.Println(" ▼ OPENAI_KEY      : 上游 API 密钥 (必填，每次启动时自动加密存储,换设备需重新输入)")
	fmt.Println(" ▼ ProxyAPIKeys    : 代理请求密钥列表 (多密钥入站鉴权,每个客户端可分配独立密钥,便于区分请求来源)")
	fmt.Println("                     格式: [{Name: 密钥名称, Key: 密钥(加密存储), Enable: 是否启用}]")
	fmt.Println("                     客户端请求头兼容格式: Authorization: Bearer <密钥> / Authorization: <密钥> / x-api-key / api-key")
	fmt.Println("                     任一启用密钥匹配即通过;日志与实时记录显示匹配的密钥名称(区分是谁请求的)")
	fmt.Println("                     ProxyAPIKeyEnabled: 总开关(true=启用,错误密钥返回401;无有效密钥时开关不生效)")
	fmt.Println("                     与 OPENAI_KEY 一样自动加密存储,换设备需重新输入; 修改后立即生效无需重启")
	fmt.Println("                     旧版单密钥字段 ProxyAPIKey 会自动迁移为名称\"默认\"的列表条目")
	fmt.Println(" ▼ ModelAlias      : 模型别名映射,仅影响模型名字显示 {上游模型ID: 显示名称, 上游模型ID: 显示名称, ...}")
	fmt.Println(" ▼ ModelDetailedSettings : 模型详细设置,覆盖上游自动获取的值")
	fmt.Println("                     格式: {上游模型ID: {ContextLength: 上下文长度, MaxOutputTokens: 最大输出, Capabilities: [能力列表], VisionProxyModel: 视觉代理模型ID, VisionProxyPrompt: 视觉代理提示词, VisionImageQuality: 图片质量配置}}")
	fmt.Println("                     当 Capabilities 有定义时,优先使用此处的配置,否则使用全局 Capabilities")
	fmt.Println("                     VisionProxyModel: 主模型不支持图片时,收到图片请求会先用此模型识别图片,")
	fmt.Println("                       再把识别文本合并进主模型请求(图片本身不再转发给主模型)")
	fmt.Println("                     VisionProxyPrompt: 视觉代理自定义提示词(留空=使用全局 VisionProxyPrompt)")
	fmt.Println("                     VisionImageQuality: 本模型图片质量配置(留空=使用全局 VisionImageQuality)")
	fmt.Println("                       格式: {Quality: 枚举, CustomPercent: 自定义质量百分比}")
	fmt.Println("                     GifNormalize: 主模型 GIF 转换(本模型) true=转换/false=不转换/缺省跟随全局 GifNormalize")
	fmt.Println("                     AllowChatPreset: 是否允许该模型使用聊天预设(默认 false=不使用任何聊天预设,模型绑定与聊天预设面板均不生效)")
	fmt.Println("                     ChatPreset: 模型绑定的聊天预设名(需 AllowChatPreset=true;空=未绑定,使用聊天预设面板当前激活预设;优先级:模型绑定 > 聊天预设面板)")
	fmt.Println("                     AllowWorldBook: 是否允许该模型使用世界书(默认 false=不使用任何世界书,模型绑定与世界书面板均不生效)")
	fmt.Println("                     WorldBooks: 模型绑定的世界书列表(需 AllowWorldBook=true;空=未绑定,使用世界书面板中启用的世界书;优先级:模型绑定 > 世界书面板)")
	fmt.Println("                     识别结果按图片内容+提示词哈希缓存到 vision_cache/ 目录,重复图片直接命中缓存,不浪费 token")
	fmt.Println("                     示例: {\"gpt-4o\": {\"ContextLength\": 128000, \"MaxOutputTokens\": 16384}}")
	fmt.Println("                     示例: {\"deepseek-chat\": {\"VisionProxyModel\": \"gpt-4o\", \"VisionProxyPrompt\": \"请描述图片内容\"}}")
	fmt.Println(" ▼ VisionProxyPrompt : 全局默认视觉代理提示词,模型未自定义提示词时使用(留空=内置默认提示词)")
	fmt.Println("                     优先级: 模型自定义 VisionProxyPrompt > 全局 VisionProxyPrompt > 内置默认提示词")
	fmt.Println(" ▼ VisionImageQuality: 视觉识别时图片的压缩策略(枚举: original=原图/high=高质量/balanced=平衡/eco=节省流量/custom=自定义)")
	fmt.Println("                     优先级: 模型单独的 VisionImageQuality > 全局 VisionImageQuality")
	fmt.Println("                     CustomPercent: 仅 Quality=custom 时生效,压缩质量百分比(1-100)")
	fmt.Println("                     各档位: original=不压缩原样发送 · high=质量90% · balanced=质量70% · eco=质量40%+最长边1024 · custom=自定义质量")
	fmt.Println("                     图片统一转 JPEG(透明底填充白色),识别缓存键包含压缩参数,切换质量档位不会命中旧缓存")
	fmt.Println(" ▼ VisionProxyMemCacheSize : 视觉代理图片内存缓存大小(0=禁用,默认200)")
	fmt.Println("                     识别成功保存本地后同时放入内存,再次遇到相同图片直接命中内存(毫秒级),")
	fmt.Println("                     减少磁盘读取、延长固态寿命;启动时按修改时间预加载最近的 N 条到内存")
	fmt.Println(" ▼ GifNormalize    : 主模型 GIF 转换开关(默认关闭):主模型原生支持视觉/未配置视觉代理时,")
	fmt.Println("                     请求体里的 GIF 动图将被转换为 PNG 首帧再转发(仅保留首帧)")
	fmt.Println("                     部分上游/中转网关不接受 GIF(返回 400 invalid image input),开启可规避")
	fmt.Println("                     视觉代理路径不受此开关影响(它始终转换);模型级可用 ModelDetailedSettings 的 GifNormalize 覆盖(true/false,缺省跟随全局)")
	fmt.Println(" ▼ RequestPromptReplace: 客户端请求提示词原文替换规则,自动替换客户端请求中的指定文本")
	fmt.Println("                     格式: {规则名称: {enable, mode, role, index, prompt, replace}}")
	fmt.Println("                     优先级:")
	fmt.Println("                       role+index → 先按 role 过滤,再取第 N 条替换")
	fmt.Println("                       role 单独  → 替换所有匹配 role 的消息")
	fmt.Println("                       index 单独 → 按索引取第 N 条替换")
	fmt.Println("                     示例: {\"替换系统提示词\": {\"enable\": true, \"role\": \"system\", \"index\": 0, \"prompt\": \"你是一个AI\", \"replace\": \"你是助手\"}}")
	fmt.Println(" ▼ ChatPreset      : 聊天预设(类似 SillyTavern 提示词管理器),向客户端请求注入消息/预填充")
	fmt.Println("                     格式: {Enable: 总开关, Active: 激活预设名, Presets: [{Name, Entries: [{Enable, Name, Role, Content, Position, Depth, Merge}]}]}")
	fmt.Println("                     Role: system / user / assistant (Position=prefill 时固定 assistant)")
	fmt.Println("                     Position: start=最前 · before_history=系统提示之后/聊天历史之前 · after_history=聊天历史之后 · depth=聊天内深度(从末尾往前数) · prefill=预填充")
	fmt.Println("                     兼容旧值: after_system 等同 before_history · bottom 等同 after_history")
	fmt.Println("                     Depth: Position=depth 时的深度,0=最后一条之后,1=最后一条之前,依次类推")
	fmt.Println("                     Merge: true=合并到相邻同角色消息(prefill 合并到末尾 assistant),false=新建一条消息")
	fmt.Println("                     Content 占位符: {{model}} 模型ID · {{date}} 日期 · {{time}} 时间 · {{datetime}} 日期时间 · {{last_user}} 最后一条 user 消息文本")
	fmt.Println("                                    {{context_length}} 上下文长度 · {{max_output_tokens}} 最大输出 · {{capabilities}} 能力列表 · {{vision}} 视觉说明(原生/代理/不支持)")
	fmt.Println("                     示例: 预填充条目 {Role: assistant, Position: prefill, Content: \"好的，以下是续写：\"}")
	fmt.Println("                     工具调用兼容: 请求带 tools/functions 或处于工具轮次(末尾 tool/tool_calls)时自动跳过 prefill,其余条目正常注入")
	fmt.Println(" ▼ WorldBook       : 世界书(类似 SillyTavern 的 World Info / Lorebook),按聊天历史关键词触发条目并注入")
	fmt.Println("                     格式: {Enable: 总开关, ScanDepth: 扫描最近N条消息(默认4), MaxTokens: 触发内容token预算(0=不限), Recursion: 递归触发, Books: [{Enable, Name, Entries: [...]}]}")
	fmt.Println("                     Entry: {Enable, Name, Keys: [主关键词], SecondaryKeys: [次要关键词], Selective, SelectiveLogic(0=AND ANY/1=NOT ALL/2=NOT ANY/3=AND ALL),")
	fmt.Println("                            Constant: 常驻始终触发, Content: 注入内容, Role: system/user/assistant, Position: start/before_history/after_history/depth,")
	fmt.Println("                            Depth, Order: 同位置排序(大的先插入), Probability: 触发概率1-100, CaseSensitive, MatchWholeWords, Group: 互斥分组, ExcludeRecursion}")
	fmt.Println("                     触发条件: Constant=true 直接触发;否则主关键词任一命中(Selective=true 时再按 SelectiveLogic 判定次要关键词)")
	fmt.Println("                     位置含义与 ChatPreset 一致(不支持 prefill);多个世界书同时启用时全部生效")
	fmt.Println("                     配置页支持「导入酒馆世界书」: 兼容 SillyTavern 世界书导出 JSON 与角色卡 character_book")
	fmt.Println(" ▼ ModelContextPrompt : 模型上下文信息注入,在提示词中附加当前模型信息,帮助模型自我认知")
	fmt.Println("                     格式: {Enable: 开关, Position: 插入位置(prepend=插入到首条system之前/无system则新建, append=追加到末尾), Template: 模板}")
	fmt.Println("                     模板占位符: {model} 模型ID · {context_length} 上下文长度 · {max_output_tokens} 最大输出 · {capabilities} 能力列表 · {vision} 视觉能力说明(原生/代理/不支持)")
	fmt.Println("                     模型信息来自上游 /v1/models 元数据与 ModelDetailedSettings 手动配置(手动优先);能力优先用模型 Capabilities,否则用全局")
	fmt.Println("                     视觉说明自动判断:Capabilities含vision=原生支持;否则若配置 VisionProxyModel=由该代理模型识别;否则=不支持")
	fmt.Println("                     示例: {\"Enable\": true, \"Position\": \"prepend\", \"Template\": \"你运行在{model}上,上下文{context_length},最大输出{max_output_tokens},能力{capabilities},{vision}\"}")
	fmt.Println(" ▼ DoomLoopProtection : 末日循环保护,检测上游内容重复并熔断,防止客户端陷入重试死循环")
	fmt.Println("                     格式: {Enable: 总开关, Dedup: 内容去重(相邻块+全文尾部), RepeatCheck: 跨请求复读检测(请求+回复与上一轮相同), Warn: 跨请求警告注入(熔断/复读后下一轮注入system警告), MaxRepeat: 连续重复熔断阈值(>=2,默认3), WarnPrompt: 跨请求警告提示词, ThinkTag: 思考标签消毒,")
	fmt.Println("                           LimitRepeatEntries: 是否限记录条数, RepeatMaxEntries: 会话数上限(默认256),")
	fmt.Println("                           LimitRepeatTTL: 是否限记录有效期, RepeatTTLMin: 有效期分钟(默认30)}")
	fmt.Println("                     检测到连续重复达 MaxRepeat 次时: 跳过重复内容并强制收尾当前流(D方案),")
	fmt.Println("                     Warn 开启时在下一轮请求自动注入 system 警告提示词,让 AI 停止复读(C方案,只提醒一次)")
	fmt.Println("                     RepeatCheck 需记录每轮回复全文,且可能误伤正常重复提问,默认关闭")
	fmt.Println("                     ThinkTag 思考标签消毒总开关(独立于 Enable 生效,默认开启): ollama cloud 死循环根因防护——")
	fmt.Println("                       deepseek 系思考模型长上下文退化时会把字面 </thinking> 泄漏进正文,客户端回放该历史后")
	fmt.Println("                       上游渲染器会在裸 </thinking> 处截断消息历史导致死循环(ollama/ollama#17617)。")
	fmt.Println("                       本开关在转发边界把裸标签替换为 [THINK-START]/[THINK-END], 只处理裸闭标签(无配对开标签), 裸开标签与配对标签不影响上游渲染")
	fmt.Println("                     ThinkTagRequest 请求侧消毒(默认开启): 客户端历史 → 上游, 防上游截断 assistant 历史")
	fmt.Println("                     ThinkTagResponse 响应侧消毒(默认开启): 上游 → 客户端, 防脏标签污染客户端历史(根治)")
	fmt.Println("                     ThinkTagRoleAssistant/User/System/Tool 请求侧生效角色: 默认只处理 assistant(真正的污染源),")
	fmt.Println("                       其余默认关闭——工具输出(如阅读源码)里的字面标签多属内容的一部分,一并处理会反复误触发徽章")
	fmt.Println("                     示例: {\"Enable\": true, \"Dedup\": true, \"RepeatCheck\": false, \"Warn\": true, \"MaxRepeat\": 3, \"WarnPrompt\": \"请勿重复输出\"}")
	fmt.Println(" ▼ ConnPool         : 上游连接池设置(HTTP/2 + keep-alive 连接复用),保存后立即生效,无需重启")
	fmt.Println("                     格式: {MaxIdleConns: 全局最大空闲连接数, MaxIdleConnsPerHost: 每上游主机最大空闲连接数, MaxConnsPerHost: 每上游主机最大并发连接数,")
	fmt.Println("                           IdleConnTimeoutSec: 空闲连接回收秒数, TLSHandshakeTimeoutSec: TLS握手超时秒数, ForceHTTP2: 强制协商HTTP/2}")
	fmt.Println("                     0值回退内置默认: 空闲=100 每主机空闲=32 每主机上限=64 空闲超时=90s TLS超时=10s HTTP2=true")
	fmt.Println(" ▼ ProxyLimit       : 过载保护(并发闸门 + 请求体上限),防高并发 OOM,保存后立即生效,无需重启")
	fmt.Println("                     格式: {Enable: 总开关, LimitConcurrency: 是否限并发, MaxConcurrent: 最大并发数(默认32),")
	fmt.Println("                           LimitQueueTimeout: 是否限排队时间, QueueTimeoutSec: 排队超时秒(默认60),")
	fmt.Println("                           LimitRequestBody: 是否限请求体大小, MaxRequestBodyMB: 请求体上限MB(默认32)}")
	fmt.Println("                     限制用布尔开关控制(关闭=完全不限制),数值只填具体数字(0=用默认值)")
	fmt.Println("                     并发已满时请求排队,排队超时返回 503;请求体超过上限直接返回 413(不做任何解析)")
	fmt.Println("                     建议: 高并发带图片场景开启,MaxConcurrent 按内存与上游限流能力设置(如 16~64)")
	fmt.Println(" ▼ ServerTimeout    : 入站 HTTP 服务器超时(防慢速连接堆积),修改需重启程序生效")
	fmt.Println("                     格式: {LimitReadHeader: 是否限读头时间, ReadHeaderTimeoutSec: 读头超时秒(默认30),")
	fmt.Println("                           LimitIdle: 是否回收空闲连接, IdleTimeoutSec: 空闲回收秒(默认120),")
	fmt.Println("                           LimitMaxHeader: 是否限请求头大小, MaxHeaderMB: 请求头上限MB(默认1)}")
	fmt.Println("                     刻意不提供 WriteTimeout/ReadTimeout: 会切断 SSE 流式对话与大请求体上传")
	fmt.Println(" ▼ ServerTLS        : 入站 HTTPS 加密(自签名证书 / 自定义 CA),修改需重启程序生效")
	fmt.Println("                     三种端口各自独立,端口号必须互不相同:")
	fmt.Println("                       HTTP 端口   : 就是上面的 PORT(主监听端口),永远明文 HTTP,不可禁用")
	fmt.Println("                       HTTPS 端口  : HTTPSPortEnable + HTTPSPort,纯加密;用 http:// 访问会自动 308 跳转到 https://")
	fmt.Println("                       混合端口    : MixedPortEnable  + MixedPort,同端口按首字节自动识别 HTTP / HTTPS")
	fmt.Println("                     HTTPSRedirect: HTTPS 端口收到明文请求时是否自动跳转(true=308 跳转/false=返回 400)")
	fmt.Println("                     其它字段: CertMode: 证书来源(auto=自动生成/file=自定义),")
	fmt.Println("                           CertDir: 自动证书目录(默认 certs), CertFile: 证书文件, KeyFile: 私钥文件,")
	fmt.Println("                           CAFile: CA 证书(并入证书链;开启 ClientAuth 时用于校验客户端), ClientAuth: 是否要求客户端证书(mTLS)}")
	fmt.Println("                     auto 模式首次启动自动生成 certs/ca.crt + certs/server.crt(+key),服务器证书有效期 3 年、CA 10 年,")
	fmt.Println("                     临近过期或主机名变化会自动续签;配置页「下载 CA 证书」可直接导出 CA 给客户端/系统信任")
	fmt.Println("                     file 模式可使用 XCA / OpenSSL / mkcert 生成的证书;CAFile 留空则不附加证书链、也不支持 mTLS")
	fmt.Println("                     ⚠️ XCA 手动签发的证书常常没有 SAN(使用者可选名称),Chrome/Edge 只认 SAN 不认 CN → 必然报证书错误;")
	fmt.Println("                       此时配置 CAKeyFile(CA 私钥,需无密码)+ ReissueServerCert=true,程序会用你的 CA 重签一张 SAN 完整的证书")
	fmt.Println("                       重签结果写入 CertDir/server.crt + server.key(有效期 3 年,由同一 CA 签发,客户端无需重新信任)")
	fmt.Println("                     CAFile 可写多张证书(中间 CA + 根 CA),程序会把它们全部并入证书链,避免「证书链不完整」")
	fmt.Println("                     旧版单端口字段 ListenMode(http/both/https)会在启动时自动迁移为上述三端口配置")
	fmt.Println(" ▼ RealtimeLog      : 实时请求查看,内存记录最近的请求与响应,供配置页面「实时请求」页查看(不写磁盘,程序退出即清空)")
	fmt.Println("                     格式: {Enable: 开关, MaxEntries: 保留条数(1-1000,默认100), MaxBodyLen: 请求/响应体截断长度(字符,0=不截断,默认8000,上限5000000)}")
	fmt.Println("                     记录内容: 时间/客户端/路径/模型/原始请求体/转发上游请求体/响应体/状态码/耗时/token 用量")
	fmt.Println("════════════════════════════════════════════════════════════════════════════════════════════════════════════")
	fmt.Println("")
}

func printModelAliases() {
	// 获取上游模型列表
	req, err := http.NewRequest("GET", cfg.OpenAIBase+"/models", nil)
	if err != nil {
		fmt.Println("⚠️ 无法获取上游模型列表:", err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)

	client := &http.Client{Transport: getSharedTransport(), Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("⚠️ 无法连接上游获取模型列表:", err)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)

	var upstream struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &upstream); err != nil || len(upstream.Data) == 0 {
		fmt.Println("⚠️ 上游模型列表解析失败")
		return
	}

	// 获取模型元数据（上下文长度、输出上限等）
	modelMeta := fetchUpstreamModelMeta()

	fmt.Println("📋 上游拥有的模型:")
	for _, m := range upstream.Data {
		displayName := m.ID
		if alias, ok := cfg.ModelAlias[m.ID]; ok && alias != "" {
			displayName = alias
		}
		displayName = cfg.OpenAIPrefix + displayName + cfg.OpenAISuffix

		// 获取该模型的上下文信息
		meta := modelMeta[m.ID]
		ctxLen := meta.ContextLength
		maxOut := meta.MaxOutputTokens
		if ctxLen <= 0 {
			ctxLen = defaultContextLength()
		}
		if maxOut <= 0 {
			maxOut = defaultMaxOutputTokens()
		}

		fmt.Printf("   🧩 %s\n", displayName)
		fmt.Printf("       📎 上游模型ID: %s\n", m.ID)
		if alias, ok := cfg.ModelAlias[m.ID]; ok && alias != "" {
			fmt.Printf("       🔖 别名映射:   %s → %s\n", m.ID, alias)
		} else {
			fmt.Printf("       🔖 别名映射:   未设置，使用原始名称\n")
		}
		fmt.Printf("       📐 上下文长度: %d\n", ctxLen)
		fmt.Printf("       📤 最大输出:   %d\n", maxOut)
		// 优先使用 ModelDetailedSettings 中的 Capabilities
		modelCaps := cfg.Capabilities
		if setting, ok := cfg.ModelDetailedSettings[m.ID]; ok && len(setting.Capabilities) > 0 {
			modelCaps = setting.Capabilities
		}
		fmt.Printf("       🛠️  能力集合:   %v\n", modelCaps)
	}
	fmt.Println("")
}

func loadConfig() {
	defaultCfg := getDefaultConfig()

	data, err := os.ReadFile("config.json")
	if err != nil {
		// config.json 不存在 → 自动创建默认配置
		fmt.Println("📝 config.json 不存在，正在自动创建默认配置...")
		if err := saveConfig(defaultCfg); err != nil {
			fmt.Println("❌ 无法创建 config.json:", err)
			pauseAndExit()
		}
		fmt.Println("✅ config.json 已创建，请填写 OPENAI_BASE 和 OPENAI_KEY 后重新启动程序")
		pauseAndExit()
	}

	// 解析 JSON 原始字段，用于检测缺失字段
	var rawMap map[string]interface{}
	if err := json.Unmarshal(data, &rawMap); err != nil {
		fmt.Println("config.json 格式解析失败")
		pauseAndExit()
	}

	var stored Config
	if err := json.Unmarshal(data, &stored); err != nil {
		fmt.Println("config.json 格式解析失败")
		pauseAndExit()
	}

	// 检测每个字段是否存在于 JSON 中，缺失则用默认值补充
	needSave := false
	if _, ok := rawMap["IP"]; !ok {
		stored.IP = defaultCfg.IP
		needSave = true
	}
	if _, ok := rawMap["PORT"]; !ok {
		stored.PORT = defaultCfg.PORT
		needSave = true
	}
	if _, ok := rawMap["Log_Limit"]; !ok {
		stored.Log_Limit = defaultCfg.Log_Limit
		needSave = true
	}
	if _, ok := rawMap["Log_Responses"]; !ok {
		stored.Log_Responses = defaultCfg.Log_Responses
		needSave = true
	}
	if _, ok := rawMap["Log_Headers"]; !ok {
		stored.Log_Headers = defaultCfg.Log_Headers
		needSave = true
	}
	if _, ok := rawMap["Log_Body"]; !ok {
		stored.Log_Body = defaultCfg.Log_Body
		needSave = true
	}
	if _, ok := rawMap["OpenAI_Prefix"]; !ok {
		stored.OpenAIPrefix = defaultCfg.OpenAIPrefix
		needSave = true
	}
	if _, ok := rawMap["OpenAI_Suffix"]; !ok {
		stored.OpenAISuffix = defaultCfg.OpenAISuffix
		needSave = true
	}
	if _, ok := rawMap["StreamMode"]; ok {
		stored.StreamMode = normalizeStreamMode(stored.StreamMode)
		if stored.StreamMode == "" {
			stored.StreamMode = defaultCfg.StreamMode
			needSave = true
		}
	} else if legacyEnabled, ok := rawMap["EnableStream"].(bool); ok {
		stored.StreamMode = streamModeFromLegacy(legacyEnabled)
		needSave = true
	} else {
		stored.StreamMode = defaultCfg.StreamMode
		needSave = true
	}
	if _, ok := rawMap["Capabilities"]; !ok {
		stored.Capabilities = defaultCfg.Capabilities
		needSave = true
	}
	// 全局默认上下文长度 / 最大输出 token：旧配置缺字段或 <=0 时补默认并回写
	if _, ok := rawMap["DefaultContextLength"]; !ok || stored.DefaultContextLength <= 0 {
		stored.DefaultContextLength = defaultCfg.DefaultContextLength
		needSave = true
	}
	if _, ok := rawMap["DefaultMaxOutputTokens"]; !ok || stored.DefaultMaxOutputTokens <= 0 {
		stored.DefaultMaxOutputTokens = defaultCfg.DefaultMaxOutputTokens
		needSave = true
	}
	if _, ok := rawMap["OPENAI_BASE"]; !ok {
		stored.OpenAIBase = defaultCfg.OpenAIBase
		needSave = true
	}
	if _, ok := rawMap["OPENAI_KEY"]; !ok {
		stored.OpenAIKey = defaultCfg.OpenAIKey
		needSave = true
	}
	if _, ok := rawMap["ModelAlias"]; !ok {
		stored.ModelAlias = defaultCfg.ModelAlias
		needSave = true
	}
	if _, ok := rawMap["RequestPromptReplace"]; !ok {
		stored.RequestPromptReplace = defaultCfg.RequestPromptReplace
		needSave = true
	}
	if _, ok := rawMap["ChatPreset"]; !ok {
		stored.ChatPreset = defaultCfg.ChatPreset
		needSave = true
	} else {
		stored.ChatPreset = normalizeChatPreset(stored.ChatPreset)
	}
	if _, ok := rawMap["WorldBook"]; !ok {
		stored.WorldBook = defaultCfg.WorldBook
		needSave = true
	} else {
		stored.WorldBook = normalizeWorldBook(stored.WorldBook)
	}
	if _, ok := rawMap["VisionProxyPrompt"]; !ok {
		stored.VisionProxyPrompt = defaultCfg.VisionProxyPrompt
		needSave = true
	}
	if _, ok := rawMap["VisionImageQuality"]; ok {
		// 规范化图片质量枚举，非法值回退为 balanced
		vq := normalizeVisionQuality(ptrOrZero(stored.VisionImageQuality))
		stored.VisionImageQuality = &vq
	} else {
		stored.VisionImageQuality = defaultCfg.VisionImageQuality
		needSave = true
	}
	// 视觉代理图片内存缓存大小（0=禁用）
	if _, ok := rawMap["VisionProxyMemCacheSize"]; !ok {
		stored.VisionProxyMemCacheSize = defaultCfg.VisionProxyMemCacheSize
		needSave = true
	} else if stored.VisionProxyMemCacheSize < 0 {
		stored.VisionProxyMemCacheSize = 0
		needSave = true
	}
	// 直连路径 GIF 转换开关（默认关闭；字段缺失按默认 false，语义一致，无需强制回写）
	if _, ok := rawMap["GifNormalize"]; !ok {
		stored.GifNormalize = defaultCfg.GifNormalize
	}
	if _, ok := rawMap["ModelContextPrompt"]; !ok {
		stored.ModelContextPrompt = defaultCfg.ModelContextPrompt
		needSave = true
	} else {
		// 规范化插入位置
		stored.ModelContextPrompt.Position = normalizeCtxPos(stored.ModelContextPrompt.Position)
	}
	if _, ok := rawMap["DoomLoopProtection"]; !ok {
		stored.DoomLoopProtection = defaultCfg.DoomLoopProtection
		needSave = true
	} else {
		// 规范化熔断阈值
		stored.DoomLoopProtection = normalizeDoomLoop(stored.DoomLoopProtection)
		// 旧配置升级：DoomLoopProtection 存在但未声明 ThinkTag（旧字段缺失）时补默认开启，
		// 避免旧配置升级后丢失 ollama cloud 死循环防护
		if rawDlp, ok := rawMap["DoomLoopProtection"].(map[string]interface{}); ok {
			if _, hasThinkTag := rawDlp["ThinkTag"]; !hasThinkTag {
				stored.DoomLoopProtection.ThinkTag = defaultCfg.DoomLoopProtection.ThinkTag
				needSave = true
			}
			// 旧配置升级：请求侧/响应侧是新增的拆分开关，旧配置只有总开关 ThinkTag。
			// 缺失时两个方向都跟随总开关 → 升级后行为与旧版完全一致（不会突然放开或收紧防护）
			if _, has := rawDlp["ThinkTagRequest"]; !has {
				stored.DoomLoopProtection.ThinkTagRequest = stored.DoomLoopProtection.ThinkTag
				needSave = true
			}
			if _, has := rawDlp["ThinkTagResponse"]; !has {
				stored.DoomLoopProtection.ThinkTagResponse = stored.DoomLoopProtection.ThinkTag
				needSave = true
			}
			// 旧配置升级：请求侧生效角色是新增字段，默认只处理 assistant（真正的死循环污染源），
			// 其余角色默认关闭——避免工具输出里的字面标签造成误报
			if _, has := rawDlp["ThinkTagRoleAssistant"]; !has {
				stored.DoomLoopProtection.ThinkTagRoleAssistant = defaultCfg.DoomLoopProtection.ThinkTagRoleAssistant
				needSave = true
			}
			if _, has := rawDlp["ThinkTagRoleUser"]; !has {
				stored.DoomLoopProtection.ThinkTagRoleUser = defaultCfg.DoomLoopProtection.ThinkTagRoleUser
				needSave = true
			}
			if _, has := rawDlp["ThinkTagRoleSystem"]; !has {
				stored.DoomLoopProtection.ThinkTagRoleSystem = defaultCfg.DoomLoopProtection.ThinkTagRoleSystem
				needSave = true
			}
			if _, has := rawDlp["ThinkTagRoleTool"]; !has {
				stored.DoomLoopProtection.ThinkTagRoleTool = defaultCfg.DoomLoopProtection.ThinkTagRoleTool
				needSave = true
			}
			// 旧配置升级：复读记录上限字段缺失时补默认
			if _, has := rawDlp["RepeatMaxEntries"]; !has {
				stored.DoomLoopProtection.RepeatMaxEntries = defaultCfg.DoomLoopProtection.RepeatMaxEntries
				needSave = true
			}
			if _, has := rawDlp["RepeatTTLMin"]; !has {
				stored.DoomLoopProtection.RepeatTTLMin = defaultCfg.DoomLoopProtection.RepeatTTLMin
				needSave = true
			}
			// 旧配置升级：LimitRepeatEntries / LimitRepeatTTL 是新加的布尔开关，
			// 旧配置里没有这两个字段 → 反序列化为 false（= 不限制），
			// 必须显式补 true，否则升级后会意外变成「不限条数 / 永不过期」
			if _, has := rawDlp["LimitRepeatEntries"]; !has {
				stored.DoomLoopProtection.LimitRepeatEntries = defaultCfg.DoomLoopProtection.LimitRepeatEntries
				needSave = true
			}
			if _, has := rawDlp["LimitRepeatTTL"]; !has {
				stored.DoomLoopProtection.LimitRepeatTTL = defaultCfg.DoomLoopProtection.LimitRepeatTTL
				needSave = true
			}
		}
	}
	if _, ok := rawMap["ConnPool"]; !ok {
		stored.ConnPool = defaultCfg.ConnPool
		needSave = true
	} else {
		stored.ConnPool = normalizeConnPool(stored.ConnPool)
	}
	if _, ok := rawMap["ProxyLimit"]; !ok {
		stored.ProxyLimit = defaultCfg.ProxyLimit
		needSave = true
	} else {
		if migrateProxyLimitSwitches(&stored.ProxyLimit, rawMap["ProxyLimit"]) {
			needSave = true
		}
		stored.ProxyLimit = normalizeProxyLimit(stored.ProxyLimit)
	}
	if _, ok := rawMap["ServerTimeout"]; !ok {
		stored.ServerTimeout = defaultCfg.ServerTimeout
		needSave = true
	} else {
		if migrateServerTimeoutSwitches(&stored.ServerTimeout, rawMap["ServerTimeout"]) {
			needSave = true
		}
		stored.ServerTimeout = normalizeServerTimeout(stored.ServerTimeout)
	}
	// 入站 HTTPS 加密：缺字段时补默认（默认关闭 → 升级后保持原有 HTTP 行为）
	if _, ok := rawMap["ServerTLS"]; !ok {
		stored.ServerTLS = defaultCfg.ServerTLS
		needSave = true
	} else {
		// 旧版单端口 ListenMode(http/both/https) → 三端口模型（HTTPPort / HTTPSPort / MixedPort）
		if migrateServerTLSPorts(&stored.ServerTLS, rawMap["ServerTLS"], stored.PORT) {
			needSave = true
			fmt.Println("🔄 检测到旧版 ServerTLS.ListenMode，已迁移为三个独立端口配置")
		}
		// 旧配置没有 HTTPSRedirect 字段 → 反序列化为 false，
		// 与默认「明文访问 HTTPS 端口自动跳转」不一致，缺失时补默认 true
		if rawTLS, ok := rawMap["ServerTLS"].(map[string]interface{}); ok {
			if _, has := rawTLS["HTTPSRedirect"]; !has {
				stored.ServerTLS.HTTPSRedirect = defaultCfg.ServerTLS.HTTPSRedirect
				needSave = true
			}
		}
		stored.ServerTLS = normalizeServerTLS(stored.ServerTLS)
	}
	if _, ok := rawMap["RealtimeLog"]; !ok {
		stored.RealtimeLog = defaultCfg.RealtimeLog
		needSave = true
	} else {
		stored.RealtimeLog = normalizeRealtimeLog(stored.RealtimeLog)
		// 旧配置升级：RealtimeLog 存在但 MaxBodyLen 字段缺失时补默认——
		// 区分"显式 0=不截断"与"字段缺失反序列化为 0"，避免旧配置意外变成不截断
		if rawRL, ok := rawMap["RealtimeLog"].(map[string]interface{}); ok {
			if _, hasMBL := rawRL["MaxBodyLen"]; !hasMBL {
				stored.RealtimeLog.MaxBodyLen = defaultCfg.RealtimeLog.MaxBodyLen
				needSave = true
			}
		}
	}
	// 兼容迁移：旧版单密钥字段 ProxyAPIKey → 多密钥列表 ProxyAPIKeys（名称"默认"，启用）
	if _, hasNew := rawMap["ProxyAPIKeys"]; !hasNew && stored.ProxyAPIKey != "" {
		stored.ProxyAPIKeys = []ProxyAPIKeyEntry{{Name: defaultProxyKeyName, Key: stored.ProxyAPIKey, Enable: true}}
		stored.ProxyAPIKey = ""
		needSave = true
		fmt.Println("🔄 检测到旧版代理请求密钥（ProxyAPIKey），已迁移为多密钥列表（ProxyAPIKeys）")
	}
	// 迁移旧版替换规则：force / replaceWhole 布尔字段 → mode 枚举
	if migrateRequestPromptReplace(&stored, rawMap) {
		needSave = true
		fmt.Println("🔄 检测到旧的替换规则字段（force/replaceWhole），已迁移为 mode 枚举")
	}

	// 优先读取新字段 ModelDetailedSettings，兼容旧字段 ModelTokenSettings
	if _, ok := rawMap["ModelDetailedSettings"]; ok {
		// 新字段已存在，无需处理
	} else if oldVal, ok := rawMap["ModelTokenSettings"]; ok {
		// 旧字段存在 → 迁移到新字段
		if oldMap, ok := oldVal.(map[string]interface{}); ok {
			migrated := make(map[string]ModelDetailedSetting)
			for k, v := range oldMap {
				if oldSetting, ok := v.(map[string]interface{}); ok {
					newSetting := ModelDetailedSetting{}
					if cl, ok := oldSetting["ContextLength"].(float64); ok {
						newSetting.ContextLength = int64(cl)
					}
					if mot, ok := oldSetting["MaxOutputTokens"].(float64); ok {
						newSetting.MaxOutputTokens = int64(mot)
					}
					migrated[k] = newSetting
				}
			}
			stored.ModelDetailedSettings = migrated
		}
		needSave = true
		fmt.Println("🔄 检测到旧的 ModelTokenSettings，已自动迁移到 ModelDetailedSettings")
	} else {
		stored.ModelDetailedSettings = defaultCfg.ModelDetailedSettings
		needSave = true
	}

	if needSave {
		fmt.Println("🔄 检测到 config.json 有新字段，已自动更新")
		if err := saveConfig(stored); err != nil {
			fmt.Println("❌ 无法更新 config.json:", err)
			pauseAndExit()
		}
	}

	if stored.OpenAIBase == "" || stored.OpenAIKey == "" {
		fmt.Println("config.json 缺少 OPENAI_BASE 或 OPENAI_KEY")
		pauseAndExit()
	}

	stored.StreamMode = normalizeStreamMode(stored.StreamMode)

	plainKey, persistedKey, err := normalizeOpenAIKey(stored.OpenAIKey)
	if err != nil {
		fmt.Println("🔒 OPENAI_KEY 校验失败:", err)
		pauseAndExit()
	}

	// 处理 WebConfigPassword：明文自动加密回写；已加密则解密供登录比对
	var plainPw, persistedPw string
	if stored.WebConfigPassword != "" {
		plainPw, persistedPw, err = normalizeWebConfigPassword(stored.WebConfigPassword)
		if err != nil {
			fmt.Println("🔒 WebConfigPassword 校验失败:", err)
			pauseAndExit()
		}
	}

	// 处理 ProxyAPIKeys：逐条解密/加密（明文自动加密回写；已加密则解密供入站鉴权比对），
	// 同时计算每条密钥的引用值（KeyRef）供配置页「留空保持」匹配
	var plainProxyKeys []ProxyAPIKeyEntry
	persistedProxyKeys := make([]ProxyAPIKeyEntry, 0, len(stored.ProxyAPIKeys))
	anyProxyKeyPersisted := false
	for i, entry := range stored.ProxyAPIKeys {
		plainEntryKey, persistedEntryKey, perr := normalizeProxyAPIKey(entry.Key)
		if perr != nil {
			fmt.Printf("🔒 ProxyAPIKeys[%d] (%s) 校验失败: %v\n", i, entry.Name, perr)
			pauseAndExit()
		}
		encrypted := entry.Key
		if persistedEntryKey != "" {
			encrypted = persistedEntryKey
			anyProxyKeyPersisted = true
		}
		plainEntry := ProxyAPIKeyEntry{Name: entry.Name, Key: plainEntryKey, Enable: entry.Enable}
		if encrypted != "" {
			plainEntry.KeyRef = proxyKeyRef(encrypted)
		}
		plainProxyKeys = append(plainProxyKeys, plainEntry)
		persistedProxyKeys = append(persistedProxyKeys, ProxyAPIKeyEntry{Name: entry.Name, Key: encrypted, Enable: entry.Enable})
	}

	cfg = stored
	cfg.OpenAIKey = plainKey
	cfg.WebConfigPassword = plainPw
	cfg.ProxyAPIKey = "" // 旧版单密钥字段已迁移到列表，运行时不再使用
	cfg.ProxyAPIKeys = plainProxyKeys

	if persistedKey != "" || persistedPw != "" || anyProxyKeyPersisted {
		if persistedKey != "" {
			stored.OpenAIKey = persistedKey
		}
		if persistedPw != "" {
			stored.WebConfigPassword = persistedPw
		}
		stored.ProxyAPIKeys = persistedProxyKeys
		if err := saveConfig(stored); err != nil {
			fmt.Println("🔒 配置加密回写失败:", err)
			pauseAndExit()
		}
		if persistedKey != "" {
			fmt.Println("🔒 OPENAI_KEY 已按本机信息加密并回写到 config.json")
		}
		if persistedPw != "" {
			fmt.Println("🔒 WebConfigPassword 已按本机信息加密并回写到 config.json")
		}
		if anyProxyKeyPersisted {
			fmt.Println("🔒 ProxyAPIKeys 密钥已按本机信息加密并回写到 config.json")
		}
	}

	// 记录文件中持久化的密钥/密码格式，供配置管理页面在未修改时原样写回
	storedOpenAIKey = stored.OpenAIKey
	storedWebConfigPassword = stored.WebConfigPassword
	storedProxyAPIKeys = persistedProxyKeys

	// 应用连接池配置（构建共享 Transport）
	applyConnPoolConfig(stored.ConnPool)
	// 应用过载保护（并发信号量容量）
	applyProxyLimitConfig(stored.ProxyLimit)

	// 应用视觉代理图片内存缓存大小，并预加载最近的识别结果到内存
	setVisionMemCacheCap(stored.VisionProxyMemCacheSize)
	preloadVisionMemCache(stored.VisionProxyMemCacheSize)
}

func pauseAndExit() {
	fmt.Println("按回车键退出...")
	fmt.Scanln()
	os.Exit(1)
}

func normalizeOpenAIKey(value string) (string, string, error) {
	if strings.HasPrefix(value, encryptedKeyPrefix) {
		plainKey, err := decryptOpenAIKey(value)
		return plainKey, "", err
	}

	encryptedKey, err := encryptOpenAIKey(value)
	if err != nil {
		return "", "", err
	}

	return value, encryptedKey, nil
}

// normalizeWebConfigPassword 处理网页访问密码：
// 已加密 → 解密返回明文；明文 → 加密返回持久化值（兼容旧版明文配置）
func normalizeWebConfigPassword(value string) (string, string, error) {
	if value == "" {
		return "", "", nil
	}
	if strings.HasPrefix(value, encryptedKeyPrefix) {
		plain, err := decryptWebConfigPassword(value)
		return plain, "", err
	}
	encrypted, err := encryptWebConfigPassword(value)
	if err != nil {
		return "", "", err
	}
	return value, encrypted, nil
}

// encryptWebConfigPassword 使用与 OPENAI_KEY 相同的 AES-GCM 加密方式（机器指纹+UUID 派生密钥）
func encryptWebConfigPassword(plain string) (string, error) {
	return encryptOpenAIKey(plain)
}

// decryptWebConfigPassword 解密网页访问密码（与 OPENAI_KEY 相同算法）
func decryptWebConfigPassword(value string) (string, error) {
	return decryptOpenAIKey(value)
}

// normalizeProxyAPIKey 处理代理请求 API 密钥：
// 已加密 → 解密返回明文；明文 → 剥离误粘贴的 "Bearer " 前缀后加密，返回持久化值。
// 自动剥离前缀是为了兼容用户从文档/客户端直接复制 "Bearer sk-xxx" 粘贴的场景：
// 存储纯净密钥后，客户端无论发送 "Authorization: Bearer sk-xxx" 还是裸 "sk-xxx" 都能通过校验。
func normalizeProxyAPIKey(value string) (string, string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", nil
	}
	if strings.HasPrefix(value, encryptedKeyPrefix) {
		plain, err := decryptOpenAIKey(value)
		return plain, "", err
	}
	// 剥离误粘贴的 "Bearer " 前缀（大小写不敏感）
	if len(value) >= 7 && strings.EqualFold(value[:7], "Bearer ") {
		value = strings.TrimSpace(value[7:])
	}
	encrypted, err := encryptOpenAIKey(value)
	if err != nil {
		return "", "", err
	}
	return value, encrypted, nil
}

func normalizeStreamMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case streamModeForceStream:
		return streamModeForceStream
	case streamModeForceClose:
		return streamModeForceClose
	case streamModePreserve:
		return streamModePreserve
	default:
		return streamModePreserve
	}
}

func streamModeFromLegacy(enabled bool) string {
	if enabled {
		return streamModePreserve
	}
	return streamModeForceClose
}

func encryptOpenAIKey(plainKey string) (string, error) {
	fingerprint, err := getMachineFingerprint()
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(deriveKey(fingerprint, secretUUID))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}

	cipherText := gcm.Seal(nil, nonce, []byte(plainKey), []byte(fingerprint))
	payload := append(nonce, cipherText...)

	return encryptedKeyPrefix + fingerprint + "|" + base64.StdEncoding.EncodeToString(payload), nil
}

func decryptOpenAIKey(value string) (string, error) {
	parts := strings.SplitN(value, "|", 3)
	if len(parts) != 3 {
		// 检测是否为旧格式（4段，含 UUID 尾巴）
		oldParts := strings.SplitN(value, "|", 4)
		if len(oldParts) == 4 {
			return "", errors.New("🔒 检测到旧版加密格式已不再支持。请在 config.json 中将 OPENAI_KEY 改为明文密钥后重新启动（程序会自动以新格式加密保存）")
		}
		return "", errors.New("🔒 已加密格式不正确，请在 config.json 中填写明文 OPENAI_KEY 后重新启动（程序会自动加密保存）")
	}

	fingerprint, err := getMachineFingerprint()
	if err != nil {
		return "", err
	}
	if parts[1] != fingerprint {
		return "", errors.New("🔒 机器码不匹配，需要重新输入 OPENAI_KEY")
	}

	// parts[2] 如果含有 |，说明是旧格式（Base64数据|UUID），截断取前半部分
	dataPart := parts[2]
	if idx := strings.Index(dataPart, "|"); idx >= 0 {
		return "", errors.New("🔒 检测到旧版加密格式，已不再支持。请在 config.json 中将 OPENAI_KEY 改为明文密钥后重新启动（程序会自动以新格式加密保存）")
	}

	payload, err := base64.StdEncoding.DecodeString(dataPart)
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(deriveKey(fingerprint, secretUUID))
	if err != nil {
		return "", err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}

	nonceSize := gcm.NonceSize()
	if len(payload) < nonceSize {
		return "", errors.New("🔒 已加密数据损坏")
	}

	plainKey, err := gcm.Open(nil, payload[:nonceSize], payload[nonceSize:], []byte(fingerprint))
	if err != nil {
		return "", err
	}

	return string(plainKey), nil
}

func deriveKey(fingerprint, uuid string) []byte {
	sum := sha256.Sum256([]byte("Remote Convert Ollama:" + fingerprint + ":" + uuid))
	return sum[:]
}

func getSystemDriveSerial() (string, error) {
	if runtime.GOOS == "windows" {
		kernel32 := syscall.NewLazyDLL("kernel32.dll")
		getVolumeInfo := kernel32.NewProc("GetVolumeInformationW")

		rootPath, _ := syscall.UTF16PtrFromString("C:\\")
		var volumeSerial uint32

		ret, _, err := getVolumeInfo.Call(
			uintptr(unsafe.Pointer(rootPath)),      // 根目录路径
			0,                                      // 卷名缓冲区（不需要）
			0,                                      // 卷名缓冲区大小
			uintptr(unsafe.Pointer(&volumeSerial)), // ← 序列号输出
			0,                                      // 最大组件长度（不需要）
			0,                                      // 文件系统标志（不需要）
			0,                                      // 文件系统名缓冲区（不需要）
			0,                                      // 文件系统名缓冲区大小
		)
		if ret == 0 {
			return "", fmt.Errorf("获取卷序列号失败: %v", err)
		}

		return fmt.Sprintf("%08X", volumeSerial), nil
	}

	// Linux/macOS 回退：读取 /etc/machine-id
	data, err := os.ReadFile("/etc/machine-id")
	if err == nil {
		return strings.TrimSpace(string(data)), nil
	}

	return "", errors.New("不支持获取系统盘特征码的当前平台")
}

func getMachineFingerprint() (string, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return "", err
	}

	diskSerial, err := getSystemDriveSerial()
	if err != nil {
		return "", err
	}

	parts := []string{
		strings.ToLower(strings.TrimSpace(hostname)),
		runtime.GOOS,
		runtime.GOARCH,
		diskSerial,
	}

	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:]), nil
}

func saveConfig(stored Config) error {
	data, err := json.MarshalIndent(stored, "", "\t")
	if err != nil {
		return err
	}

	data = append(data, '\n')
	return os.WriteFile("config.json", data, 0644)
}

// ==================== 实时请求查看（Realtime Log） ====================
// 在内存中记录最近的请求与响应（客户端原始请求体 / 转发上游请求体 / 响应体 / 耗时 / token 用量），
// 供配置管理页面「实时请求」标签页实时查看（SSE 推送 + 手动刷新）。
// 只存内存、不写磁盘；条数由 RealtimeLog.MaxEntries 控制，体量由 MaxBodyLen 截断。

type realtimeEntry struct {
	// mu 保护字段并发读写：请求线程在 addProtection/finish 中写入，
	// SSE/API 线程通过 clone() 读取（clone 产生独立副本供序列化，避免数据竞争）
	mu sync.Mutex `json:"-"`

	ID           int64  `json:"ID"`
	Time         string `json:"Time"`     // HH:MM:SS
	TimeFull     string `json:"TimeFull"` // 完整时间（含日期）
	Client       string `json:"Client"`
	Method       string `json:"Method"`
	Path         string `json:"Path"`
	Model        string `json:"Model"`
	Stream       bool   `json:"Stream"`
	Status       int    `json:"Status"`
	DurationMs   int64  `json:"DurationMs"`
	ReqBody      string `json:"ReqBody"`  // 客户端原始请求体（截断）
	UpBody       string `json:"UpBody"`   // 注入链处理后的转发上游请求体（截断）
	RespBody     string `json:"RespBody"` // 响应体（截断；流式为 SSE 原文）
	ReqTrunc     bool   `json:"ReqTrunc"`
	UpTrunc      bool   `json:"UpTrunc"`
	RespTrunc    bool   `json:"RespTrunc"`
	InTokens     int    `json:"InTokens"`
	OutTokens    int    `json:"OutTokens"`
	CachedTokens int    `json:"CachedTokens"`
	// TokenSource token 用量来源："upstream"=上游返回的真实值 / "estimate"=上游未返回 usage 时的本地估算
	TokenSource string `json:"TokenSource,omitempty"`
	// ClientKey 客户端使用的代理请求密钥名称（多密钥鉴权通过时记录，用于区分请求来源；未启用鉴权为空）
	ClientKey string `json:"ClientKey,omitempty"`
	// Protections 本次请求触发的末日循环保护/处理链标记（如思考标签消毒、去重熔断、视觉代理等）
	Protections []string `json:"Protections,omitempty"`
}

// clone 生成条目的独立副本（锁内字段快照），供 SSE/API 序列化使用；
// 避免订阅者 Marshal 时与请求线程的写入发生数据竞争（不拷贝 mu）
func (e *realtimeEntry) clone() *realtimeEntry {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := &realtimeEntry{
		ID:           e.ID,
		Time:         e.Time,
		TimeFull:     e.TimeFull,
		Client:       e.Client,
		Method:       e.Method,
		Path:         e.Path,
		Model:        e.Model,
		Stream:       e.Stream,
		Status:       e.Status,
		DurationMs:   e.DurationMs,
		ReqBody:      e.ReqBody,
		UpBody:       e.UpBody,
		RespBody:     e.RespBody,
		ReqTrunc:     e.ReqTrunc,
		UpTrunc:      e.UpTrunc,
		RespTrunc:    e.RespTrunc,
		InTokens:     e.InTokens,
		OutTokens:    e.OutTokens,
		CachedTokens: e.CachedTokens,
		TokenSource:  e.TokenSource,
		ClientKey:    e.ClientKey,
	}
	if len(e.Protections) > 0 {
		c.Protections = append([]string(nil), e.Protections...)
	}
	return c
}

// 实时记录中的保护/处理标记键（前端按这些键做名称与颜色映射）
const (
	rtProtThinkTagReq   = "think-tag-req"   // 请求侧思考标签消毒
	rtProtThinkTagResp  = "think-tag-resp"  // 响应侧思考标签消毒
	rtProtDedupSkip     = "dedup-skip"      // 流式相邻块去重（跳过重复块）
	rtProtDedupTail     = "dedup-tail"      // 流式全文尾部去重（截断重复片段）
	rtProtDedupTrip     = "dedup-trip"      // 连续重复熔断（强制收尾）
	rtProtRepeatInner   = "repeat-internal" // 非流式响应内部重复
	rtProtRepeatCross   = "repeat-cross"    // 跨请求复读
	rtProtWarnInject    = "warn-inject"     // 跨请求警告注入
	rtProtAssistantLoop = "assistant-loop"  // assistant 消息重复（自问自答循环）
	rtProtVisionProxy   = "vision-proxy"    // 视觉代理识别
	rtProtGifNormalize  = "gif-normalize"   // 主模型 GIF 转换（GIF→PNG 首帧）
	rtProtCtxInject     = "ctx-inject"      // 模型上下文注入
	rtProtPromptReplace = "prompt-replace"  // 客户端请求提示词原文替换
	rtProtChatPreset    = "chat-preset"     // 聊天预设（插入/预填充）
	rtProtWorldBook     = "world-book"      // 世界书（关键词触发注入）
	rtProtModelAlias    = "model-alias"     // 模型名还原
)

// realtimeLogStore 实时请求记录环形缓冲 + SSE 订阅者
var realtimeLogStore = struct {
	sync.Mutex
	entries []*realtimeEntry
	nextID  int64
	subs    map[chan *realtimeEntry]struct{}
}{subs: make(map[chan *realtimeEntry]struct{})}

// realtimeTailWindow 响应尾部窗口大小：流式 usage 通常在末尾，
// 单独保留尾部窗口用于 token 解析（不受展示截断影响）
const realtimeTailWindow = 8192

// realtimeTrimLocked 裁剪缓冲到配置容量（调用方需持锁）
func realtimeTrimLocked() {
	max := normalizeRealtimeLog(cfg.RealtimeLog).MaxEntries
	if len(realtimeLogStore.entries) > max {
		// 复制尾部，避免切片持续引用旧底层数组导致内存不释放
		tail := make([]*realtimeEntry, max)
		copy(tail, realtimeLogStore.entries[len(realtimeLogStore.entries)-max:])
		realtimeLogStore.entries = tail
	}
}

// realtimeSubsLocked 取订阅者快照（调用方需持锁）
func realtimeSubsLocked() []chan *realtimeEntry {
	subs := make([]chan *realtimeEntry, 0, len(realtimeLogStore.subs))
	for ch := range realtimeLogStore.subs {
		subs = append(subs, ch)
	}
	return subs
}

// realtimeBroadcast 广播条目（非阻塞：慢订阅者丢弃本条，绝不阻塞请求路径）。
// 发送 clone 快照：订阅者序列化时不会与请求线程的字段写入竞争
func realtimeBroadcast(subs []chan *realtimeEntry, e *realtimeEntry) {
	snap := e.clone()
	for _, ch := range subs {
		select {
		case ch <- snap:
		default:
		}
	}
}

// realtimeAdd 记录一条请求（环形缓冲，超出容量丢弃最旧；广播给 SSE 订阅者）
func realtimeAdd(e *realtimeEntry) {
	if e == nil {
		return
	}
	realtimeLogStore.Lock()
	realtimeLogStore.nextID++
	e.ID = realtimeLogStore.nextID
	realtimeLogStore.entries = append(realtimeLogStore.entries, e)
	realtimeTrimLocked()
	subs := realtimeSubsLocked()
	realtimeLogStore.Unlock()

	realtimeBroadcast(subs, e)
}

// realtimeUpdate 更新已记录条目并广播（请求完成时调用；
// 条目已被挤出缓冲时重新追加，保证前端能收到最终结果）
func realtimeUpdate(e *realtimeEntry) {
	if e == nil {
		return
	}
	realtimeLogStore.Lock()
	found := false
	for _, it := range realtimeLogStore.entries {
		if it == e {
			found = true
			break
		}
	}
	if !found {
		realtimeLogStore.entries = append(realtimeLogStore.entries, e)
		realtimeTrimLocked()
	}
	subs := realtimeSubsLocked()
	realtimeLogStore.Unlock()

	realtimeBroadcast(subs, e)
}

// realtimeSnapshot 返回 ID 大于 after 的所有条目副本（after<=0 时返回全部，从旧到新）
func realtimeSnapshot(after int64) []*realtimeEntry {
	realtimeLogStore.Lock()
	defer realtimeLogStore.Unlock()
	out := make([]*realtimeEntry, 0, len(realtimeLogStore.entries))
	for _, e := range realtimeLogStore.entries {
		if e.ID > after {
			out = append(out, e.clone())
		}
	}
	return out
}

// realtimeClearAll 清空所有记录
func realtimeClearAll() {
	realtimeLogStore.Lock()
	realtimeLogStore.entries = nil
	realtimeLogStore.Unlock()
}

// realtimeSubscribe 订阅新条目（带缓冲通道，满时丢弃）
func realtimeSubscribe(ch chan *realtimeEntry) {
	realtimeLogStore.Lock()
	realtimeLogStore.subs[ch] = struct{}{}
	realtimeLogStore.Unlock()
}

// realtimeUnsubscribe 取消订阅
func realtimeUnsubscribe(ch chan *realtimeEntry) {
	realtimeLogStore.Lock()
	delete(realtimeLogStore.subs, ch)
	realtimeLogStore.Unlock()
}

// realtimeCaptureWriter 响应捕获写入器：捕获状态码与响应体（head 用于展示，tail 用于 token 解析）
type realtimeCaptureWriter struct {
	http.ResponseWriter
	head      []byte // 展示用：最多 limit 字节
	tail      []byte // 尾部滚动窗口：最近 realtimeTailWindow 字节
	limit     int
	truncated bool
	status    int
	wrote     bool
}

func (c *realtimeCaptureWriter) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *realtimeCaptureWriter) Write(p []byte) (int, error) {
	if !c.wrote {
		c.status = http.StatusOK
		c.wrote = true
	}
	// head 累积（limit>0 时超出后标记截断不再累积；limit<=0 表示不截断，无限累积）
	if c.limit <= 0 {
		c.head = append(c.head, p...)
	} else if !c.truncated && len(c.head) < c.limit {
		remain := c.limit - len(c.head)
		if len(p) <= remain {
			c.head = append(c.head, p...)
		} else {
			c.head = append(c.head, p[:remain]...)
			c.truncated = true
		}
	} else if len(c.head) >= c.limit {
		c.truncated = true
	}
	// tail 滚动窗口（token 解析用，不受展示截断影响）
	if len(p) >= realtimeTailWindow {
		c.tail = append(c.tail[:0], p[len(p)-realtimeTailWindow:]...)
	} else {
		c.tail = append(c.tail, p...)
		if len(c.tail) > realtimeTailWindow {
			copy(c.tail, c.tail[len(c.tail)-realtimeTailWindow:])
			c.tail = c.tail[:realtimeTailWindow]
		}
	}
	return c.ResponseWriter.Write(p)
}

// realtimeFlushWriter 带 Flush 透传的捕获写入器（底层支持 Flusher 时使用，
// 保证 handler 的 w.(http.Flusher) 断言行为与未包装时一致）
type realtimeFlushWriter struct {
	*realtimeCaptureWriter
}

func (f *realtimeFlushWriter) Flush() {
	if fl, ok := f.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

// realtimeRecorder 一次请求的记录器
type realtimeRecorder struct {
	entry *realtimeEntry
	cap   *realtimeCaptureWriter
	start time.Time
}

// realtimeRecorderCtxKey 请求 context 中实时记录器的键：
// logAllRequests 把记录器放入 context，handler 内部即可用 markProtection 标记触发的保护
type realtimeRecorderCtxKey struct{}

// token 用量来源标记键（实时请求页据此显示 Token[上游]/Token[估算]，与终端日志一致）
const (
	tokenSrcUpstream = "upstream" // token 用量来自上游返回的真实值
	tokenSrcEstimate = "estimate" // 上游未返回 usage，本地估算兜底
)

// tokenSourceKey 把终端日志的用量来源文案（上游/估算）转为稳定的标记键
func tokenSourceKey(label string) string {
	if label == "估算" {
		return tokenSrcEstimate
	}
	return tokenSrcUpstream
}

// markTokenSource 标记本次请求的 token 用量来源（"upstream"/"estimate"）。
// 供实时请求页显示 Token[上游]/Token[估算]，与终端日志的 [上游]/[估算] 保持一致。
func markTokenSource(r *http.Request, source string) {
	if r == nil || source == "" {
		return
	}
	if rec, ok := r.Context().Value(realtimeRecorderCtxKey{}).(*realtimeRecorder); ok && rec != nil {
		rec.setTokenSource(source)
	}
}

// setTokenSource 线程安全地记录 token 用量来源（后者覆盖前者，与终端最后一条日志一致）
func (rec *realtimeRecorder) setTokenSource(source string) {
	if rec == nil || source == "" {
		return
	}
	e := rec.entry
	e.mu.Lock()
	e.TokenSource = source
	e.mu.Unlock()
}

// setClientKey 线程安全地记录客户端使用的代理请求密钥名称（多密钥鉴权通过时调用，区分请求来源），
// 并重新广播：新建记录时尚未鉴权（密钥名未知），此处更新后立即推送，
// 让前端「进行中」的条目即时显示密钥名（同 ID 原位更新）
func (rec *realtimeRecorder) setClientKey(name string) {
	if rec == nil || name == "" {
		return
	}
	e := rec.entry
	e.mu.Lock()
	e.ClientKey = name
	e.mu.Unlock()
	realtimeUpdate(e)
}

// markProtection 在实时记录上标记一次保护/处理触发（无记录器或未启用时静默忽略）。
// name 取值见 rtProt* 常量；同一请求内同名标记自动去重。
func markProtection(r *http.Request, name string) {
	if r == nil || name == "" {
		return
	}
	if rec, ok := r.Context().Value(realtimeRecorderCtxKey{}).(*realtimeRecorder); ok && rec != nil {
		rec.addProtection(name)
	}
}

// addProtection 线程安全地追加保护标记（去重）
func (rec *realtimeRecorder) addProtection(name string) {
	if rec == nil || name == "" {
		return
	}
	e := rec.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.Protections {
		if p == name {
			return
		}
	}
	e.Protections = append(e.Protections, name)
}

// newRealtimeRecorder 创建记录器并包装响应写入器（返回包装后的 w 与记录器），
// 同时立即登记一条「进行中」记录（Status=0），请求结束时由 finish() 更新并再广播一次
func newRealtimeRecorder(w http.ResponseWriter, r *http.Request, rawBody []byte) (http.ResponseWriter, *realtimeRecorder) {
	rl := normalizeRealtimeLog(cfg.RealtimeLog)
	// 解析模型与流式标记
	var meta struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.Unmarshal(rawBody, &meta)

	e := &realtimeEntry{
		Time:     time.Now().Format("15:04:05"),
		TimeFull: time.Now().Format("2006-01-02 15:04:05"),
		Client:   clientIP(r),
		Method:   r.Method,
		Path:     r.URL.Path,
		Model:    meta.Model,
		Stream:   meta.Stream,
		Status:   0,
	}
	// 客户端原始请求体（截断）
	e.ReqBody, e.ReqTrunc = truncateBodyString(rawBody, rl.MaxBodyLen)

	cap := &realtimeCaptureWriter{ResponseWriter: w, limit: rl.MaxBodyLen}
	var wrapped http.ResponseWriter
	if _, ok := w.(http.Flusher); ok {
		wrapped = &realtimeFlushWriter{realtimeCaptureWriter: cap}
	} else {
		wrapped = cap
	}
	realtimeAdd(e) // 立即登记：前端可实时看到「进行中」的请求
	return wrapped, &realtimeRecorder{entry: e, cap: cap, start: time.Now()}
}

// setUpstreamBody 记录注入链处理后的转发上游请求体（截断）
func (rec *realtimeRecorder) setUpstreamBody(body []byte) {
	if rec == nil {
		return
	}
	up, trunc := truncateBodyString(body, normalizeRealtimeLog(cfg.RealtimeLog).MaxBodyLen)
	e := rec.entry
	e.mu.Lock()
	e.UpBody, e.UpTrunc = up, trunc
	e.mu.Unlock()
}

// finish 收尾：填入状态码/耗时/响应体/token 用量，并推入环形缓冲
func (rec *realtimeRecorder) finish() {
	if rec == nil {
		return
	}
	e := rec.entry
	durationMs := time.Since(rec.start).Milliseconds()
	status := -1 // handler 未写任何内容（客户端断开/提前 return）→ -1 表示无响应
	if rec.cap.wrote {
		status = rec.cap.status
	}
	respBody := string(rec.cap.head)
	respTrunc := rec.cap.truncated
	// token 用量：优先从尾部窗口解析（流式 usage 在末尾）
	tailStr := string(rec.cap.tail)
	inTokens := lastMatchInt(rePromptEvalCount, tailStr)
	if inTokens == 0 {
		inTokens = lastMatchInt(rePromptTokens, tailStr)
	}
	outTokens := lastMatchInt(reEvalCount, tailStr)
	if outTokens == 0 {
		outTokens = lastMatchInt(reCompletionTokens, tailStr)
	}
	cachedTokens := lastMatchInt(rePromptEvalCached, tailStr)
	if cachedTokens == 0 {
		cachedTokens = lastMatchInt(reCachedTokens, tailStr)
	}
	if cachedTokens == 0 {
		cachedTokens = lastMatchInt(rePromptCacheHit, tailStr) // DeepSeek 原生字段
	}
	if cachedTokens == 0 {
		cachedTokens = lastMatchInt(reCacheReadInput, tailStr) // Anthropic 规范字段
	}

	e.mu.Lock()
	e.DurationMs = durationMs
	e.Status = status
	e.RespBody = respBody
	e.RespTrunc = respTrunc
	e.InTokens = inTokens
	e.OutTokens = outTokens
	e.CachedTokens = cachedTokens
	e.mu.Unlock()

	realtimeUpdate(e) // 更新为最终状态（含响应体/耗时/token），并广播
}

// token 提取正则（Ollama / OpenAI / DeepSeek / Anthropic 多种规范字段）
var (
	rePromptEvalCount  = regexp.MustCompile(`"prompt_eval_count"\s*:\s*(\d+)`)
	reEvalCount        = regexp.MustCompile(`"eval_count"\s*:\s*(\d+)`)
	rePromptEvalCached = regexp.MustCompile(`"prompt_eval_cached_count"\s*:\s*(\d+)`)
	rePromptTokens     = regexp.MustCompile(`"prompt_tokens"\s*:\s*(\d+)`)
	reCompletionTokens = regexp.MustCompile(`"completion_tokens"\s*:\s*(\d+)`)
	reCachedTokens     = regexp.MustCompile(`"cached_tokens"\s*:\s*(\d+)`)
	// rePromptCacheHit DeepSeek 官方 API 缓存命中字段（prompt_cache_hit_tokens）
	rePromptCacheHit = regexp.MustCompile(`"prompt_cache_hit_tokens"\s*:\s*(\d+)`)
	// reCacheReadInput Anthropic 规范缓存命中字段（cache_read_input_tokens）
	reCacheReadInput = regexp.MustCompile(`"cache_read_input_tokens"\s*:\s*(\d+)`)
)

// lastMatchInt 取正则最后一次匹配的数值（流式末尾 usage 才是最终值）
func lastMatchInt(re *regexp.Regexp, s string) int {
	ms := re.FindAllStringSubmatch(s, -1)
	if len(ms) == 0 {
		return 0
	}
	v, _ := strconv.Atoi(ms[len(ms)-1][1])
	return v
}

// truncateBodyString 把请求体按字符（rune）截断到 n 个字符后返回字符串。
//
// [高并发内存安全] 不要写成 truncateBytes(string(body), n)：那样会先把整份请求体
// 复制成 string（带图片时单份就可达数十 MB），再截断丢掉 99.9%，纯属浪费；
// 高并发下这部分临时垃圾会直接把进程推到 OOM。本函数直接扫描 []byte，
// 只在末尾做一次必要的 string() 转换。
func truncateBodyString(body []byte, n int) (string, bool) {
	if n <= 0 || len(body) <= n {
		// 字节数 <= 字符上限时，字符数必然也 <= 上限，无需扫描
		return string(body), false
	}
	count := 0
	for i := 0; i < len(body); {
		if count == n {
			return string(body[:i]), true
		}
		_, size := utf8.DecodeRune(body[i:])
		if size <= 0 {
			size = 1
		}
		i += size
		count++
	}
	return string(body), false
}

// truncateBytes 按字符截断字符串到 n 个字符（按 rune，避免切断中文多字节字符），
// 返回 (截断后文本, 是否发生了截断)
func truncateBytes(s string, n int) (string, bool) {
	if n <= 0 || len(s) <= n {
		return s, false
	}
	// [高并发内存安全] 这里绝不能用 []rune(s) —— 每个 rune 占 4 字节，
	// 一个几 MB 的请求体会瞬时分配 4 倍内存，而调用方只要前 n 个字符，
	// 高并发下这部分临时垃圾足以把进程推到 OOM。
	// 改为顺序扫描到第 n 个 rune 的起始字节位置，零额外分配。
	count := 0
	for i := range s {
		if count == n {
			return s[:i], true
		}
		count++
	}
	return s, false
}

// handleRealtimeAPI GET /api/realtime?after=<id> 返回记录列表；DELETE 清空
func handleRealtimeAPI(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		entries := realtimeSnapshot(after)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"entries": entries,
			"enabled": cfg.RealtimeLog.Enable,
			"total":   len(entries),
		})
	case http.MethodDelete:
		realtimeClearAll()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "message": "已清空实时请求记录"})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleRealtimeEvents GET /api/realtime/events?after=<id> SSE 实时推送新条目
func handleRealtimeEvents(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// 先补发 after 之后的现有条目（页面刷新/重连不丢数据）
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	for _, e := range realtimeSnapshot(after) {
		if b, err := json.Marshal(e); err == nil {
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
	}
	flusher.Flush()

	ch := make(chan *realtimeEntry, 64)
	realtimeSubscribe(ch)
	defer realtimeUnsubscribe(ch)

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			b, err := json.Marshal(e)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

// ==================== 本地配置管理网页 ====================

//go:embed web/config.html
var webConfigPageHTML string

// faviconSVG 配置管理页面图标（透明底，与 config.html 内嵌 data URI 同款）
const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><text x="32" y="46" font-size="40" text-anchor="middle">🐭</text></svg>`

// handleFavicon 返回配置管理页面图标，避免浏览器请求 /favicon.ico 返回 404 并刷日志
func handleFavicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write([]byte(faviconSVG))
}

// handleConfigPage 返回可视化配置管理页面
func handleConfigPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(webConfigPageHTML))
}

// handleConfigAPI 处理配置的获取与保存
func handleConfigAPI(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		apiGetConfig(w, r)
	case http.MethodPost:
		apiSaveConfig(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// requireConfigAuth 校验配置管理接口的访问权限。
// 未启用密码（WebConfigPassword 为空）时直接放行；
// 启用后要求请求头 X-Config-Token 携带有效的服务端会话令牌
// （SSE 等无法自定义请求头的场景可改用 ?token= 查询参数）。
// 令牌由登录接口签发、存于服务端内存 —— 服务端重启后全部会话失效，
// 已登录用户必须重新登录，杜绝"重启后仍可免登录修改"的漏洞。
func requireConfigAuth(w http.ResponseWriter, r *http.Request) bool {
	if cfg.WebConfigPassword == "" {
		return true
	}
	if validConfigSession(r.Header.Get("X-Config-Token")) {
		return true
	}
	// SSE（EventSource）无法自定义请求头 → 支持查询参数传递令牌
	if validConfigSession(r.URL.Query().Get("token")) {
		return true
	}
	http.Error(w, "未授权：会话已失效，请重新解锁", http.StatusUnauthorized)
	return false
}

// requireProxyAuth 校验客户端请求携带的代理请求 API 密钥（入站鉴权）。
// 未启用（总开关关闭或无任何有效密钥）时直接放行；启用后要求请求头携带任一启用密钥，兼容多种客户端格式：
//
//	Authorization: Bearer <key>  （OpenAI 标准格式）
//	Authorization: <key>         （裸密钥，无 Bearer 前缀）
//	x-api-key: <key>             （Anthropic 客户端格式）
//	api-key: <key>               （Azure OpenAI 格式）
//
// 校验通过返回 (匹配的密钥名称, true)（名称用于日志/实时记录区分请求来源）；
// 失败返回 ("", false) 并写 401 JSON 错误（按端点风格区分 OpenAI / Anthropic / Ollama），
// 同时终端打印拒绝日志。OPTIONS 预检请求直接放行（浏览器 CORS 预检不携带凭证）。
// 密钥比对用常量时间比较（subtle.ConstantTimeCompare），避免时序侧信道。
func requireProxyAuth(w http.ResponseWriter, r *http.Request) (string, bool) {
	// OPTIONS 预检请求放行（浏览器 CORS 预检不携带凭证）
	if r.Method == http.MethodOptions {
		return "", true
	}
	if !cfg.ProxyAPIKeyEnabled {
		return "", true
	}
	// 收集启用且已设置密钥的条目（总开关开启但无有效密钥时放行，避免把自己锁在外面）
	type keyCandidate struct{ name, key string }
	var candidates []keyCandidate
	for _, e := range cfg.ProxyAPIKeys {
		if e.Enable && e.Key != "" {
			name := e.Name
			if name == "" {
				name = defaultProxyKeyName
			}
			candidates = append(candidates, keyCandidate{name: name, key: e.Key})
		}
	}
	if len(candidates) == 0 {
		return "", true
	}
	for _, h := range []string{"Authorization", "x-api-key", "api-key"} {
		raw := strings.TrimSpace(r.Header.Get(h))
		if raw == "" {
			continue
		}
		// 候选值：原样（覆盖密钥本身以 "Bearer " 开头的极端情况）+ 剥离 "Bearer " 前缀（大小写不敏感）
		values := []string{raw}
		if len(raw) >= 7 && strings.EqualFold(raw[:7], "Bearer ") {
			values = append(values, strings.TrimSpace(raw[7:]))
		}
		for _, cand := range candidates {
			expected := []byte(cand.key)
			for _, v := range values {
				if subtle.ConstantTimeCompare([]byte(v), expected) == 1 {
					return cand.name, true
				}
			}
		}
	}
	fmt.Printf("🔑 代理密钥校验失败: %s %s | 客户端: %s\n", r.Method, r.URL.Path, clientIP(r))
	writeProxyAuthError(w, r)
	return "", false
}

// writeProxyAuthError 返回代理密钥鉴权失败的 401 响应（按端点风格选择错误格式，
// 便于各类客户端正确解析并显示错误信息）：
//
//	/v1/messages* → Anthropic 错误格式
//	/v1/*         → OpenAI 错误格式
//	其他（Ollama）  → Ollama 错误格式 {"error": "..."}
func writeProxyAuthError(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	msg := "Incorrect API key provided（代理请求密钥错误：请检查客户端配置的 API 密钥与服务端「代理请求 API 密钥」是否一致）"
	if strings.HasPrefix(r.URL.Path, "/v1/messages") {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"type": "error",
			"error": map[string]string{
				"type":    "authentication_error",
				"message": msg,
			},
		})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/v1/") {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]interface{}{
				"message": msg,
				"type":    "invalid_request_error",
				"param":   nil,
				"code":    "invalid_api_key",
			},
		})
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// configSessions 存储已签发的配置管理会话令牌（token → 过期时间）。
// 仅存内存：服务端重启即全部失效，已登录用户必须重新登录。
var (
	configSessions   = make(map[string]time.Time)
	configSessionsMu sync.Mutex
)

// configSessionTTL 会话有效期（24 小时）
const configSessionTTL = 24 * time.Hour

// newConfigSession 生成并登记一个随机会话令牌
func newConfigSession() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)

	configSessionsMu.Lock()
	defer configSessionsMu.Unlock()
	// 顺带清理过期令牌，防止 map 无限膨胀
	now := time.Now()
	for t, exp := range configSessions {
		if now.After(exp) {
			delete(configSessions, t)
		}
	}
	configSessions[token] = now.Add(configSessionTTL)
	return token, nil
}

// validConfigSession 校验令牌是否有效（存在且未过期）
func validConfigSession(token string) bool {
	if token == "" {
		return false
	}
	configSessionsMu.Lock()
	defer configSessionsMu.Unlock()
	expire, ok := configSessions[token]
	if !ok {
		return false
	}
	if time.Now().After(expire) {
		delete(configSessions, token)
		return false
	}
	return true
}

// removeConfigSession 使指定令牌立即失效（退出登录 / 密码变更后）
func removeConfigSession(token string) {
	configSessionsMu.Lock()
	delete(configSessions, token)
	configSessionsMu.Unlock()
}

// clearAllConfigSessions 清除所有会话（修改访问密码后强制全部重新登录）
func clearAllConfigSessions() {
	configSessionsMu.Lock()
	configSessions = make(map[string]time.Time)
	configSessionsMu.Unlock()
}

// apiConfigAuthStatus 返回是否启用了访问密码（公开接口，供登录页判断）
func apiConfigAuthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"required": cfg.WebConfigPassword != "",
	})
}

// apiConfigLogin 验证访问密码并签发会话令牌（公开接口）
func apiConfigLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Password string `json:"password"`
	}
	_ = json.Unmarshal(body, &req)

	if cfg.WebConfigPassword == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "message": "未启用密码保护"})
		return
	}
	if req.Password != cfg.WebConfigPassword {
		http.Error(w, "访问密码错误", http.StatusUnauthorized)
		return
	}
	token, err := newConfigSession()
	if err != nil {
		http.Error(w, "会话创建失败", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":    true,
		"token": token,
	})
}

// apiConfigLogout 使当前会话令牌立即失效（退出登录）
func apiConfigLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	removeConfigSession(r.Header.Get("X-Config-Token"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

// apiRevealProxyKeys 返回全部已保存的代理请求密钥明文，供配置页「复制」按钮按需获取。
// GET /api/config 脱敏不返回明文，密钥只在用户主动点击复制时通过本接口拉取一次。
// 必须通过配置页会话鉴权（启用访问密码时），响应禁止缓存。
// 无任何已设置密钥时返回 ok=false（业务状态，非服务器错误）。
func apiRevealProxyKeys(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	type keyView struct {
		Name   string `json:"Name"`
		Key    string `json:"Key"`
		KeyRef string `json:"KeyRef,omitempty"`
	}
	keys := make([]keyView, 0, len(cfg.ProxyAPIKeys))
	for _, e := range cfg.ProxyAPIKeys {
		if e.Key == "" {
			continue // 未设置密钥的条目无可复制内容
		}
		keys = append(keys, keyView{Name: e.Name, Key: e.Key, KeyRef: e.KeyRef})
	}
	if len(keys) == 0 {
		json.NewEncoder(w).Encode(map[string]interface{}{"ok": false, "message": "代理请求密钥未设置"})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "keys": keys})
}

// apiDownloadCA 下载用于客户端信任的 CA 证书（PEM）。
// 自动模式返回 certs/ca.crt；自定义模式返回配置的 CAFile；无可用 CA 时返回 404。
func apiDownloadCA(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := normalizeServerTLS(cfg.ServerTLS)
	caFile := st.CAFile
	if st.CertMode == certModeAuto {
		_, _, caFile = autoCertPaths(st.CertDir)
	}
	if caFile == "" {
		http.Error(w, "未配置 CA 证书", http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(caFile)
	if err != nil {
		http.Error(w, "CA 证书不可读: "+err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="remote-convert-ollama-ca.crt"`)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead {
		w.Write(data)
	}
}

// proxyKeyView 代理密钥的前端视图（脱敏：不含密钥内容，仅含引用 KeyRef）
type proxyKeyView struct {
	Name   string `json:"Name"`             // 密钥名称
	Enable bool   `json:"Enable"`           // 是否启用
	KeySet bool   `json:"KeySet"`           // 是否已设置密钥
	KeyRef string `json:"KeyRef,omitempty"` // 密钥引用（加密值 SHA-256 前 16 位）：前端「留空保持」回传匹配
}

// apiGetConfig 返回当前配置（OPENAI_KEY / WebConfigPassword / 代理密钥明文 脱敏，绝不返回明文）
func apiGetConfig(w http.ResponseWriter, r *http.Request) {
	cfgCopy := cfg
	keySet := cfgCopy.OpenAIKey != ""
	cfgCopy.OpenAIKey = ""
	pwSet := cfgCopy.WebConfigPassword != ""
	cfgCopy.WebConfigPassword = ""
	// 代理密钥列表脱敏：明文不外发，仅返回名称/开关/是否已设置/引用值
	proxyKeys := make([]proxyKeyView, 0, len(cfg.ProxyAPIKeys))
	for _, e := range cfg.ProxyAPIKeys {
		proxyKeys = append(proxyKeys, proxyKeyView{Name: e.Name, Enable: e.Enable, KeySet: e.Key != "", KeyRef: e.KeyRef})
	}
	cfgCopy.ProxyAPIKeys = nil
	cfgCopy.ProxyAPIKey = ""
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(struct {
		Config
		OpenAIKeySet         bool           `json:"OPENAI_KEY_SET"`
		WebConfigPasswordSet bool           `json:"WEB_CONFIG_PASSWORD_SET"`
		ProxyAPIKeys         []proxyKeyView `json:"ProxyAPIKeys"`
		TLS_CA               tlsCAInfo      `json:"TLS_CA"`
	}{Config: cfgCopy, OpenAIKeySet: keySet, WebConfigPasswordSet: pwSet, ProxyAPIKeys: proxyKeys, TLS_CA: buildTLSInfo(cfgCopy.ServerTLS, cfgCopy.IP)})
}

// apiSaveConfig 保存配置到 config.json 并同步更新运行内存
func apiSaveConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "读取请求失败", http.StatusBadRequest)
		return
	}

	var newCfg Config
	if err := json.Unmarshal(body, &newCfg); err != nil {
		http.Error(w, "配置格式解析失败: "+err.Error(), http.StatusBadRequest)
		return
	}

	// 处理 OPENAI_KEY：空=保持不变；已加密=验证后原样保存；明文=自动加密保存
	plainKey := cfg.OpenAIKey // 默认沿用当前内存明文
	switch {
	case newCfg.OpenAIKey == "":
		if storedOpenAIKey == "" {
			http.Error(w, "OPENAI_KEY 不能为空，请填写密钥", http.StatusBadRequest)
			return
		}
		newCfg.OpenAIKey = storedOpenAIKey
	case strings.HasPrefix(newCfg.OpenAIKey, encryptedKeyPrefix):
		pk, err := decryptOpenAIKey(newCfg.OpenAIKey)
		if err != nil {
			http.Error(w, "OPENAI_KEY 校验失败: "+err.Error(), http.StatusBadRequest)
			return
		}
		plainKey = pk
		// 保持用户提供的加密值原样保存
	default:
		pk, persisted, err := normalizeOpenAIKey(newCfg.OpenAIKey)
		if err != nil {
			http.Error(w, "OPENAI_KEY 校验失败: "+err.Error(), http.StatusBadRequest)
			return
		}
		plainKey = pk
		newCfg.OpenAIKey = persisted
	}

	// 校验与规范化
	if strings.TrimSpace(newCfg.OpenAIBase) == "" {
		http.Error(w, "OPENAI_BASE 不能为空", http.StatusBadRequest)
		return
	}
	newCfg.OpenAIBase = strings.TrimSpace(newCfg.OpenAIBase)
	newCfg.IP = strings.TrimSpace(newCfg.IP)
	newCfg.PORT = strings.TrimSpace(newCfg.PORT)
	newCfg.StreamMode = normalizeStreamMode(newCfg.StreamMode)
	// 全局默认上下文/输出上限：<=0 回退内置默认值（上下文必须有值，不支持"不限制"）
	normalizeDefaultModelLimits(&newCfg)

	// 规范化替换规则模式：mode 枚举 + 兼容旧 force/replaceWhole 字段
	var rawCfg map[string]interface{}
	_ = json.Unmarshal(body, &rawCfg)
	migrateRequestPromptReplace(&newCfg, rawCfg)
	// 旧页面（未携带 ChatPreset 字段）保存时保持当前运行值，避免预设配置被静默清空
	if _, hasChatPreset := rawCfg["ChatPreset"]; !hasChatPreset {
		newCfg.ChatPreset = cfg.ChatPreset
	}
	// 规范化聊天预设（角色/位置枚举回退、重名去重、数量上限）
	newCfg.ChatPreset = normalizeChatPreset(newCfg.ChatPreset)
	// 旧页面（未携带 WorldBook 字段）保存时保持当前运行值，避免世界书配置被静默清空
	if _, hasWorldBook := rawCfg["WorldBook"]; !hasWorldBook {
		newCfg.WorldBook = cfg.WorldBook
	}
	// 规范化世界书（关键词清理、角色/位置枚举回退、重名去重、数量上限）
	newCfg.WorldBook = normalizeWorldBook(newCfg.WorldBook)

	// 思考标签消毒：旧版配置页未携带 ThinkTag 字段时保持当前运行值（防误关防护）
	// 请求侧/响应侧/角色同理：缺失即沿用当前运行值，避免老页面保存后子开关被静默清零
	if rawDlp, ok := rawCfg["DoomLoopProtection"].(map[string]interface{}); ok {
		if _, hasThinkTag := rawDlp["ThinkTag"]; !hasThinkTag {
			newCfg.DoomLoopProtection.ThinkTag = cfg.DoomLoopProtection.ThinkTag
		}
		if _, has := rawDlp["ThinkTagRequest"]; !has {
			newCfg.DoomLoopProtection.ThinkTagRequest = cfg.DoomLoopProtection.ThinkTagRequest
		}
		if _, has := rawDlp["ThinkTagResponse"]; !has {
			newCfg.DoomLoopProtection.ThinkTagResponse = cfg.DoomLoopProtection.ThinkTagResponse
		}
		if _, has := rawDlp["ThinkTagRoleAssistant"]; !has {
			newCfg.DoomLoopProtection.ThinkTagRoleAssistant = cfg.DoomLoopProtection.ThinkTagRoleAssistant
		}
		if _, has := rawDlp["ThinkTagRoleUser"]; !has {
			newCfg.DoomLoopProtection.ThinkTagRoleUser = cfg.DoomLoopProtection.ThinkTagRoleUser
		}
		if _, has := rawDlp["ThinkTagRoleSystem"]; !has {
			newCfg.DoomLoopProtection.ThinkTagRoleSystem = cfg.DoomLoopProtection.ThinkTagRoleSystem
		}
		if _, has := rawDlp["ThinkTagRoleTool"]; !has {
			newCfg.DoomLoopProtection.ThinkTagRoleTool = cfg.DoomLoopProtection.ThinkTagRoleTool
		}
	}

	// 规范化图片质量配置（枚举 + 百分比范围）
	vq := normalizeVisionQuality(ptrOrZero(newCfg.VisionImageQuality))
	newCfg.VisionImageQuality = &vq
	// 规范化视觉代理图片内存缓存大小（负数视为 0=禁用）
	if newCfg.VisionProxyMemCacheSize < 0 {
		newCfg.VisionProxyMemCacheSize = 0
	}
	// 规范化实时请求查看配置（条数/截断长度上下界）
	newCfg.RealtimeLog = normalizeRealtimeLog(newCfg.RealtimeLog)
	// 规范化过载保护配置（并发数/排队超时/请求体上限）
	newCfg.ProxyLimit = normalizeProxyLimit(newCfg.ProxyLimit)
	// 规范化入站服务器超时（修改需重启生效）
	newCfg.ServerTimeout = normalizeServerTimeout(newCfg.ServerTimeout)
	// 入站加密：先校验「启用就必须填端口」，避免 normalize 静默把开关关掉让用户困惑
	if newCfg.ServerTLS.Enable {
		if newCfg.ServerTLS.HTTPSPortEnable && sanitizePort(newCfg.ServerTLS.HTTPSPort) == "" {
			http.Error(w, "已启用 HTTPS 端口但未填写端口号（HTTPS 端口为必填，且不能与 PORT / 混合端口相同）", http.StatusBadRequest)
			return
		}
		if newCfg.ServerTLS.MixedPortEnable && sanitizePort(newCfg.ServerTLS.MixedPort) == "" {
			http.Error(w, "已启用混合端口但未填写端口号（混合端口为必填，且不能与 PORT / HTTPS 端口相同）", http.StatusBadRequest)
			return
		}
	}
	// 旧页面保存时可能仍带 ListenMode（新页面已不再提交）→ 先按旧模式迁移，再规范化
	if newCfg.ServerTLS.LegacyListenMode != "" {
		rawTLS := map[string]interface{}{"ListenMode": newCfg.ServerTLS.LegacyListenMode}
		migrateServerTLSPorts(&newCfg.ServerTLS, rawTLS, newCfg.PORT)
	}
	// 规范化入站 HTTPS 加密配置；启用时立即校验/生成证书，避免保存后重启才发现问题
	newCfg.ServerTLS = normalizeServerTLS(newCfg.ServerTLS)
	if newCfg.ServerTLS.Enable {
		// 三个端口必须互不相同（HTTP 端口 = PORT，HTTPS / 混合端口各自独立）
		ports := map[string]string{}
		addPort := func(role, port string) error {
			n, perr := strconv.Atoi(port)
			if perr != nil || n < 1 || n > 65535 {
				return fmt.Errorf("%s 端口号无效：%q（应为 1-65535 的数字）", role, port)
			}
			if prev, dup := ports[port]; dup {
				return fmt.Errorf("%s 端口与 %s 端口重复（都是 %s），三个端口必须互不相同", role, prev, port)
			}
			ports[port] = role
			return nil
		}
		if err := addPort("HTTP", newCfg.PORT); err != nil {
			http.Error(w, "监听端口配置有误: "+err.Error(), http.StatusBadRequest)
			return
		}
		if newCfg.ServerTLS.HTTPSPortEnable {
			if err := addPort("HTTPS", newCfg.ServerTLS.HTTPSPort); err != nil {
				http.Error(w, "HTTPS 端口配置有误: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		if newCfg.ServerTLS.MixedPortEnable {
			if err := addPort("混合", newCfg.ServerTLS.MixedPort); err != nil {
				http.Error(w, "混合端口配置有误: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
		// 只有存在加密端口时才需要校验证书
		needTLS := false
		for _, p := range effectiveInboundPorts(newCfg.ServerTLS, newCfg.PORT) {
			if p.needsTLS() {
				needTLS = true
				break
			}
		}
		if needTLS {
			if _, err := buildInboundTLSConfig(newCfg.ServerTLS, newCfg.IP); err != nil {
				http.Error(w, "HTTPS 加密配置有误: "+err.Error(), http.StatusBadRequest)
				return
			}
		}
	}
	// 规范化模型详细设置里的图片质量配置、绑定的聊天预设名与绑定的世界书列表
	for m, s := range newCfg.ModelDetailedSettings {
		if s.VisionImageQuality != nil {
			svq := normalizeVisionQuality(*s.VisionImageQuality)
			s.VisionImageQuality = &svq
		}
		s.ChatPreset = strings.TrimSpace(s.ChatPreset)
		s.WorldBooks = normalizeBoundWorldBooks(s.WorldBooks)
		newCfg.ModelDetailedSettings[m] = s
	}

	// 处理 WebConfigPassword：空=保持原加密值；明文=自动加密保存；已加密=校验后保存
	pwChanged := false
	if newCfg.WebConfigPassword != "" {
		plainPw, persistedPw, err := normalizeWebConfigPassword(strings.TrimSpace(newCfg.WebConfigPassword))
		if err != nil {
			http.Error(w, "访问密码处理失败: "+err.Error(), http.StatusBadRequest)
			return
		}
		if plainPw != cfg.WebConfigPassword {
			pwChanged = true // 密码确实变更
		}
		cfg.WebConfigPassword = plainPw // 内存明文，供登录比对
		storedWebConfigPassword = persistedPw
		newCfg.WebConfigPassword = persistedPw
	} else {
		newCfg.WebConfigPassword = storedWebConfigPassword
	}

	// 处理 ProxyAPIKeys：逐条处理密钥——
	//   明文=自动加密保存；已加密值=校验后原样保存；
	//   留空 + KeyRef=按引用匹配原加密值保持（前端不接触加密值）；留空无引用=视为未设置
	newPlainKeys := make([]ProxyAPIKeyEntry, 0, len(newCfg.ProxyAPIKeys))
	newStoredKeys := make([]ProxyAPIKeyEntry, 0, len(newCfg.ProxyAPIKeys))
	for i := range newCfg.ProxyAPIKeys {
		e := newCfg.ProxyAPIKeys[i]
		name := strings.TrimSpace(e.Name)
		if name == "" {
			name = defaultProxyKeyName
		}
		plain, encrypted := "", ""
		key := strings.TrimSpace(e.Key)
		ref := strings.TrimSpace(e.KeyRef)
		switch {
		case key != "" && strings.HasPrefix(key, encryptedKeyPrefix):
			// 已加密值：校验后原样保存
			pk, err := decryptOpenAIKey(key)
			if err != nil {
				http.Error(w, fmt.Sprintf("ProxyAPIKeys[%d] (%s) 校验失败: %v", i, name, err), http.StatusBadRequest)
				return
			}
			plain, encrypted = pk, key
		case key != "":
			// 明文：自动加密保存
			pk, persisted, err := normalizeProxyAPIKey(key)
			if err != nil {
				http.Error(w, fmt.Sprintf("ProxyAPIKeys[%d] (%s) 校验失败: %v", i, name, err), http.StatusBadRequest)
				return
			}
			plain, encrypted = pk, persisted
		case ref != "":
			// 留空保持：按 KeyRef 匹配当前密钥（运行时明文 + 持久化加密值）
			for j, old := range cfg.ProxyAPIKeys {
				if old.Key == "" || j >= len(storedProxyAPIKeys) || storedProxyAPIKeys[j].Key == "" {
					continue
				}
				if proxyKeyRef(storedProxyAPIKeys[j].Key) == ref {
					plain, encrypted = old.Key, storedProxyAPIKeys[j].Key
					break
				}
			}
		}
		plainEntry := ProxyAPIKeyEntry{Name: name, Key: plain, Enable: e.Enable}
		if encrypted != "" {
			plainEntry.KeyRef = proxyKeyRef(encrypted)
		}
		newPlainKeys = append(newPlainKeys, plainEntry)
		newStoredKeys = append(newStoredKeys, ProxyAPIKeyEntry{Name: name, Key: encrypted, Enable: e.Enable})
	}
	newCfg.ProxyAPIKeys = newStoredKeys
	newCfg.ProxyAPIKey = "" // 旧版单密钥字段已迁移到列表，不再写盘

	if err := saveConfig(newCfg); err != nil {
		http.Error(w, "写入 config.json 失败: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// 更新运行内存（map 整体替换引用，避免并发读写同一 map）
	storedOpenAIKey = newCfg.OpenAIKey
	storedProxyAPIKeys = newStoredKeys
	applyConfigToRuntime(newCfg)
	cfg.OpenAIKey = plainKey
	cfg.ProxyAPIKey = ""
	cfg.ProxyAPIKeys = newPlainKeys
	// 模型详细信息可能变化 → 使缓存失效，下次请求重新获取
	invalidateModelMetaCache()

	// 访问密码已变更 → 清除所有已签发会话，强制所有用户重新登录
	if pwChanged {
		clearAllConfigSessions()
	}

	// 总开关已启用但无有效密钥时提示（否则入站鉴权不会生效）
	msg := "✅ 配置已保存。IP/PORT 修改需重启程序生效，其余配置立即生效。"
	if newCfg.ServerTLS.Enable {
		msg += " 🔐 入站加密 ServerTLS 需重启程序生效。"
	}
	if newCfg.ProxyAPIKeyEnabled {
		valid := 0
		for _, e := range newPlainKeys {
			if e.Enable && e.Key != "" {
				valid++
			}
		}
		if valid == 0 {
			msg += " ⚠️ 代理请求密钥总开关已启用但无有效密钥（未设置或未启用），鉴权不会生效，请检查密钥列表。"
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]string{
		"ok":      "true",
		"message": msg,
	})
}

// applyConfigToRuntime 将新配置应用到运行时的全局 cfg（不含 OpenAIKey / WebConfigPassword / ProxyAPIKeys，
// 三者由调用方单独处理为明文，避免加密值覆盖内存明文）
func applyConfigToRuntime(newCfg Config) {
	cfg.IP = newCfg.IP
	cfg.PORT = newCfg.PORT
	cfg.Log_Limit = newCfg.Log_Limit
	cfg.Log_Responses = newCfg.Log_Responses
	cfg.Log_Headers = newCfg.Log_Headers
	cfg.Log_Body = newCfg.Log_Body
	cfg.OpenAIPrefix = newCfg.OpenAIPrefix
	cfg.OpenAISuffix = newCfg.OpenAISuffix
	cfg.StreamMode = newCfg.StreamMode
	cfg.Capabilities = newCfg.Capabilities
	// 全局默认上下文长度 / 最大输出 token（旧页面不提交这两个字段 → 保持当前值，避免被清零）
	if newCfg.DefaultContextLength > 0 {
		cfg.DefaultContextLength = newCfg.DefaultContextLength
	}
	if newCfg.DefaultMaxOutputTokens > 0 {
		cfg.DefaultMaxOutputTokens = newCfg.DefaultMaxOutputTokens
	}
	cfg.OpenAIBase = newCfg.OpenAIBase
	// ProxyAPIKeys 密钥列表由调用方单独处理为明文；这里只同步总开关（立即生效，无需重启）
	cfg.ProxyAPIKeyEnabled = newCfg.ProxyAPIKeyEnabled
	cfg.ModelAlias = newCfg.ModelAlias
	cfg.ModelDetailedSettings = newCfg.ModelDetailedSettings
	cfg.RequestPromptReplace = newCfg.RequestPromptReplace
	cfg.ChatPreset = normalizeChatPreset(newCfg.ChatPreset)
	cfg.WorldBook = normalizeWorldBook(newCfg.WorldBook)
	cfg.VisionProxyPrompt = newCfg.VisionProxyPrompt
	// 图片质量配置（指针类型，规范化后赋值）
	vq := normalizeVisionQuality(ptrOrZero(newCfg.VisionImageQuality))
	cfg.VisionImageQuality = &vq
	// 视觉代理图片内存缓存大小（0=禁用；容量变化时裁剪/扩容，无需重启）
	if newCfg.VisionProxyMemCacheSize < 0 {
		newCfg.VisionProxyMemCacheSize = 0
	}
	cfg.VisionProxyMemCacheSize = newCfg.VisionProxyMemCacheSize
	setVisionMemCacheCap(newCfg.VisionProxyMemCacheSize)
	// 直连路径 GIF 转换开关（立即生效）
	cfg.GifNormalize = newCfg.GifNormalize
	// 规范化插入位置并应用
	newCfg.ModelContextPrompt.Position = normalizeCtxPos(newCfg.ModelContextPrompt.Position)
	cfg.ModelContextPrompt = newCfg.ModelContextPrompt
	// 末日循环保护：规范化熔断阈值并应用
	cfg.DoomLoopProtection = normalizeDoomLoop(newCfg.DoomLoopProtection)
	// 应用连接池配置（重建共享 Transport，立即生效）
	cfg.ConnPool = normalizeConnPool(newCfg.ConnPool)
	applyConnPoolConfig(cfg.ConnPool)
	// 应用过载保护（并发闸门 + 请求体上限，立即生效）
	cfg.ProxyLimit = normalizeProxyLimit(newCfg.ProxyLimit)
	applyProxyLimitConfig(cfg.ProxyLimit)
	// 应用入站服务器超时（仅存配置，http.Server 字段不允许在 Serve 后修改，需重启生效）
	cfg.ServerTimeout = normalizeServerTimeout(newCfg.ServerTimeout)
	// 应用入站 HTTPS 加密配置（证书与监听器在启动时构建，修改需重启生效）
	cfg.ServerTLS = normalizeServerTLS(newCfg.ServerTLS)
	// 应用实时请求查看配置（记录条数/截断长度，立即生效）
	cfg.RealtimeLog = normalizeRealtimeLog(newCfg.RealtimeLog)
}

// apiTestConfig 测试上游 API 连通性并返回模型列表
func apiTestConfig(w http.ResponseWriter, r *http.Request) {
	if !requireConfigAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var req struct {
		OpenAIBase string `json:"OPENAI_BASE"`
		OpenAIKey  string `json:"OPENAI_KEY"`
	}
	_ = json.Unmarshal(body, &req)

	base := strings.TrimSpace(req.OpenAIBase)
	if base == "" {
		base = cfg.OpenAIBase
	}
	key := req.OpenAIKey
	if key == "" {
		key = cfg.OpenAIKey // 内存中为明文
	} else if strings.HasPrefix(key, encryptedKeyPrefix) {
		pk, err := decryptOpenAIKey(key)
		if err != nil {
			http.Error(w, "密钥解密失败: "+err.Error(), http.StatusBadRequest)
			return
		}
		key = pk
	}

	httpReq, err := http.NewRequest("GET", strings.TrimRight(base, "/")+"/models", nil)
	if err != nil {
		http.Error(w, "请求构造失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	httpReq.Header.Set("Authorization", "Bearer "+key)
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport(), Timeout: 15 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		http.Error(w, "连接失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		http.Error(w, fmt.Sprintf("上游返回错误 (%d): %s", resp.StatusCode, truncateStr(string(raw), 300)), http.StatusBadGateway)
		return
	}

	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(raw, &models)

	ids := make([]string, 0, len(models.Data))
	for _, m := range models.Data {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":     true,
		"models": ids,
	})
}

// truncateStr 截断过长的错误信息
func truncateStr(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "..."
}

// ==================== 末日循环保护：流式内容去重 ====================
// 上游（模型/中转网关）可能重复发送相同内容块或整个响应，导致客户端误判模型复读而
// 陷入「重试 → 再收到重复 → 再重试」的死循环。以下辅助函数在三条流式路径
// （Ollama / OpenAI / Anthropic）中统一使用：
//   - 相邻块去重：与上一块完全相同的 content 直接跳过（上游整块重复 bug）
//   - 全文尾部去重：新内容与已发送全文尾部重复时截断（上游整个响应重发 bug）
//   - 连续重复熔断：连续 MaxRepeat 次重复时强制收尾当前流（末日循环保护）

// dedupMinLen 全文尾部去重的最小内容长度阈值（低于此长度不参与尾部匹配，防误杀短文本）
const dedupMinLen = 20

// ==================== 末日循环保护：思考标签消毒 ====================
// ollama cloud 死循环根因防护（ollama/ollama#17617）：
// deepseek 系思考模型（尤其 ollama cloud）在长上下文退化时，会把字面 </thinking> 标签泄漏进
// text 正文通道；客户端把含裸 </thinking> 的 assistant 消息回放给上游后，上游 prompt 渲染器
// 会在裸 </thinking> 处截断该消息历史（deepseek3.go: SplitN(content, "</thinking>", 2) 丢弃
// 前半段）→ 模型失去上下文 → 复现同样垃圾输出 → 死循环（193 次相同 tool_call，烧 31M tokens）。
// 官方仅修复本地渲染路径（PR #18260），cloud 端至今未修，本网关在转发边界做消毒兜底：
//   - 响应侧：上游泄漏的裸标签在发给客户端前替换，防止脏历史进入客户端会话
//   - 请求侧：客户端历史里已污染的裸标签在转发上游前替换，防止上游渲染器截断历史
// 只替换"裸闭标签"（无配对开标签的 </thinking>）：这才是真正会让上游截断历史的形态。
// 裸 <thinking> 与配对完整的 <thinking>...</thinking> 一律原样保留（不影响上游渲染，无需处理）。

// 思考标签常量：原始标签与安全替代文本
// 注意：thinkTagSafeOpen 仅用于历史兼容/潜在扩展，当前消毒流程只产出 thinkTagSafeClose
// （裸开标签无害，见 sanitizeThinkTags 注释）
const (
	thinkTagOpen      = "<thinking>"
	thinkTagClose     = "</thinking>"
	thinkTagSafeOpen  = "[THINK-START]"
	thinkTagSafeClose = "[THINK-END]"
)

// thinkTagState 思考标签跨片段配对状态：
// 流式输出时配对的 <thinking>...</thinking> 可能被拆到多个 chunk（开标签在前块、
// 闭标签在后块），逐块独立统计会把配对标签误判成裸标签。本状态记录尚未配对的
// 开标签数，实现跨块精确配对。每个流式请求维护一个独立状态（一轮流结束即弃）。
type thinkTagState struct {
	openBalance int // 尚未配对的 <thinking> 数（跨块累积）
}

// sanitizeThinkTagsInc 增量思考标签消毒：
// 从左到右扫描片段，维护跨片段配对状态 st，只替换"裸"标签（无配对的）：
//
//	裸 </thinking>    → [THINK-END]
//
// 裸 <thinking> 一律原样保留（它不会导致上游截断历史，本身无害；
// 无差别替换会让包含该字面文本的正常对话反复误报）。
// 配对完整的 <thinking>...</thinking> 同样原样保留（配对标签不触发上游截断）。
// 返回 (处理后的片段, 是否发生了替换)。
func sanitizeThinkTagsInc(st *thinkTagState, s string) (string, bool) {
	if strings.Index(s, thinkTagOpen) < 0 && strings.Index(s, thinkTagClose) < 0 {
		return s, false
	}
	var sb strings.Builder
	modified := false
	rest := s
	for len(rest) > 0 {
		oi := strings.Index(rest, thinkTagOpen)
		ci := strings.Index(rest, thinkTagClose)
		if oi < 0 && ci < 0 {
			sb.WriteString(rest)
			break
		}
		if oi >= 0 && (ci < 0 || oi < ci) {
			// 开标签先到：原样保留，登记待配对
			sb.WriteString(rest[:oi])
			sb.WriteString(rest[oi : oi+len(thinkTagOpen)])
			st.openBalance++
			rest = rest[oi+len(thinkTagOpen):]
		} else {
			// 闭标签先到
			sb.WriteString(rest[:ci])
			if st.openBalance > 0 {
				// 有未配对的开标签：配对，原样保留
				st.openBalance--
				sb.WriteString(rest[ci : ci+len(thinkTagClose)])
			} else {
				// 裸闭标签（泄漏特征）：替换为安全文本
				sb.WriteString(thinkTagSafeClose)
				modified = true
			}
			rest = rest[ci+len(thinkTagClose):]
		}
	}
	return sb.String(), modified
}

// sanitizeThinkTags 非流式思考标签消毒（一次性处理完整文本）：
// 与流式路径 sanitizeThinkTagsInc 保持完全一致——**只替换裸闭标签**。
//
// 为什么不再处理裸开标签（早期版本会用 LastIndex 反向替换）：
//   - 上游渲染器只在裸 </thinking> 处截断历史（deepseek3.go 的 SplitN(content,"</thinking>",2)），
//     裸 <thinking> 只是普通文本，不会造成上下文丢失，本身无害
//   - 但正常对话中出现单独 <thinking> 字面量的场景极为常见
//     （如技术文档、功能说明、读取源码时工具返回的内容），无差别替换会让实时记录每轮都亮
//     「请求侧思考标签消毒」徽章，掩盖真正的异常信号
//   - 流式路径本来就不处理裸开标签，两侧保持一致才能避免"流式漏进去 → 请求侧反复命中"的循环
//
// 返回 (处理后的文本, 是否发生了替换)。
func sanitizeThinkTags(s string) (string, bool) {
	return sanitizeThinkTagsInc(&thinkTagState{}, s)
}

// sanitizeContentField 对消息的 content/system 字段做思考标签消毒：
// string 直接处理；数组块（OpenAI/Anthropic 多模态格式）遍历 text 块处理。
// 返回是否发生了修改。
func sanitizeContentField(msg map[string]interface{}, field string) bool {
	modified := false
	switch c := msg[field].(type) {
	case string:
		if s, ok := sanitizeThinkTags(c); ok {
			msg[field] = s
			modified = true
		}
	case []interface{}:
		for _, block := range c {
			bm, ok := block.(map[string]interface{})
			if !ok {
				continue
			}
			if t, _ := bm["type"].(string); t == "text" {
				if text, ok := bm["text"].(string); ok {
					if s, ok := sanitizeThinkTags(text); ok {
						bm["text"] = s
						modified = true
					}
				}
			}
		}
	}
	return modified
}

// sanitizeMessagesThinkTags 对请求体做思考标签消毒（请求侧防护）：
// 按 roles 指定的角色遍历 messages 数组（OpenAI/Ollama/Anthropic 三种格式通用），
// 以及（roles.System 开启时的）Anthropic 顶层 system 字段，
// 把客户端历史里已污染的裸标签替换为安全文本，防止上游 prompt 渲染器截断
// assistant 历史导致死循环。返回 (处理后的请求体, 是否发生了替换)。
//
// 为什么要按角色过滤：死循环的真正污染源是 assistant 历史被回放后遭上游截断；
// tool（工具输出）/user/system 里的裸标签多属内容的一部分（如读取源码时工具返回的文本），
// 无差别处理会让实时记录每轮都亮「请求侧思考标签消毒」徽章，掩盖真正的异常信号。
func sanitizeMessagesThinkTags(body []byte, roles thinkTagRoles) ([]byte, bool) {
	// [高并发内存安全] 预检门禁：请求体里根本没有裸思考标签时直接返回，
	// 不做整体反序列化。带图片的请求体极大，每省一次 map 物化就省一整份 base64 副本。
	if !bytes.Contains(body, []byte(thinkTagOpen)) && !bytes.Contains(body, []byte(thinkTagClose)) {
		return body, false
	}
	var req map[string]interface{}
	if json.Unmarshal(body, &req) != nil {
		return body, false
	}
	modified := false
	if msgs, ok := req["messages"].([]interface{}); ok {
		for _, rawMsg := range msgs {
			msg, ok := rawMsg.(map[string]interface{})
			if !ok {
				continue
			}
			role, _ := msg["role"].(string)
			if !roles.allows(role) {
				continue
			}
			if sanitizeContentField(msg, "content") {
				modified = true
			}
		}
	}
	// Anthropic 顶层 system 字段（string 或数组块）——属于 system 角色
	if roles.System && sanitizeContentField(req, "system") {
		modified = true
	}
	if !modified {
		return body, false
	}
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Printf("🛡️ 思考标签消毒: 请求历史(角色 %s)含裸思考标签，已替换为安全文本 ([THINK-START]/[THINK-END])\n", roles.describe())
	return newBody, true
}

// describe 生成角色列表文案，用于日志（如 "assistant,tool"）。
func (t thinkTagRoles) describe() string {
	parts := make([]string, 0, 4)
	if t.Assistant {
		parts = append(parts, "assistant")
	}
	if t.User {
		parts = append(parts, "user")
	}
	if t.System {
		parts = append(parts, "system")
	}
	if t.Tool {
		parts = append(parts, "tool")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ",")
}

// dedupStreamContent 对单个流式内容块做去重处理。
// 两种模式（由 cfg.DoomLoopProtection.Dedup 控制）：
//   - Dedup=true（去重模式）：跳过与上一块完全相同的块、截断与已发送全文尾部重复的片段，
//     内容会被过滤，客户端只收到不重复的增量
//   - Dedup=false（纯检测模式）：内容原样转发，完全不干扰输出；
//     仅统计连续重复次数，达到 MaxRepeat 阈值时触发熔断（tripped=true）+ 跨请求警告
//
// 参数：
//   - content: 上游新到的内容块
//   - full: 已发送全文累积器（含本块之前的全部内容）
//   - last: 上一块已发送的内容（相邻块去重用）
//   - dupCount: 连续重复计数（相邻块相同时 +1，否则清零）
//
// 返回值：
//   - out: 应转发的内容（空字符串 = 应跳过本块）
//   - tripped: 是否触发了连续重复熔断（调用方应立即强制收尾）
//   - reason: 触发原因（供实时记录标记）："adjacent"=相邻块去重 / "tail"=全文尾部去重 / "trip"=连续重复熔断 / ""=未触发
func dedupStreamContent(content string, full *strings.Builder, last *string, dupCount *int) (out string, tripped bool, reason string) {
	if content == "" {
		return "", false, ""
	}
	// ① 相邻块检测：与上一块完全相同 → 重复计数（两种模式都检测）
	if content == *last {
		*dupCount++
		if *dupCount >= cfg.DoomLoopProtection.MaxRepeat {
			fmt.Printf("🚨 末日循环保护: 连续重复 %d 次, 强制收尾!\n", *dupCount)
			return "", true, "trip"
		}
		if cfg.DoomLoopProtection.Dedup {
			// 去重模式：跳过重复块
			fmt.Printf("⚠️ 末日循环保护: 跳过重复块 [%s]\n", truncateStr(content, 40))
			return "", false, "adjacent"
		}
		// 纯检测模式：不跳过，原样转发（last 不更新，继续累计重复计数）
		return content, false, ""
	}
	*dupCount = 0
	// ② 全文尾部去重：仅去重模式生效（纯检测模式不截断内容）
	if cfg.DoomLoopProtection.Dedup && full.Len() >= dedupMinLen && len(content) >= dedupMinLen {
		fullStr := full.String()
		if strings.HasSuffix(fullStr, content) {
			fmt.Printf("⚠️ 末日循环保护: 检测到全文重复, 截断 [%s]\n", truncateStr(content, 40))
			return "", false, "tail"
		}
	}
	// ③ 正常内容：更新上一块并返回
	*last = content
	return content, false, ""
}

// ==================== 末日循环保护：非流式重复检测 ====================
// 非流式响应无法中途熔断，检测两种重复形态：
//   ① 响应内部重复：content 后半段与前半段相同，或由重复单元构成（如 "ABCABCABC"）
//   ② 跨请求复读：请求签名（最后一条 user 消息）与回复都与上一轮相同（Agent 死循环特征）
// 处理：纯检测模式原样透传 + 标记跨请求警告；去重模式额外截断为前半段

// 跨请求复读记录：key → 上一轮 (请求签名摘要, 回复摘要)
//
// [内存安全 + 精确判断] 早期实现把「完整请求签名 + 完整回复全文」存进 map，
// key 是 IP+UA指纹|模型 —— 每多一个客户端/模型就永久多占一份全文，
// 长回复叠加高并发后会持续吃掉内存，是进程被 OOM 静默杀掉的元凶之一。
//
// 但单纯把全文「截断到 8192 字符」又会引入判定偏差：
// 两次回复只要「前 8192 字符相同、后面不同」就会被误判为复读
// （开启 Dedup 时甚至会真的把正常内容截断成一半，属于误伤）。
//
// 因此改为只存 SHA-256 摘要（各 32 字节）：
//
//	① 判断精度 100%：摘要比对等价于全文比对，不存在截断导致的误报
//	② 内存量级：256 条 × 64 字节 ≈ 16KB，与回复长短完全无关
//	③ 天然免疫超长回复，不需要任何长度上限
//
// 仍保留条数上限与有效期，保证 map 与内存总量有确定上界。
// 两个上限均由配置项控制（DoomLoopProtection.RepeatMaxEntries / RepeatTTLMin），
// 默认值与上下界见 defaultRepeatMaxEntries / maxRepeatMaxEntries 等常量。
var lastReplies = struct {
	sync.Mutex
	m map[string]lastReplyEntry
}{m: make(map[string]lastReplyEntry)}

type lastReplyEntry struct {
	reqSigHash [32]byte // 上一轮请求签名（最后一条 user 消息）的 SHA-256
	replyHash  [32]byte // 上一轮回复全文的 SHA-256
	at         time.Time
}

// replyDigest 计算用于复读比对的摘要。
// 用 SHA-256 代替全文：既与「全文精确比对」完全等价（不含任何截断偏差），
// 又把每条记录的内存占用从「回复长度」压缩到固定 32 字节。
func replyDigest(s string) [32]byte {
	return sha256.Sum256([]byte(s))
}

// getLastReply 读取指定会话的上一轮记录。
// 返回 ok=false 表示无记录或已超过有效期（调用方应按「无上一轮」处理）。
func getLastReply(key string) (lastReplyEntry, bool) {
	lastReplies.Lock()
	defer lastReplies.Unlock()
	e, found := lastReplies.m[key]
	if !found {
		return lastReplyEntry{}, false
	}
	// 启用有效期限制且已超时才视为陈旧
	if ttl, ok := repeatTTL(); ok && time.Since(e.at) > ttl {
		return lastReplyEntry{}, false
	}
	return e, true
}

// setLastReply 写入指定会话的上一轮记录（只存摘要，不存原文）。
// 超限时先清理过期项，仍超限则淘汰最旧的一条，保证 map 大小有硬上限。
func setLastReply(key, reqSig, reply string) {
	if reply == "" {
		return
	}
	now := time.Now()
	entry := lastReplyEntry{
		reqSigHash: replyDigest(reqSig),
		replyHash:  replyDigest(reply),
		at:         now,
	}

	lastReplies.Lock()
	defer lastReplies.Unlock()
	limit, limitOn := repeatEntryLimit()
	ttl, ttlOn := repeatTTL()
	// 启用条数限制时才裁剪；先清过期项，仍超限则淘汰最旧
	if limitOn && len(lastReplies.m) >= limit {
		for k, e := range lastReplies.m {
			if ttlOn && now.Sub(e.at) > ttl {
				delete(lastReplies.m, k)
			}
		}
		if len(lastReplies.m) >= limit {
			oldestKey := ""
			var oldestAt time.Time
			first := true
			for k, e := range lastReplies.m {
				if first || e.at.Before(oldestAt) {
					oldestKey, oldestAt, first = k, e.at, false
				}
			}
			if oldestKey != "" {
				delete(lastReplies.m, oldestKey)
			}
		}
	}
	lastReplies.m[key] = entry
}

// reqSignature 生成请求签名：取最后一条 user 消息内容（用于跨请求复读对比）
func reqSignature(body []byte) string {
	// [高并发内存安全] 请求签名只服务于跨请求复读检测（RepeatCheck 子开关，默认关）。
	// 未开启时直接返回空串，避免把整份大请求体（带图片时数十 MB）物化成 map，
	// 白占一份 base64 副本。调用方均能在 reqSig=="" 时正常降级。
	if !cfg.DoomLoopProtection.Enable || !cfg.DoomLoopProtection.RepeatCheck {
		return ""
	}
	var req map[string]interface{}
	if json.Unmarshal(body, &req) != nil {
		return ""
	}
	msgs, ok := req["messages"].([]interface{})
	if !ok {
		return ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m, ok := msgs[i].(map[string]interface{})
		if !ok {
			continue
		}
		if role, _ := m["role"].(string); role == "user" {
			if c, ok := m["content"].(string); ok {
				return c
			}
		}
	}
	return ""
}

// detectInternalRepeat 检测 content 内部大段重复（长度 >= 40 才检测，防误杀短文本）
func detectInternalRepeat(content string) bool {
	if len(content) < 40 {
		return false
	}
	// 后半段与前半段相同
	half := len(content) / 2
	if content[:half] == content[half:2*half] {
		return true
	}
	// 由重复单元构成：前 1/4 作为单元出现 >= 3 次
	unit := content[:len(content)/4]
	if strings.Count(content, unit) >= 3 {
		return true
	}
	return false
}

// truncateHalf 按字符（rune）截断为前半段，避免按字节切碎 UTF-8 多字节字符
func truncateHalf(s string) string {
	runes := []rune(s)
	if len(runes) <= 1 {
		return s
	}
	return string(runes[:len(runes)/2])
}

// markDlpReason 把非流式重复检测的触发原因（"internal"/"cross"，可能逗号分隔）标记到实时记录
func markDlpReason(r *http.Request, reason string) {
	if reason == "" {
		return
	}
	for _, part := range strings.Split(reason, ",") {
		switch part {
		case "internal":
			markProtection(r, rtProtRepeatInner)
		case "cross":
			markProtection(r, rtProtRepeatCross)
		}
	}
}

// dedupNonStreamContent 非流式响应重复检测与处理。
// 返回处理后的 content（去重模式截断）和触发原因 reason：
// "internal"=响应内部重复 / "cross"=跨请求复读 / 两者可能以逗号分隔同时出现 / ""=未触发
func dedupNonStreamContent(content, reqSig, key string) (string, string) {
	if content == "" || !cfg.DoomLoopProtection.Enable {
		return content, ""
	}
	var reasons []string

	// ① 响应内部重复
	if detectInternalRepeat(content) {
		fmt.Printf("🚨 末日循环保护: 检测到响应内部重复 [%s]\n", truncateStr(content, 40))
		markRepeatWarning(key)
		reasons = append(reasons, "internal")
		if cfg.DoomLoopProtection.Dedup {
			content = truncateHalf(content)
			fmt.Printf("⚠️ 末日循环保护: 已截断重复内容\n")
		}
	}

	// ② 跨请求复读：请求签名 + 回复都与上一轮相同（独立子开关 RepeatCheck 控制）。
	// 摘要比对等价于全文精确比对，不会因为超长回复被截断而误判
	if cfg.DoomLoopProtection.RepeatCheck {
		prev, found := getLastReply(key)
		if found && reqSig != "" && prev.reqSigHash == replyDigest(reqSig) && prev.replyHash == replyDigest(content) {
			fmt.Printf("🚨 末日循环保护: 检测到跨请求复读 (请求与回复均与上一轮相同)\n")
			markRepeatWarning(key)
			reasons = append(reasons, "cross")
			if cfg.DoomLoopProtection.Dedup {
				content = truncateHalf(content)
				fmt.Printf("⚠️ 末日循环保护: 已截断复读内容\n")
			}
		}
	}

	// 更新记录（仅跨请求复读检测需要；只存摘要，不存原文，内存与回复长短无关）
	if cfg.DoomLoopProtection.RepeatCheck {
		setLastReply(key, reqSig, content)
	}

	return content, strings.Join(reasons, ",")
}

// checkStreamRepeat 流式收尾时调用：跨请求复读检测（流式版）。
// 流式内容已发出无法截断，因此只做检测 + 标记下一轮警告（C 方案），
// 并记录本轮全文供下一轮对比。与 dedupNonStreamContent 共用 lastReplies 记录。
// 返回是否检测到复读。
func checkStreamRepeat(fullText, reqSig, key string) bool {
	if !cfg.DoomLoopProtection.Enable || !cfg.DoomLoopProtection.RepeatCheck || fullText == "" {
		return false
	}
	prev, found := getLastReply(key)
	repeated := found && reqSig != "" && prev.reqSigHash == replyDigest(reqSig) && prev.replyHash == replyDigest(fullText)
	if repeated {
		fmt.Printf("🚨 末日循环保护: 检测到跨请求复读 (流式, 请求与回复均与上一轮相同)\n")
		markRepeatWarning(key)
	}
	// 更新记录（记录本轮全文的摘要，供下一轮对比；只存摘要，不存原文）
	setLastReply(key, reqSig, fullText)
	return repeated
}

// upstreamModelMeta 上游模型元数据
type upstreamModelMeta struct {
	ContextLength   int64
	MaxOutputTokens int64
}

// fetchUpstreamModelMeta 调用上游 /v1/models 获取模型元数据并构建映射，
// 然后合并 ModelDetailedSettings 中手动指定的值（手动设置优先）
func fetchUpstreamModelMeta() map[string]upstreamModelMeta {
	result := make(map[string]upstreamModelMeta)

	req, err := http.NewRequest("GET", cfg.OpenAIBase+"/models", nil)
	if err != nil {
		return applyManualModelSettings(result)
	}
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)

	client := &http.Client{Transport: getSharedTransport(), Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return applyManualModelSettings(result)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)

	// 先用通用 map 解析，捕获所有可能字段
	var upstreamResp struct {
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(raw, &upstreamResp); err != nil {
		return applyManualModelSettings(result)
	}

	for _, modelData := range upstreamResp.Data {
		id, _ := modelData["id"].(string)
		if id == "" {
			continue
		}

		info := upstreamModelMeta{
			ContextLength:   defaultContextLength(),
			MaxOutputTokens: defaultMaxOutputTokens(),
		}

		// 尝试从多种可能的字段名中提取上下文长度
		for _, field := range []string{"context_length", "max_input_tokens", "max_input_length", "context_window", "max_context"} {
			if v := extractNumeric(modelData, field); v > 0 {
				info.ContextLength = v
				break
			}
		}

		// 尝试提取最大输出 token 数
		for _, field := range []string{"max_output_tokens", "max_completion_tokens", "max_tokens"} {
			if v := extractNumeric(modelData, field); v > 0 {
				info.MaxOutputTokens = v
				break
			}
		}

		result[id] = info
	}

	// 合并 ModelDetailedSettings 手动配置（手动设置优先）
	return applyManualModelSettings(result)
}

// applyManualModelSettings 将 ModelDetailedSettings 中的手动配置合并到 result 中
func applyManualModelSettings(result map[string]upstreamModelMeta) map[string]upstreamModelMeta {
	for modelID, setting := range cfg.ModelDetailedSettings {
		if setting.ContextLength <= 0 && setting.MaxOutputTokens <= 0 {
			continue
		}
		info := result[modelID]
		if setting.ContextLength > 0 {
			info.ContextLength = setting.ContextLength
		}
		if setting.MaxOutputTokens > 0 {
			info.MaxOutputTokens = setting.MaxOutputTokens
		}
		result[modelID] = info
	}
	return result
}

// extractNumeric 从 map 中提取 int64 数值字段（支持 float64 / int / int64 / json.Number）
func extractNumeric(data map[string]interface{}, field string) int64 {
	v, ok := data[field]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		val, err := n.Int64()
		if err == nil {
			return val
		}
	}
	return 0
}

// mapFinishReason 将 OpenAI 的 finish_reason 映射为 Ollama 的 done_reason
func mapFinishReason(reason string) string {
	switch reason {
	case "stop":
		return "stop"
	case "length":
		return "length"
	case "tool_calls":
		return "stop" // Ollama 无独立 tool_calls 类型，归为 stop
	case "content_filter":
		return "stop"
	default:
		return "stop" // 未知原因默认 stop
	}
}

// hasCapability 检查 capabilities 列表中是否包含指定的能力
func hasCapability(caps []string, capability string) bool {
	for _, c := range caps {
		if c == capability {
			return true
		}
	}
	return false
}

// cachePct 计算缓存占输入 token 的比例字符串（如 " (99.97%)"），pt<=0 时返回空串
// 保留 2 位小数：99.97% 不会被四舍五入成 100.0%，避免"缓存占比 100%"的误导
func cachePct(pt, cached int) string {
	if pt <= 0 {
		return ""
	}
	return fmt.Sprintf(" (%.2f%%)", float64(cached)*100/float64(pt))
}

// logTokenUsage 打印 token 明细日志（统一格式：输入/输出/缓存/缓存占比）
// source: 上游 / 估算
func logTokenUsage(source string, pt, ct, cached int) {
	fmt.Printf("🔢 [%s] Token[%s] 输入:%d 输出:%d 缓存:%d%s\n", time.Now().Format("15:04:05"), source, pt, ct, cached, cachePct(pt, cached))
}

// extractCachedTokens 从 usage map 中提取缓存命中 token 数，兼容四种规范字段：
//  1. OpenAI 规范：prompt_tokens_details.cached_tokens
//  2. DeepSeek 官方 API：prompt_cache_hit_tokens
//  3. Anthropic 规范：cache_read_input_tokens
//  4. 部分网关：cached_tokens（顶层）
func extractCachedTokens(usage map[string]interface{}) int {
	if usage == nil {
		return 0
	}
	// ① OpenAI 规范：prompt_tokens_details.cached_tokens
	if details, ok := usage["prompt_tokens_details"].(map[string]interface{}); ok {
		if cct, ok := details["cached_tokens"].(float64); ok && cct > 0 {
			return int(cct)
		}
	}
	// ② DeepSeek 官方 API：prompt_cache_hit_tokens
	if v, ok := usage["prompt_cache_hit_tokens"].(float64); ok && v > 0 {
		return int(v)
	}
	// ③ Anthropic 规范：cache_read_input_tokens
	if v, ok := usage["cache_read_input_tokens"].(float64); ok && v > 0 {
		return int(v)
	}
	// ④ 部分网关顶层：cached_tokens
	if v, ok := usage["cached_tokens"].(float64); ok && v > 0 {
		return int(v)
	}
	return 0
}

// estimateTokens 估算文本的 token 数（粗略估计：ASCII 约 4 字符=1 token，中文等非 ASCII 约 1 字=1 token）
// 用途：上游不返回 usage 时本地估算，保证 VS Code 上下文占用显示不为 0
func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii := 0
	nonASCII := 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else {
			nonASCII++
		}
	}
	tokens := ascii/4 + nonASCII
	if tokens < 1 {
		tokens = 1
	}
	return tokens
}

// estimatePromptTokens 估算消息列表的 prompt token 数（含角色/结构开销，图片按固定值粗估）
func estimatePromptTokens(messages []interface{}) int {
	total := 0
	for _, msg := range messages {
		msgMap, ok := msg.(map[string]interface{})
		if !ok {
			continue
		}
		total += 4 // role 等结构开销
		switch c := msgMap["content"].(type) {
		case string:
			total += estimateTokens(c)
		case []interface{}:
			// content 数组（图片/文本块）
			for _, block := range c {
				if bm, ok := block.(map[string]interface{}); ok {
					if t, ok := bm["text"].(string); ok {
						total += estimateTokens(t)
					} else if _, isImg := bm["image_url"]; isImg {
						total += 800 // 图片粗略估算
					} else if _, isImg2 := bm["image"]; isImg2 {
						total += 800
					}
				}
			}
		}
		// tool_calls 参数也计入
		if tcs, ok := msgMap["tool_calls"].([]interface{}); ok {
			for _, tc := range tcs {
				if tm, ok := tc.(map[string]interface{}); ok {
					if fn, ok := tm["function"].(map[string]interface{}); ok {
						if args, ok := fn["arguments"].(string); ok {
							total += estimateTokens(args)
						}
					}
				}
			}
		}
	}
	return total
}

// -------------------- Ollama API: /api/chat --------------------
func ollamaChat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	var req map[string]interface{}
	json.Unmarshal(body, &req)

	model := "deepseek-chat"
	if m, ok := req["model"].(string); ok {
		model = m
	}

	var messages []interface{}
	if rawMessages, ok := req["messages"].([]interface{}); ok {
		// 将 Ollama 格式的消息转为 OpenAI 格式（同时按会话+模型补齐 reasoning_content）
		messages = convertMessagesToOpenAI(rawMessages, r, model)
	} else if prompt, ok := req["prompt"].(string); ok {
		messages = []interface{}{
			map[string]interface{}{"role": "user", "content": prompt},
		}
	} else {
		messages = []interface{}{}
	}

	payload := map[string]interface{}{
		"model":    model,
		"messages": messages,
	}

	// 透传 Ollama 请求中的参数到 OpenAI 格式
	for _, key := range []string{"tools", "tool_choice", "temperature", "top_p", "max_tokens", "stop", "frequency_penalty", "presence_penalty", "seed"} {
		if val, ok := req[key]; ok {
			payload[key] = val
		}
	}

	requestedStream, _ := req["stream"].(bool)
	switch normalizeStreamMode(cfg.StreamMode) {
	case streamModeForceStream:
		ollamaChatStream(w, r, payload)
		return
	case streamModeForceClose:
		// 强制关闭流式，直接走非流式分支
	default:
		if requestedStream {
			ollamaChatStream(w, r, payload)
			return
		}
	}

	b, _ := json.Marshal(payload)

	httpReq, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(b))
	httpReq.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(httpReq)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	fmt.Printf("UPSTREAM [%s]: %s\n", time.Now().Format("15:04:05"), string(raw))

	// 解析上游响应
	var upstreamResp map[string]interface{}
	if err := json.Unmarshal(raw, &upstreamResp); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
		return
	}

	// 提取 choices[0].message
	choices, _ := upstreamResp["choices"].([]interface{})
	content := ""
	var toolCalls []OllamaToolCall
	reasoningContent := ""
	finishReason := ""

	if len(choices) > 0 {
		choice, _ := choices[0].(map[string]interface{})
		// 提取 finish_reason
		if fr, ok := choice["finish_reason"].(string); ok {
			finishReason = fr
		}
		if msg, ok := choice["message"].(map[string]interface{}); ok {
			// 提取 content
			if c, ok := msg["content"].(string); ok {
				content = c
			}
			// 提取 tool_calls
			toolCalls = extractToolCalls(msg)
			// 提取推理文本（DeepSeek 思考模式）：兼容 reasoning_content / reasoning
			if _, rc := reasoningFieldOf(msg); rc != "" {
				reasoningContent = rc
			}
		}
	}

	// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
	// 上游泄漏的裸 <thinking>/</thinking> 标签在发给客户端前替换为安全文本，
	// 防止脏标签进入客户端历史后回放给上游导致渲染器截断历史
	if thinkTagResponseEnabled() && content != "" {
		if s, ok := sanitizeThinkTags(content); ok {
			fmt.Printf("🛡️ 思考标签消毒: 响应含裸思考标签，已替换为安全文本 ([THINK-START]/[THINK-END])\n")
			content = s
			markProtection(r, rtProtThinkTagResp)
		}
	}

	// 末日循环保护：非流式重复检测（响应内部重复 + 跨请求复读）
	if cfg.DoomLoopProtection.Enable && content != "" {
		newC, reason := dedupNonStreamContent(content, reqSignature(b), clientSessionKey(r)+"|"+model)
		if newC != content {
			content = newC
		}
		markDlpReason(r, reason)
	}

	// 保存本轮 reasoning_content（按会话+模型隔离），供该模型下一轮请求兜底注入
	if reasoningContent != "" {
		setLastReasoning(r, model, reasoningContent)
	}

	// 提取上游 usage（真实 token 计数）
	inputTokens := int64(0)
	outputTokens := int64(0)
	cachedTokens := int64(0)
	if usage, ok := upstreamResp["usage"].(map[string]interface{}); ok {
		if pt, ok := usage["prompt_tokens"].(float64); ok && pt > 0 {
			inputTokens = int64(pt)
		}
		if ct, ok := usage["completion_tokens"].(float64); ok && ct > 0 {
			outputTokens = int64(ct)
		}
		// 提取缓存命中 token 数（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
		cachedTokens = int64(extractCachedTokens(usage))
	}
	// 上游未返回 usage 时本地估算，保证 VS Code 上下文占用显示不为 0
	usageSource := "上游"
	if inputTokens <= 0 {
		inputTokens = int64(estimatePromptTokens(messages))
		usageSource = "估算"
	}
	if outputTokens <= 0 {
		outputTokens = int64(estimateTokens(content) + estimateTokens(reasoningContent))
		usageSource = "估算"
	}
	markTokenSource(r, tokenSourceKey(usageSource))
	fmt.Printf("🔢 [%s] Token[%s] 输入:%d 输出:%d 缓存:%d%s (finish=%s)\n", time.Now().Format("15:04:05"), usageSource, inputTokens, outputTokens, cachedTokens, cachePct(int(inputTokens), int(cachedTokens)), finishReason)

	out := map[string]interface{}{
		"model":             model,
		"created_at":        time.Now().Format("2006-01-02T15:04:05"),
		"message":           makeOllamaMessage("assistant", content, toolCalls, reasoningContent),
		"done":              true,
		"done_reason":       mapFinishReason(finishReason),
		"total_duration":    1,
		"load_duration":     1,
		"prompt_eval_count": inputTokens,
		"eval_count":        outputTokens,
	}
	// Ollama 规范：prompt_eval_cached_count 为缓存命中 token 数（未命中时省略）
	if cachedTokens > 0 {
		out["prompt_eval_cached_count"] = cachedTokens
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func ollamaChatStream(w http.ResponseWriter, r *http.Request, payload map[string]interface{}) {
	payload["stream"] = true
	b, _ := json.Marshal(payload)

	httpReq, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(b))
	httpReq.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	httpReq.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(httpReq)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	// 检查上游是否返回了错误
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		errMsg := fmt.Sprintf("UPSTREAM ERROR (HTTP %d): %s", resp.StatusCode, string(raw))
		fmt.Println(errMsg)
		// 向客户端返回 Ollama 格式错误
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"model":      payload["model"],
			"created_at": time.Now().Format(time.RFC3339),
			"message":    map[string]string{"role": "assistant", "content": fmt.Sprintf("上游API返回错误: HTTP %d - %s", resp.StatusCode, string(raw))},
			"done":       true,
		})
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", 500)
		return
	}

	model, _ := payload["model"].(string)
	inputTokens := 0
	outputTokens := 0
	cachedTokens := 0 // 缓存命中 token 数（OpenAI 规范：usage.prompt_tokens_details.cached_tokens）
	var fullContent strings.Builder
	var reasoningContent strings.Builder // 累积 reasoning_content（思考模式）
	lastThinkingLen := 0                 // 已发送的 thinking 长度（用于增量发送）
	contentStarted := false              // 正文是否已开始输出（之后不再发送 thinking 块，避免思考/正文交错显示混乱）
	// 末日循环保护：去重状态（相邻块 + 全文尾部 + 连续重复熔断）
	dlpEnabled := cfg.DoomLoopProtection.Enable
	lastContent := ""
	dupCount := 0
	dlpTripped := false // 连续重复熔断已触发（强制收尾后不再转发任何内容）
	// 末日循环保护：思考标签消毒跨块配对状态（配对的 <thinking>...</thinking> 可能
	// 被拆到多个块，逐块独立统计会误伤；用状态机跨块精确配对，只替换裸标签）
	ttState := &thinkTagState{}
	ttCleaned := false // 本轮流式是否替换过裸标签（收尾时汇总为一条日志）
	reader := bufio.NewReader(resp.Body)

	// 流式 tool_calls 累积器
	type accToolCall struct {
		id      string
		typ     string
		name    string
		argsBld strings.Builder
	}
	var accToolCalls []*accToolCall
	hasToolCalls := false
	upstreamFinishReason := "" // 记录上游返回的 finish_reason

	// 发送 Ollama 流式消息块
	sendOllamaChunk := func(content string, done bool, tokens int, toolCalls []OllamaToolCall, rcFull string) {
		// 只发送 thinking 增量（新追加的部分），避免 Cherry Studio reasoning part 追踪混乱
		rcDelta := ""
		if len(rcFull) > lastThinkingLen {
			rcDelta = rcFull[lastThinkingLen:]
			lastThinkingLen = len(rcFull)
		}
		msg := makeOllamaMessage("assistant", content, toolCalls, rcDelta)
		out := map[string]interface{}{
			"model":      model,
			"created_at": time.Now().Format(time.RFC3339),
			"message":    msg,
			"done":       done,
		}
		if done {
			out["done_reason"] = mapFinishReason(upstreamFinishReason)
			out["total_duration"] = 1
			out["load_duration"] = 1
			out["prompt_eval_count"] = inputTokens
			if outputTokens > 0 {
				out["eval_count"] = outputTokens
			} else {
				out["eval_count"] = tokens
			}
			// Ollama 规范：prompt_eval_cached_count 为缓存命中 token 数（未命中时省略）
			if cachedTokens > 0 {
				out["prompt_eval_cached_count"] = cachedTokens
			}
		}
		if err := json.NewEncoder(w).Encode(out); err == nil {
			flusher.Flush()
		}
	}

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				break
			}
			http.Error(w, "stream read error", 500)
			return
		}

		line = strings.TrimSpace(line)
		if line == "" || line == "data: [DONE]" {
			if line == "data: [DONE]" {
				break
			}
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		dataStr := strings.TrimPrefix(line, "data: ")

		// 先用完整 DeltaRaw 解析，保留 tool_calls 等字段
		var rawDelta struct {
			Choices []struct {
				Index        int             `json:"index"`
				Delta        json.RawMessage `json:"delta"`
				FinishReason *string         `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage,omitempty"`
		}
		if err := json.Unmarshal([]byte(dataStr), &rawDelta); err != nil {
			continue
		}

		// 使用标准结构解析
		var chunk OpenAIChunk
		if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
			continue
		}

		if chunk.Usage != nil {
			if chunk.Usage.PromptTokens > 0 {
				inputTokens = chunk.Usage.PromptTokens
			}
			if chunk.Usage.CompletionTokens > 0 {
				outputTokens = chunk.Usage.CompletionTokens
			}
			// 提取缓存命中 token 数（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
			if chunk.Usage.PromptTokensDetails != nil && chunk.Usage.PromptTokensDetails.CachedTokens > 0 {
				cachedTokens = chunk.Usage.PromptTokensDetails.CachedTokens
			} else if chunk.Usage.PromptCacheHitTokens > 0 {
				cachedTokens = chunk.Usage.PromptCacheHitTokens
			} else if chunk.Usage.CacheReadInputTokens > 0 {
				cachedTokens = chunk.Usage.CacheReadInputTokens
			}
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		choice := chunk.Choices[0]

		// 保存上游返回的 finish_reason（用于最终 done_reason）
		if choice.FinishReason != nil && *choice.FinishReason != "" {
			upstreamFinishReason = *choice.FinishReason
		}

		// 检查 delta 中是否包含 tool_calls
		if len(rawDelta.Choices) > 0 && len(rawDelta.Choices[0].Delta) > 0 {
			var deltaMap map[string]interface{}
			if err := json.Unmarshal(rawDelta.Choices[0].Delta, &deltaMap); err == nil {
				// 提取推理文本（DeepSeek 思考模式）：兼容 reasoning_content / reasoning
				if _, rc := reasoningFieldOf(deltaMap); rc != "" {
					reasoningContent.WriteString(rc)
					if cfg.Log_Responses {
						fmt.Print("[思考:" + rc + "]")
					}
					// 正文开始后，上游可能还会交错输出思考碎片（DeepSeek 思考模式特性）。
					// 此时不再转发 thinking 块，避免客户端出现"思考/正文交错拼接"的混乱显示。
					if !contentStarted {
						// 实时推送 thinking 增量（sendOllamaChunk 内部自动计算增量）
						sendOllamaChunk("", false, 0, nil, reasoningContent.String())
					} else {
						// 正文已开始：同步 lastThinkingLen，防止后续正文块夹带思考碎片
						lastThinkingLen = reasoningContent.Len()
					}
				}
				if tcRaw, ok := deltaMap["tool_calls"]; ok {
					hasToolCalls = true
					if tcList, ok := tcRaw.([]interface{}); ok {
						for _, tc := range tcList {
							if tcMap, ok := tc.(map[string]interface{}); ok {
								idx := 0
								if idxF, ok := tcMap["index"].(float64); ok {
									idx = int(idxF)
								}
								// 扩展累积器数组
								for len(accToolCalls) <= idx {
									accToolCalls = append(accToolCalls, &accToolCall{})
								}
								if accToolCalls[idx] == nil {
									accToolCalls[idx] = &accToolCall{}
								}
								if id, ok := tcMap["id"].(string); ok && id != "" {
									accToolCalls[idx].id = id
								}
								if typ, ok := tcMap["type"].(string); ok && typ != "" {
									accToolCalls[idx].typ = typ
								}
								if funcRaw, ok := tcMap["function"].(map[string]interface{}); ok {
									if name, ok := funcRaw["name"].(string); ok && name != "" {
										accToolCalls[idx].name = name
									}
									if args, ok := funcRaw["arguments"].(string); ok && args != "" {
										accToolCalls[idx].argsBld.WriteString(args)
									}
								}
							}
						}
					}
				}
			}
		}

		// 提取普通文本内容
		content := choice.Delta.Content
		if content != "" {
			// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
			// 在去重前处理：上游泄漏的裸思考标签替换为安全文本，防止脏历史进入客户端；
			// 跨块配对状态机保证配对的 <thinking>...</thinking> 被拆块时不误伤
			if thinkTagResponseEnabled() {
				if s, ok := sanitizeThinkTagsInc(ttState, content); ok {
					content = s
					ttCleaned = true
					markProtection(r, rtProtThinkTagResp)
				}
			}
			// 末日循环保护：内容去重 + 连续重复熔断
			if dlpEnabled && !dlpTripped {
				var tripped bool
				var reason string
				content, tripped, reason = dedupStreamContent(content, &fullContent, &lastContent, &dupCount)
				// 实时记录标记：跳过重复块/截断尾部重复/熔断
				switch reason {
				case "adjacent":
					markProtection(r, rtProtDedupSkip)
				case "tail":
					markProtection(r, rtProtDedupTail)
				case "trip":
					markProtection(r, rtProtDedupTrip)
				}
				if tripped {
					dlpTripped = true
					// 标记跨请求提醒（C 方案）：下一轮请求注入警告，让 AI 停止复读
					markRepeatWarning(clientSessionKey(r) + "|" + model)
					break // 强制收尾，不再等待上游
				}
			}
			if content != "" {
				fullContent.WriteString(content)
				if cfg.Log_Responses {
					fmt.Print(content)
				}
				contentStarted = true
				sendOllamaChunk(content, false, 0, nil, reasoningContent.String())
			}
		}
	}

	if cfg.Log_Responses {
		if hasToolCalls {
			fmt.Println("\n[Tool Calls Detected]")
		} else {
			fmt.Println("")
		}
		fmt.Printf("UPSTREAM STREAM [%s]: %s\n", time.Now().Format("15:04:05"), fullContent.String())
	}

	// 上游未返回 usage（很多中转流式不返回）时本地估算兜底，
	// 保证 VS Code 上下文占用显示不为 0（VS Code 从 prompt_eval_count/eval_count 计算）
	usageSource := "上游"
	if inputTokens <= 0 {
		if msgs, ok := payload["messages"].([]interface{}); ok {
			inputTokens = estimatePromptTokens(msgs)
		}
		usageSource = "估算"
	}
	if outputTokens <= 0 {
		outputTokens = estimateTokens(fullContent.String()) + estimateTokens(reasoningContent.String())
		usageSource = "估算"
	}
	markTokenSource(r, tokenSourceKey(usageSource))
	fmt.Printf("🔢 [%s] Token[%s] 输入:%d 输出:%d 缓存:%d%s (finish=%s, tool_calls=%v)\n", time.Now().Format("15:04:05"), usageSource, inputTokens, outputTokens, cachedTokens, cachePct(inputTokens, cachedTokens), upstreamFinishReason, hasToolCalls)

	// 构建最终消息
	// 注意：不再要求 finish_reason == "tool_calls" 才下发 tool_calls。
	// 很多上游（qwen3 系列中转、部分网关）流式输出 tool_calls 后 finish_reason 返回
	// "stop" 甚至缺失，旧逻辑会静默丢弃已累积的 tool_calls → 客户端收到空回复 →
	// Agent 认为模型没调用工具而反复重试 → 死循环。
	if hasToolCalls {
		// 将累积的 tool_calls 转为 Ollama 格式
		var ollamaTCs []OllamaToolCall
		tcSeq := 0
		for _, atc := range accToolCalls {
			if atc == nil || (atc.name == "" && atc.argsBld.Len() == 0) {
				continue // 跳过空累积器
			}
			var otc OllamaToolCall
			otc.ID = atc.id // 保留上游 id
			if otc.ID == "" {
				// 上游未给 id 时生成兜底 id（与非流式 extractToolCalls 保持一致），
				// 客户端回传 assistant 消息时可直接与 tool 消息配对
				tcSeq++
				otc.ID = fmt.Sprintf("call_%d", tcSeq)
			}
			otc.Function.Name = atc.name
			// arguments 是 JSON 字符串，转为对象
			argsStr := atc.argsBld.String()
			if argsStr != "" {
				var argsObj interface{}
				if err := json.Unmarshal([]byte(argsStr), &argsObj); err == nil {
					otc.Function.Arguments = argsObj
				} else {
					otc.Function.Arguments = argsStr
				}
			}
			ollamaTCs = append(ollamaTCs, otc)
		}
		// 发送最后一个空内容块标记完成，附带 tool_calls
		sendOllamaChunk("", true, 0, ollamaTCs, reasoningContent.String())
	} else {
		// 普通文本完成
		sendOllamaChunk("", true, outputTokens, nil, reasoningContent.String())
	}

	// 保存本轮 reasoning_content（按会话+模型隔离），供该模型下一轮请求兜底注入
	if rc := reasoningContent.String(); rc != "" {
		setLastReasoning(r, model, rc)
	}

	// 末日循环保护：思考标签消毒汇总（每轮一条日志，避免逐块刷屏）
	if ttCleaned {
		fmt.Printf("🛡️ 思考标签消毒: 本轮流式响应已替换裸思考标签为安全文本 ([THINK-START]/[THINK-END])\n")
	}

	// 末日循环保护：流式跨请求复读检测（收尾时对比上一轮全文）
	if dlpEnabled && fullContent.Len() > 0 {
		if checkStreamRepeat(fullContent.String(), reqSignature(b), clientSessionKey(r)+"|"+model) {
			markProtection(r, rtProtRepeatCross)
		}
	}
}

// -------------------- OpenAI API: /v1/chat/completions --------------------
func openaiChat(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	// 判断是否为流式请求（同时取出模型 ID，供 reasoning 按模型隔离使用）
	var reqMeta struct {
		Stream bool   `json:"stream"`
		Model  string `json:"model"`
	}
	json.Unmarshal(body, &reqMeta)

	// DeepSeek 思考模式：OpenAI 协议是透传路径（不走 convertMessagesToOpenAI），
	// 在此统一补齐 reasoning_content —— 放在流式分派之前，流式/非流式都能覆盖。
	body = injectReasoningIntoOpenAIBody(body, r, reqMeta.Model)

	if reqMeta.Stream {
		openaiChatStream(w, r, body)
		return
	}

	req, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(body))
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	fmt.Printf("UPSTREAM [%s]: %s\n", time.Now().Format("15:04:05"), string(raw))

	// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
	// 上游泄漏的裸 <thinking>/</thinking> 标签在发给客户端前替换为安全文本，
	// 防止脏标签进入客户端历史后回放给上游导致渲染器截断历史
	if thinkTagResponseEnabled() {
		var ttResp map[string]interface{}
		if err := json.Unmarshal(raw, &ttResp); err == nil {
			if choices, ok := ttResp["choices"].([]interface{}); ok && len(choices) > 0 {
				if choice, ok := choices[0].(map[string]interface{}); ok {
					if msg, ok := choice["message"].(map[string]interface{}); ok {
						if c, ok := msg["content"].(string); ok && c != "" {
							if s, ok2 := sanitizeThinkTags(c); ok2 {
								fmt.Printf("🛡️ 思考标签消毒: 响应含裸思考标签，已替换为安全文本 ([THINK-START]/[THINK-END])\n")
								msg["content"] = s
								raw, _ = json.Marshal(ttResp)
								markProtection(r, rtProtThinkTagResp)
							}
						}
					}
				}
			}
		}
	}

	// 末日循环保护：非流式重复检测（响应内部重复 + 跨请求复读）
	if cfg.DoomLoopProtection.Enable {
		var dlpModel struct {
			Model string `json:"model"`
		}
		json.Unmarshal(body, &dlpModel)
		dlpKey := clientSessionKey(r) + "|" + dlpModel.Model
		var upstreamResp map[string]interface{}
		if err := json.Unmarshal(raw, &upstreamResp); err == nil {
			if choices, ok := upstreamResp["choices"].([]interface{}); ok && len(choices) > 0 {
				if choice, ok := choices[0].(map[string]interface{}); ok {
					if msg, ok := choice["message"].(map[string]interface{}); ok {
						if c, ok := msg["content"].(string); ok && c != "" {
							newC, reason := dedupNonStreamContent(c, reqSignature(body), dlpKey)
							if newC != c {
								msg["content"] = newC
								raw, _ = json.Marshal(upstreamResp)
							}
							markDlpReason(r, reason)
						}
					}
				}
			}
		}
	}

	// 保存 reasoning_content（DeepSeek 思考模式）并注入 reasoning_text（VS Code 兼容）
	var upstreamResp map[string]interface{}
	if err := json.Unmarshal(raw, &upstreamResp); err == nil {
		if choices, ok := upstreamResp["choices"].([]interface{}); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]interface{}); ok {
				if msg, ok := choice["message"].(map[string]interface{}); ok {
					// 兼容 reasoning_content / reasoning 两种上游字段
					if _, rc := reasoningFieldOf(msg); rc != "" {
						setLastReasoning(r, reqMeta.Model, rc)
						// VS Code 兼容：将推理字段映射为 reasoning_text
						if _, exists := msg["reasoning_text"]; !exists {
							msg["reasoning_text"] = rc
						}
					}
				}
			}
		}
		// 上游未返回 usage（部分中转不返回）时本地估算注入，
		// 保证 VS Code 上下文窗口占用显示不为 0
		if usage, ok := upstreamResp["usage"].(map[string]interface{}); !ok || len(usage) == 0 {
			// 从请求体提取消息列表估算输入 token
			var reqMeta struct {
				Messages []interface{} `json:"messages"`
			}
			json.Unmarshal(body, &reqMeta)
			inputTokens := estimatePromptTokens(reqMeta.Messages)
			// 从响应估算输出 token（正文 + 思考）
			outputTokens := 0
			if choices, ok := upstreamResp["choices"].([]interface{}); ok && len(choices) > 0 {
				if choice, ok := choices[0].(map[string]interface{}); ok {
					if msg, ok := choice["message"].(map[string]interface{}); ok {
						if c, ok := msg["content"].(string); ok {
							outputTokens += estimateTokens(c)
						}
						if _, rc := reasoningFieldOf(msg); rc != "" {
							outputTokens += estimateTokens(rc)
						}
					}
				}
			}
			upstreamResp["usage"] = map[string]interface{}{
				"prompt_tokens":     inputTokens,
				"completion_tokens": outputTokens,
				"total_tokens":      inputTokens + outputTokens,
				// OpenAI 规范：缓存命中数（估算时无缓存信息，显式补 0）
				"prompt_tokens_details": map[string]interface{}{
					"cached_tokens": 0,
				},
			}
			markTokenSource(r, tokenSrcEstimate)
			logTokenUsage("估算", inputTokens, outputTokens, 0)
		} else {
			// 上游返回了 usage：打印完整 token 明细（含缓存命中数）
			pt := 0
			ct := 0
			cached := 0
			if v, ok := usage["prompt_tokens"].(float64); ok {
				pt = int(v)
			}
			if v, ok := usage["completion_tokens"].(float64); ok {
				ct = int(v)
			}
			// 缓存命中（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
			cached = extractCachedTokens(usage)
			markTokenSource(r, tokenSrcUpstream)
			logTokenUsage("上游", pt, ct, cached)
		}
		// 重新序列化（因为可能修改了 message / usage）
		if modified, _ := json.Marshal(upstreamResp); modified != nil {
			raw = modified
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

// 流式响应处理
func openaiChatStream(w http.ResponseWriter, r *http.Request, body []byte) {
	req, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(body))
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		fmt.Printf("⚠️ 上游返回 HTTP %d: %s\n", resp.StatusCode, truncateStr(string(raw), 300))
		contentType := resp.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/json"
		}
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(resp.StatusCode)
		w.Write(raw)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", 500)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	out := func(payload map[string]interface{}) {
		jsonData, err := json.Marshal(payload)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", string(jsonData))
		flusher.Flush()
	}

	reader := bufio.NewReader(resp.Body)
	loggedContent := strings.Builder{}
	thinkingDone := false // 标记 thinking 是否已结束（收到 content 后关闭 reasoning_text 注入）
	// 末日循环保护：去重状态（相邻块 + 全文尾部 + 连续重复熔断）
	dlpEnabled := cfg.DoomLoopProtection.Enable
	lastContent := ""
	dupCount := 0
	dlpTripped := false // 连续重复熔断已触发（强制收尾后不再转发任何内容）
	// 末日循环保护：思考标签消毒跨块配对状态（配对的 <thinking>...</thinking> 可能
	// 被拆到多个块，逐块独立统计会误伤；用状态机跨块精确配对，只替换裸标签）
	ttState := &thinkTagState{}
	ttCleaned := false // 本轮流式是否替换过裸标签（收尾时汇总为一条日志）
	// usage 追踪：上游流式可能只在末尾发 usage-only chunk，也可能完全不发，
	// 需要记录并转发/兜底，保证 VS Code 上下文窗口占用显示不为 0
	hasUpstreamUsage := false
	// 预解析请求消息列表（用于 usage 兜底估算）与模型 ID（用于 reasoning 按模型隔离）
	var requestMessages []interface{}
	requestModel := ""
	{
		var reqMeta struct {
			Model    string        `json:"model"`
			Messages []interface{} `json:"messages"`
		}
		if json.Unmarshal(body, &reqMeta) == nil {
			requestMessages = reqMeta.Messages
			requestModel = reqMeta.Model
		}
	}

	// 累积本轮 reasoning_content，供【同会话同模型】的下一轮请求兜底注入。
	// 用 defer 保证无论从哪个分支 return（含熔断提前返回）都能保存。
	// 无条件累积（不因 thinkingDone 后删字段而丢失）：与 ollamaChatStream 保持一致，
	// 正文开始后上游仍可能交错输出思考碎片，这些也属于本轮推理内容。
	var reasoningAccum strings.Builder
	defer func() {
		if rc := reasoningAccum.String(); rc != "" {
			setLastReasoning(r, requestModel, rc)
		}
	}()
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				fmt.Fprintf(w, "data: [DONE]\n\n")
				flusher.Flush()
			}
			break
		}

		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			if cfg.Log_Responses {
				fmt.Printf("UPSTREAM SSE [%s]: %s\n", time.Now().Format("15:04:05"), line)
			}
			continue
		}

		dataStr := strings.TrimPrefix(line, "data: ")
		if dataStr == "[DONE]" {
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
			break
		}

		if cfg.Log_Responses {
			fmt.Printf("UPSTREAM SSE [%s]: %s\n", time.Now().Format("15:04:05"), line)
		}

		// 用 RawMessage 解析完整 chunk，保留所有字段（包括 tool_calls）
		var rawChunk struct {
			ID      string `json:"id"`
			Object  string `json:"object"`
			Created int64  `json:"created"`
			Model   string `json:"model"`
			Choices []struct {
				Index        int             `json:"index"`
				Delta        json.RawMessage `json:"delta"`
				FinishReason *string         `json:"finish_reason"`
			} `json:"choices"`
			Usage *json.RawMessage `json:"usage,omitempty"`
		}
		if err := json.Unmarshal([]byte(dataStr), &rawChunk); err != nil {
			continue
		}

		// 解析 chunk 中的 usage（部分上游在末尾发 usage-only chunk，部分在普通 chunk 里附带）
		var chunkUsage map[string]interface{}
		if rawChunk.Usage != nil {
			_ = json.Unmarshal(*rawChunk.Usage, &chunkUsage)
			if len(chunkUsage) > 0 {
				hasUpstreamUsage = true
			}
		}

		// usage-only chunk：不能跳过，必须转发给客户端。
		// VS Code Copilot 依赖流末尾的 usage chunk 更新上下文窗口占用，
		// 跳过会导致上下文占用一直显示 0。
		if len(rawChunk.Choices) == 0 && len(chunkUsage) > 0 {
			// 打印完整 token 明细（含缓存命中数）
			pt := 0
			ct := 0
			cached := 0
			if v, ok := chunkUsage["prompt_tokens"].(float64); ok {
				pt = int(v)
			}
			if v, ok := chunkUsage["completion_tokens"].(float64); ok {
				ct = int(v)
			}
			// 缓存命中（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
			cached = extractCachedTokens(chunkUsage)
			markTokenSource(r, tokenSrcUpstream)
			logTokenUsage("上游", pt, ct, cached)
			payload := map[string]interface{}{
				"id":      rawChunk.ID,
				"object":  rawChunk.Object,
				"created": rawChunk.Created,
				"model":   rawChunk.Model,
				"choices": []interface{}{},
				"usage":   chunkUsage,
			}
			out(payload)
			continue
		}

		if len(rawChunk.Choices) > 0 {
			choice := rawChunk.Choices[0]
			delta := map[string]interface{}{}

			// 解析 delta 为通用 map，保留全部字段（content, reasoning_content, tool_calls 等）
			if len(choice.Delta) > 0 {
				var deltaMap map[string]interface{}
				if err := json.Unmarshal(choice.Delta, &deltaMap); err == nil {
					delta = deltaMap
					// 累积本轮推理内容（在 thinkingDone 删除字段前取，避免漏记）
					// 兼容 reasoning_content / reasoning 两种上游字段
					if _, rc := reasoningFieldOf(deltaMap); rc != "" {
						reasoningAccum.WriteString(rc)
					}
					// 检查是否已有 content → 标记 thinking 结束
					if c, ok := deltaMap["content"].(string); ok && c != "" {
						// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
						// 在去重前处理：上游泄漏的裸思考标签替换为安全文本，防止脏历史进入客户端；
						// 跨块配对状态机保证配对的 <thinking>...</thinking> 被拆块时不误伤
						if thinkTagResponseEnabled() {
							if s, ok2 := sanitizeThinkTagsInc(ttState, c); ok2 {
								c = s
								ttCleaned = true
								markProtection(r, rtProtThinkTagResp)
							}
						}
						// 末日循环保护：内容去重 + 连续重复熔断
						if dlpEnabled && !dlpTripped {
							var tripped bool
							var reason string
							c, tripped, reason = dedupStreamContent(c, &loggedContent, &lastContent, &dupCount)
							switch reason {
							case "adjacent":
								markProtection(r, rtProtDedupSkip)
							case "tail":
								markProtection(r, rtProtDedupTail)
							case "trip":
								markProtection(r, rtProtDedupTrip)
							}
							if tripped {
								dlpTripped = true
								// 标记跨请求提醒（C 方案）：下一轮请求注入警告，让 AI 停止复读
								markRepeatWarning(clientSessionKey(r) + "|" + rawChunk.Model)
								// 强制收尾：发送 [DONE] 并结束，不再等待上游
								fmt.Fprintf(w, "data: [DONE]\n\n")
								flusher.Flush()
								if !hasUpstreamUsage {
									inputTokens := estimatePromptTokens(requestMessages)
									outputTokens := estimateTokens(loggedContent.String())
									out(map[string]interface{}{
										"id":      "",
										"object":  "chat.completion.chunk",
										"created": time.Now().Unix(),
										"model":   "",
										"choices": []interface{}{},
										"usage": map[string]interface{}{
											"prompt_tokens":     inputTokens,
											"completion_tokens": outputTokens,
											"total_tokens":      inputTokens + outputTokens,
											// OpenAI 规范：缓存命中数（估算时无缓存信息，显式补 0）
											"prompt_tokens_details": map[string]interface{}{
												"cached_tokens": 0,
											},
										},
									})
									markTokenSource(r, tokenSrcEstimate)
									logTokenUsage("估算", inputTokens, outputTokens, 0)
								}
								return
							}
						}
						if c != "" {
							loggedContent.WriteString(c)
							if cfg.Log_Responses {
								fmt.Print(c)
							}
							thinkingDone = true
							delta["content"] = c
						} else {
							// 内容被去重跳过：从 delta 中移除 content，其余字段（tool_calls 等）照常转发
							delete(delta, "content")
						}
					}
					// VS Code 兼容：将推理字段映射为 reasoning_text
					// 只在 thinking 阶段注入，content 开始后停止（避免 VS Code 内部追踪断链）
					if !thinkingDone {
						if _, rc := reasoningFieldOf(delta); rc != "" {
							if _, exists := delta["reasoning_text"]; !exists {
								delta["reasoning_text"] = rc
							}
						}
					} else {
						// 正文开始后，上游可能还会交错输出思考碎片（DeepSeek 思考模式特性）。
						// 从 delta 中移除 reasoning_text 与 reasoning_content，
						// 避免客户端出现"思考/正文交错拼接"的混乱显示。
						//
						// ⚠️ 上游原生的 reasoning 字段【不删】：旧版网关并不认识该字段，
						// 一直原样透传，客户端对此已有预期。删除会让正文后交错的思考碎片
						// 凭空消失，属于减少信息量的行为变化，故保持原样透传。
						delete(delta, "reasoning_text")
						delete(delta, "reasoning_content")
					}
				}
			}

			choicePayload := map[string]interface{}{
				"index":         choice.Index,
				"delta":         delta,
				"finish_reason": nil,
			}
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				choicePayload["finish_reason"] = *choice.FinishReason
			}
			payload := map[string]interface{}{
				"id":      rawChunk.ID,
				"object":  rawChunk.Object,
				"created": rawChunk.Created,
				"model":   rawChunk.Model,
				"choices": []map[string]interface{}{choicePayload},
			}
			if len(chunkUsage) > 0 {
				payload["usage"] = chunkUsage
			}
			out(payload)
		}
	}

	// 上游从未返回 usage（很多中转流式不返回）时本地估算兜底：
	// 补发一个 usage-only chunk，保证 VS Code 上下文窗口占用显示不为 0
	if !hasUpstreamUsage {
		inputTokens := estimatePromptTokens(requestMessages)
		outputTokens := estimateTokens(loggedContent.String())
		out(map[string]interface{}{
			"id":      "",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   "",
			"choices": []interface{}{},
			"usage": map[string]interface{}{
				"prompt_tokens":     inputTokens,
				"completion_tokens": outputTokens,
				"total_tokens":      inputTokens + outputTokens,
				// OpenAI 规范：缓存命中数（估算时无缓存信息，显式补 0）
				"prompt_tokens_details": map[string]interface{}{
					"cached_tokens": 0,
				},
			},
		})
		markTokenSource(r, tokenSrcEstimate)
		logTokenUsage("估算", inputTokens, outputTokens, 0)
	}

	// 末日循环保护：思考标签消毒汇总（每轮一条日志，避免逐块刷屏）
	if ttCleaned {
		fmt.Printf("🛡️ 思考标签消毒: 本轮流式响应已替换裸思考标签为安全文本 ([THINK-START]/[THINK-END])\n")
	}

	// 末日循环保护：流式跨请求复读检测（收尾时对比上一轮全文）
	if dlpEnabled && loggedContent.Len() > 0 {
		var dlpModel struct {
			Model string `json:"model"`
		}
		json.Unmarshal(body, &dlpModel)
		if checkStreamRepeat(loggedContent.String(), reqSignature(body), clientSessionKey(r)+"|"+dlpModel.Model) {
			markProtection(r, rtProtRepeatCross)
		}
	}

	if cfg.Log_Responses && loggedContent.Len() > 0 {
		fmt.Printf("UPSTREAM STREAM [%s]: %s\n", time.Now().Format("15:04:05"), loggedContent.String())
	}
}

// -------------------- Anthropic Messages API: /v1/messages --------------------
func anthropicMessages(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	var areq AnthropicReq
	if err := json.Unmarshal(body, &areq); err != nil {
		fmt.Println("ANTHROPIC PARSE ERROR:", err)
		fmt.Println("ANTHROPIC RAW BODY:", string(body))
		http.Error(w, `{"error":{"type":"invalid_request_error","message":"Invalid JSON"}}`, 400)
		return
	}

	if areq.Stream {
		anthropicMessagesStream(w, r, &areq)
		return
	}

	// --- 非流式请求 ---

	// 1. 转换请求体 Anthropic → OpenAI
	openaiBody, err := convertAnthropicToOpenAI(&areq)
	if err != nil {
		http.Error(w, `{"error":{"type":"invalid_request_error","message":"`+err.Error()+`"}}`, 400)
		return
	}

	// 2. 转发到上游
	req, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(openaiBody))
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, `{"error":{"type":"api_error","message":"upstream error"}}`, 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)

	// 如果上游返回错误，直接透传
	if resp.StatusCode != 200 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		w.Write(raw)
		return
	}

	// 3. 转换响应体 OpenAI → Anthropic
	anthropicBody, convErr := convertOpenAIToAnthropic(r, raw, areq.Model, openaiBody)
	if convErr != nil {
		fmt.Println("Anthropic 转换失败:", convErr)
		// 降级：透传原始响应
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
		return
	}

	// 末日循环保护：非流式重复检测（响应内部重复 + 跨请求复读）
	if cfg.DoomLoopProtection.Enable {
		var oaiResp map[string]interface{}
		if err := json.Unmarshal(raw, &oaiResp); err == nil {
			if choices, ok := oaiResp["choices"].([]interface{}); ok && len(choices) > 0 {
				if choice, ok := choices[0].(map[string]interface{}); ok {
					if msg, ok := choice["message"].(map[string]interface{}); ok {
						if c, ok := msg["content"].(string); ok && c != "" {
							newC, reason := dedupNonStreamContent(c, reqSignature(openaiBody), clientSessionKey(r)+"|"+areq.Model)
							markDlpReason(r, reason)
							if newC != c {
								msg["content"] = newC
								raw, _ = json.Marshal(oaiResp)
								// 重新转换（内容已截断）
								if newBody, err2 := convertOpenAIToAnthropic(r, raw, areq.Model, openaiBody); err2 == nil {
									anthropicBody = newBody
								}
							}
						}
					}
				}
			}
		}
	}

	fmt.Printf("UPSTREAM Anthropic [%s]: %s\n", time.Now().Format("15:04:05"), anthropicBody)

	w.Header().Set("Content-Type", "application/json")
	w.Write(anthropicBody)
}

// -------------------- /v1/messages/count_tokens --------------------
func anthropicCountTokens(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	var areq AnthropicReq
	if err := json.Unmarshal(body, &areq); err != nil {
		// 如果解析失败，尝试提取 system 字段后用 interface{} 重试
		fmt.Println("ANTHROPIC COUNT_TOKENS PARSE ERROR:", err)
		http.Error(w, `{"error":{"type":"invalid_request_error","message":"Invalid JSON"}}`, 400)
		return
	}

	// 转换为 OpenAI 格式来估算 token 数
	openaiBody, err := convertAnthropicToOpenAI(&areq)
	if err != nil {
		http.Error(w, `{"error":{"type":"api_error","message":"conversion error"}}`, 500)
		return
	}

	// 发送到上游估算 token 数（max_tokens=1 快速返回）
	var upstreamPayload map[string]interface{}
	json.Unmarshal(openaiBody, &upstreamPayload)
	upstreamPayload["max_tokens"] = 1
	upstreamPayload["stream"] = false
	upstreamBody, _ := json.Marshal(upstreamPayload)

	req, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(upstreamBody))
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport(), Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == 200 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var upstreamResp map[string]interface{}
		if json.Unmarshal(raw, &upstreamResp) == nil {
			if usage, ok := upstreamResp["usage"].(map[string]interface{}); ok {
				var inputTokens int = 0
				if pt, ok := usage["prompt_tokens"].(float64); ok {
					inputTokens = int(pt)
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]interface{}{
					"input_tokens": inputTokens,
				})
				return
			}
		}
	}

	// 降级：基于字符数估算
	textLen := len(string(openaiBody))
	estimatedTokens := textLen / 4
	if estimatedTokens < 1 {
		estimatedTokens = 1
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"input_tokens": estimatedTokens,
	})
}

// --- 流式处理 ---
func anthropicMessagesStream(w http.ResponseWriter, r *http.Request, areq *AnthropicReq) {

	openaiBody, err := convertAnthropicToOpenAI(areq)
	if err != nil {
		http.Error(w, `{"error":{"type":"invalid_request_error","message":"`+err.Error()+`"}}`, 400)
		return
	}

	// 预估算输入 token（上游未返回 usage 时兜底，保证客户端上下文窗口占用显示不为 0）
	estimatedInputTokens := 0
	{
		var oaiReq struct {
			Messages []interface{} `json:"messages"`
		}
		if json.Unmarshal(openaiBody, &oaiReq) == nil {
			estimatedInputTokens = estimatePromptTokens(oaiReq.Messages)
		}
	}

	req, _ := http.NewRequestWithContext(r.Context(), "POST", cfg.OpenAIBase+"/chat/completions", bytes.NewBuffer(openaiBody))
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Printf("❌ 上游请求失败: %v\n", err)
		if r.Context().Err() != nil {
			return // 客户端已断开，无需返回错误
		}
		http.Error(w, `{"error":{"type":"api_error","message":"upstream error"}}`, 500)
		return
	}
	defer resp.Body.Close()

	// 检查上游 HTTP 状态码
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		errMsg := fmt.Sprintf("UPSTREAM ERROR (HTTP %d): %s", resp.StatusCode, string(raw))
		fmt.Println(errMsg)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		w.Write(raw)
		return
	}

	// 设置 SSE 响应头
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("x-request-id", generateMsgID())
	w.WriteHeader(http.StatusOK)

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", 500)
		return
	}

	msgID := "msg_" + generateMsgID()
	// 先以估算值兜底：上游返回 usage 后会被真实值覆盖
	inputTokens := estimatedInputTokens
	outputTokens := 0
	cachedTokens := 0 // 缓存命中 token 数（OpenAI 规范：usage.prompt_tokens_details.cached_tokens）
	msgStarted := false
	streamClosed := false        // 是否已发送 message_stop（防止重复收尾）
	var fullText strings.Builder // 累积输出文本，用于上游未返回 usage 时的输出估算
	// 末日循环保护：去重状态（相邻块 + 全文尾部 + 连续重复熔断）
	dlpEnabled := cfg.DoomLoopProtection.Enable
	lastContent := ""
	dupCount := 0
	dlpTripped := false // 连续重复熔断已触发（强制收尾后不再转发任何内容）
	// 末日循环保护：思考标签消毒跨块配对状态（配对的 <thinking>...</thinking> 可能
	// 被拆到多个块，逐块独立统计会误伤；用状态机跨块精确配对，只替换裸标签）
	ttState := &thinkTagState{}
	ttCleaned := false // 本轮流式是否替换过裸标签（收尾时汇总为一条日志）
	// 获取输出 token：上游未返回时本地估算兜底（保证客户端上下文窗口占用显示不为 0）
	getOutputTokens := func() int {
		if outputTokens > 0 {
			return outputTokens
		}
		est := estimateTokens(fullText.String())
		markTokenSource(r, tokenSrcEstimate)
		logTokenUsage("估算", inputTokens, est, cachedTokens)
		return est
	}
	// 构造 message_delta 的 usage（Anthropic 规范：cache_read_input_tokens 未命中时省略）
	deltaUsage := func() map[string]interface{} {
		u := map[string]interface{}{
			"output_tokens": getOutputTokens(),
		}
		if cachedTokens > 0 {
			u["cache_read_input_tokens"] = cachedTokens
		}
		return u
	}

	// 内容块跟踪：0=text, 1=tool_use...
	type anthropicBlock struct {
		index       int
		blockType   string // "text" or "tool_use"
		started     bool
		toolUseID   string
		toolUseName string
		accIndex    int // 对应 accToolCalls 累积器下标（-1 = 文本块），用于防重复开块
	}
	var blocks []*anthropicBlock
	currentBlockIndex := 0

	// 流式 tool_calls 累积器（用于 tool_use 块）
	type accToolCall struct {
		id      string
		name    string
		argsBld strings.Builder
	}
	var accToolCalls []*accToolCall

	reader := bufio.NewReader(resp.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}

		line = strings.TrimSpace(line)
		if line == "" || line == "data: [DONE]" {
			if line == "data: [DONE]" {
				break
			}
			continue
		}

		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		dataStr := strings.TrimPrefix(line, "data: ")

		// 用 rawDelta 解析保留所有字段
		var rawDelta struct {
			Choices []struct {
				Index        int             `json:"index"`
				Delta        json.RawMessage `json:"delta"`
				FinishReason *string         `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
				// 缓存命中 token 数（OpenAI 规范：usage.prompt_tokens_details.cached_tokens）
				PromptTokensDetails *struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details,omitempty"`
				// DeepSeek 官方 API 缓存命中字段
				PromptCacheHitTokens int `json:"prompt_cache_hit_tokens,omitempty"`
				// Anthropic 规范缓存命中字段
				CacheReadInputTokens int `json:"cache_read_input_tokens,omitempty"`
			} `json:"usage,omitempty"`
		}
		if err := json.Unmarshal([]byte(dataStr), &rawDelta); err != nil {
			continue
		}

		// 提取 usage
		if rawDelta.Usage != nil {
			if rawDelta.Usage.PromptTokens > 0 {
				inputTokens = rawDelta.Usage.PromptTokens
			}
			if rawDelta.Usage.CompletionTokens > 0 {
				outputTokens = rawDelta.Usage.CompletionTokens
			}
			// 提取缓存命中 token 数（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
			if rawDelta.Usage.PromptTokensDetails != nil && rawDelta.Usage.PromptTokensDetails.CachedTokens > 0 {
				cachedTokens = rawDelta.Usage.PromptTokensDetails.CachedTokens
			} else if rawDelta.Usage.PromptCacheHitTokens > 0 {
				cachedTokens = rawDelta.Usage.PromptCacheHitTokens
			} else if rawDelta.Usage.CacheReadInputTokens > 0 {
				cachedTokens = rawDelta.Usage.CacheReadInputTokens
			}
			markTokenSource(r, tokenSrcUpstream)
			logTokenUsage("上游", inputTokens, outputTokens, cachedTokens)
		}

		if len(rawDelta.Choices) == 0 {
			continue
		}

		choice := rawDelta.Choices[0]
		finishReason := choice.FinishReason

		// 解析 delta 为通用 map
		deltaContent := ""
		var deltaToolCalls []interface{}
		if len(choice.Delta) > 0 {
			var deltaMap map[string]interface{}
			if err := json.Unmarshal(choice.Delta, &deltaMap); err == nil {
				if c, ok := deltaMap["content"].(string); ok {
					deltaContent = c
				}
				if tcRaw, ok := deltaMap["tool_calls"]; ok {
					if tcList, ok := tcRaw.([]interface{}); ok {
						deltaToolCalls = tcList
					}
				}
			}
		}

		// --- 发送 message_start（首次） ---
		if !msgStarted {
			msgStarted = true
			startUsage := map[string]interface{}{
				"input_tokens":  inputTokens,
				"output_tokens": 0,
			}
			// Anthropic 规范：usage.cache_read_input_tokens 为缓存命中 token 数（未命中时省略）
			if cachedTokens > 0 {
				startUsage["cache_read_input_tokens"] = cachedTokens
			}
			sendSSEEvent(w, flusher, "message_start", map[string]interface{}{
				"type": "message_start",
				"message": map[string]interface{}{
					"id":            msgID,
					"type":          "message",
					"role":          "assistant",
					"content":       []interface{}{},
					"model":         areq.Model,
					"stop_reason":   nil,
					"stop_sequence": nil,
					"usage":         startUsage,
				},
			})
		}

		// --- 处理 tool_calls delta ---
		for _, tc := range deltaToolCalls {
			tcMap, ok := tc.(map[string]interface{})
			if !ok {
				continue
			}
			idx := 0
			if idxF, ok := tcMap["index"].(float64); ok {
				idx = int(idxF)
			}
			// 扩展累积器
			for len(accToolCalls) <= idx {
				accToolCalls = append(accToolCalls, &accToolCall{})
			}
			if accToolCalls[idx] == nil {
				accToolCalls[idx] = &accToolCall{}
			}
			if id, ok := tcMap["id"].(string); ok && id != "" {
				accToolCalls[idx].id = id
			}
			if funcRaw, ok := tcMap["function"].(map[string]interface{}); ok {
				if name, ok := funcRaw["name"].(string); ok && name != "" {
					accToolCalls[idx].name = name
				}
				if args, ok := funcRaw["arguments"].(string); ok && args != "" {
					accToolCalls[idx].argsBld.WriteString(args)
				}
			}
		}

		// --- 发送适当的 content_block 事件 ---
		// 收尾后抑制：message_stop 已发出，后续 chunk（如 usage-only 残留 delta）
		// 不得再发内容事件，否则破坏 SSE 事件顺序导致客户端解析混乱
		if streamClosed {
			continue
		}

		// 文本内容 delta
		if deltaContent != "" {
			// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
			// 在去重前处理：上游泄漏的裸思考标签替换为安全文本，防止脏历史进入客户端；
			// 跨块配对状态机保证配对的 <thinking>...</thinking> 被拆块时不误伤
			if thinkTagResponseEnabled() {
				if s, ok := sanitizeThinkTagsInc(ttState, deltaContent); ok {
					deltaContent = s
					ttCleaned = true
					markProtection(r, rtProtThinkTagResp)
				}
			}
			// 末日循环保护：内容去重 + 连续重复熔断
			if dlpEnabled && !dlpTripped {
				var tripped bool
				var reason string
				deltaContent, tripped, reason = dedupStreamContent(deltaContent, &fullText, &lastContent, &dupCount)
				switch reason {
				case "adjacent":
					markProtection(r, rtProtDedupSkip)
				case "tail":
					markProtection(r, rtProtDedupTail)
				case "trip":
					markProtection(r, rtProtDedupTrip)
				}
				if tripped {
					dlpTripped = true
					// 标记跨请求提醒（C 方案）：下一轮请求注入警告，让 AI 停止复读
					markRepeatWarning(clientSessionKey(r) + "|" + areq.Model)
					break // 强制收尾，不再等待上游
				}
			}
			if deltaContent == "" {
				continue // 内容被去重跳过，本块不再发任何内容事件
			}
			fullText.WriteString(deltaContent)
			// 检查当前是否需要新开一个 text block
			if len(blocks) == 0 || blocks[len(blocks)-1].blockType != "text" {
				blocks = append(blocks, &anthropicBlock{
					index:     currentBlockIndex,
					blockType: "text",
					accIndex:  -1,
				})
				currentBlockIndex++
			}
			textBlock := blocks[len(blocks)-1]

			if !textBlock.started {
				textBlock.started = true
				sendSSEEvent(w, flusher, "content_block_start", map[string]interface{}{
					"type":  "content_block_start",
					"index": textBlock.index,
					"content_block": map[string]interface{}{
						"type": "text",
						"text": "",
					},
				})
			}

			sendSSEEvent(w, flusher, "content_block_delta", map[string]interface{}{
				"type":  "content_block_delta",
				"index": textBlock.index,
				"delta": map[string]string{
					"type": "text_delta",
					"text": deltaContent,
				},
			})
		}

		// 检查是否有 tool_calls 累积器更新需要发送 tool_use 块开始
		for i, atc := range accToolCalls {
			if atc == nil || (atc.id == "" && atc.name == "") {
				continue
			}
			// 检查是否已经为此 tool_call 创建了块（按累积器下标精确匹配，防止重复开块）
			existingBlock := false
			for _, b := range blocks {
				if b.blockType == "tool_use" && b.accIndex == i {
					existingBlock = true
					break
				}
			}
			if existingBlock {
				continue
			}

			// 新开 tool_use 块
			useID := atc.id
			useName := atc.name
			if useID == "" {
				useID = fmt.Sprintf("toolu_%d", i)
			}
			blocks = append(blocks, &anthropicBlock{
				index:       currentBlockIndex,
				blockType:   "tool_use",
				toolUseID:   useID,
				toolUseName: useName,
				accIndex:    i,
				started:     true,
			})
			currentBlockIndex++

			sendSSEEvent(w, flusher, "content_block_start", map[string]interface{}{
				"type":  "content_block_start",
				"index": blocks[len(blocks)-1].index,
				"content_block": map[string]interface{}{
					"type":  "tool_use",
					"id":    useID,
					"name":  useName,
					"input": map[string]interface{}{},
				},
			})
		}

		// 发送 tool_use 的 input_json_delta
		// 注意：不能要求 atc.id != "" —— 部分上游流式 delta 不带 id，
		// 此时按累积器索引匹配对应 block（block.accIndex 记录了创建时的累积器下标）
		for i, atc := range accToolCalls {
			if atc == nil || atc.argsBld.Len() == 0 {
				continue
			}
			// 找到对应的 block
			for _, b := range blocks {
				if b.blockType == "tool_use" && b.accIndex == i {
					sendSSEEvent(w, flusher, "content_block_delta", map[string]interface{}{
						"type":  "content_block_delta",
						"index": b.index,
						"delta": map[string]interface{}{
							"type":         "input_json_delta",
							"partial_json": atc.argsBld.String(),
						},
					})
					// 清空已发送的部分
					atc.argsBld.Reset()
					break
				}
			}
		}

		// --- 结束标记 ---
		// 注意：部分上游流式输出 tool_calls 后 finish_reason 返回 "stop" 或缺失，
		// 若仅在 finishReason != nil 时收尾，流正常结束（EOF）但从未收到 finish_reason
		// 会导致 message_stop 永远不发 → 客户端挂起/重试 → 死循环。
		// 收到 finish_reason 时立即收尾；流结束后（循环外）若尚未收尾则强制收尾。
		if finishReason != nil && !streamClosed {
			streamClosed = true
			// 发送所有已开始块的 content_block_stop
			for _, b := range blocks {
				if b.started {
					sendSSEEvent(w, flusher, "content_block_stop", map[string]interface{}{
						"type":  "content_block_stop",
						"index": b.index,
					})
					b.started = false
				}
			}
			stopReason := toAnthropicStopReason(*finishReason)
			// 与非流式 convertOpenAIToAnthropic 保持一致：已发送 tool_use 块时
			// 强制 stop_reason="tool_use"。部分上游（qwen3 中转）返回 tool_calls
			// 却给 finish_reason=stop，客户端会误判"模型没调用工具"而重试 → 死循环
			if stopReason != "tool_use" {
				for _, atc := range accToolCalls {
					if atc != nil && (atc.id != "" || atc.name != "") {
						stopReason = "tool_use"
						break
					}
				}
			}
			sendSSEEvent(w, flusher, "message_delta", map[string]interface{}{
				"type": "message_delta",
				"delta": map[string]interface{}{
					"stop_reason":   stopReason,
					"stop_sequence": nil,
				},
				"usage": deltaUsage(),
			})
			sendSSEEvent(w, flusher, "message_stop", map[string]interface{}{
				"type": "message_stop",
			})
		}
	}

	// 流结束兜底：上游从未给 finish_reason（EOF/[DONE] 直接结束）时强制收尾，
	// 有 tool_use 块则按 tool_use 收尾，否则按 end_turn
	if msgStarted && !streamClosed {
		streamClosed = true
		for _, b := range blocks {
			if b.started {
				sendSSEEvent(w, flusher, "content_block_stop", map[string]interface{}{
					"type":  "content_block_stop",
					"index": b.index,
				})
				b.started = false
			}
		}
		stopReason := "end_turn"
		for _, atc := range accToolCalls {
			if atc != nil && (atc.id != "" || atc.name != "") {
				stopReason = "tool_use"
				break
			}
		}
		sendSSEEvent(w, flusher, "message_delta", map[string]interface{}{
			"type": "message_delta",
			"delta": map[string]interface{}{
				"stop_reason":   stopReason,
				"stop_sequence": nil,
			},
			"usage": deltaUsage(),
		})
		sendSSEEvent(w, flusher, "message_stop", map[string]interface{}{
			"type": "message_stop",
		})
	}

	// 零 chunk 兜底：上游返回 200 但一个 delta 都没发（空响应/网关异常），
	// 若什么都不发客户端会挂起并重试 → 死循环。补发一个完整的空消息。
	if !msgStarted {
		startUsage := map[string]interface{}{
			"input_tokens":  inputTokens,
			"output_tokens": 0,
		}
		// Anthropic 规范：usage.cache_read_input_tokens 为缓存命中 token 数（未命中时省略）
		if cachedTokens > 0 {
			startUsage["cache_read_input_tokens"] = cachedTokens
		}
		sendSSEEvent(w, flusher, "message_start", map[string]interface{}{
			"type": "message_start",
			"message": map[string]interface{}{
				"id":            msgID,
				"type":          "message",
				"role":          "assistant",
				"content":       []interface{}{},
				"model":         areq.Model,
				"stop_reason":   "end_turn",
				"stop_sequence": nil,
				"usage":         startUsage,
			},
		})
		sendSSEEvent(w, flusher, "message_delta", map[string]interface{}{
			"type": "message_delta",
			"delta": map[string]interface{}{
				"stop_reason":   "end_turn",
				"stop_sequence": nil,
			},
			"usage": deltaUsage(),
		})
		sendSSEEvent(w, flusher, "message_stop", map[string]interface{}{
			"type": "message_stop",
		})
		fmt.Println("⚠️ Anthropic 流式：上游零 chunk 响应，已补发空消息")
	}

	// 末日循环保护：思考标签消毒汇总（每轮一条日志，避免逐块刷屏）
	if ttCleaned {
		fmt.Printf("🛡️ 思考标签消毒: 本轮流式响应已替换裸思考标签为安全文本 ([THINK-START]/[THINK-END])\n")
	}

	// 末日循环保护：流式跨请求复读检测（收尾时对比上一轮全文）
	if dlpEnabled && fullText.Len() > 0 {
		if checkStreamRepeat(fullText.String(), reqSignature(openaiBody), clientSessionKey(r)+"|"+areq.Model) {
			markProtection(r, rtProtRepeatCross)
		}
	}

	flusher.Flush()
}

// --- 转换辅助函数 ---

// 发送 SSE 事件
func sendSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, data interface{}) {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return
	}
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, string(jsonData))
	flusher.Flush()
}

// 生成随机消息 ID
func generateMsgID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return fmt.Sprintf("%x", b)
}

// 提取 Anthropic 消息中的文本内容
func extractAnthropicContent(content interface{}) string {
	switch v := content.(type) {
	case string:
		return v
	case []interface{}:
		var parts []string
		for _, block := range v {
			blockMap, ok := block.(map[string]interface{})
			if !ok {
				continue
			}
			if t, _ := blockMap["type"].(string); t == "text" {
				if text, ok := blockMap["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return fmt.Sprintf("%v", v)
	}
}

// convertAnthropicContentToOpenAI 将 Anthropic 消息内容（含图片/工具块）转为 OpenAI 格式
// Anthropic 图片格式: {"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"base64..."}}
// OpenAI 图片格式: {"type":"image_url","image_url":{"url":"data:image/jpeg;base64,..."}}
// 工具块转换（Agent 工具调用闭环的关键，缺失会导致模型收不到工具结果而反复重试 → 死循环）：
//
//	assistant 的 tool_use 块 → OpenAI assistant.tool_calls
//	user 的 tool_result 块   → OpenAI role:"tool" 消息（tool_call_id + content）
func convertAnthropicContentToOpenAI(content interface{}) interface{} {
	switch v := content.(type) {
	case string:
		return v
	case []interface{}:
		// 检查是否包含图片块
		hasImage := false
		for _, block := range v {
			if blockMap, ok := block.(map[string]interface{}); ok {
				if t, _ := blockMap["type"].(string); t == "image" {
					hasImage = true
					break
				}
			}
		}
		// 没有图片，直接提取文本
		if !hasImage {
			var parts []string
			for _, block := range v {
				if blockMap, ok := block.(map[string]interface{}); ok {
					if t, _ := blockMap["type"].(string); t == "text" {
						if text, ok := blockMap["text"].(string); ok {
							parts = append(parts, text)
						}
					}
				}
			}
			return strings.Join(parts, "\n")
		}
		// 有图片，构建 OpenAI content 数组
		var contentArray []interface{}
		for _, block := range v {
			if blockMap, ok := block.(map[string]interface{}); ok {
				switch blockMap["type"] {
				case "text":
					if text, ok := blockMap["text"].(string); ok && text != "" {
						contentArray = append(contentArray, map[string]interface{}{
							"type": "text",
							"text": text,
						})
					}
				case "image":
					if source, ok := blockMap["source"].(map[string]interface{}); ok {
						mediaType, _ := source["media_type"].(string)
						if mediaType == "" {
							data, _ := source["data"].(string)
							mediaType = detectImageMIME(data)
						}
						data, _ := source["data"].(string)
						if data != "" {
							contentArray = append(contentArray, map[string]interface{}{
								"type": "image_url",
								"image_url": map[string]interface{}{
									"url": "data:" + mediaType + ";base64," + data,
								},
							})
						}
					}
				}
			}
		}
		if len(contentArray) > 0 {
			return contentArray
		}
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}

// 转换 Anthropic 请求 → OpenAI 请求
// extractSystemText 从 Anthropic system 字段提取文本（支持 string 和 []{type, text} 两种格式）
func extractSystemText(system interface{}) string {
	if system == nil {
		return ""
	}
	switch v := system.(type) {
	case string:
		return v
	case []interface{}:
		var parts []string
		for _, block := range v {
			if blockMap, ok := block.(map[string]interface{}); ok {
				if t, _ := blockMap["type"].(string); t == "text" {
					if text, ok := blockMap["text"].(string); ok {
						parts = append(parts, text)
					}
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func convertAnthropicToOpenAI(areq *AnthropicReq) ([]byte, error) {
	var messages []map[string]interface{}

	// system 消息放最前面（支持 string 或数组格式）
	systemText := extractSystemText(areq.System)
	if systemText != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": systemText,
		})
	}

	// 转换每条消息（含图片/工具块处理）
	// pendingToolUseIDs 必须在消息循环外声明：Anthropic 协议中 tool_result 块
	// 总在下一条 user 消息里，跨消息才能消费前面 assistant.tool_use 声明的 id
	var pendingToolUseIDs []string
	for _, msg := range areq.Messages {
		content := convertAnthropicContentToOpenAI(msg.Content)

		// 处理工具调用闭环：
		// 1) assistant 消息含 tool_use 块 → 转为 OpenAI tool_calls
		// 2) user 消息含 tool_result 块 → 拆为 role:"tool" 消息（OpenAI 要求 tool 结果独立成条）
		if blocks, ok := msg.Content.([]interface{}); ok {
			var toolUses []map[string]interface{}    // assistant.tool_calls
			var toolResults []map[string]interface{} // role:"tool" 消息
			var textParts []string

			for _, block := range blocks {
				blockMap, ok := block.(map[string]interface{})
				if !ok {
					continue
				}
				switch blockMap["type"] {
				case "tool_use":
					tcID, _ := blockMap["id"].(string)
					name, _ := blockMap["name"].(string)
					// input 是对象，序列化为 JSON 字符串（OpenAI 格式）
					argsBytes, _ := json.Marshal(blockMap["input"])
					toolUses = append(toolUses, map[string]interface{}{
						"id":   tcID,
						"type": "function",
						"function": map[string]interface{}{
							"name":      name,
							"arguments": string(argsBytes),
						},
					})
					// 记录 id 供后续 tool_result 兜底配对（Anthropic 客户端可能省略 id）
					if tcID != "" {
						pendingToolUseIDs = append(pendingToolUseIDs, tcID)
					}
				case "tool_result":
					tcID, _ := blockMap["tool_use_id"].(string)
					// content 可能是 string 或 [{type:"text",text:...}] 数组
					resultText := extractAnthropicContent(blockMap["content"])
					// tool_use_id 缺失时按顺序消费前面 tool_use 声明的 id（兜底配对）
					if tcID == "" && len(pendingToolUseIDs) > 0 {
						tcID = pendingToolUseIDs[0]
						pendingToolUseIDs = pendingToolUseIDs[1:]
					}
					toolResults = append(toolResults, map[string]interface{}{
						"role":         "tool",
						"tool_call_id": tcID,
						"content":      resultText,
					})
				case "text":
					if text, ok := blockMap["text"].(string); ok && text != "" {
						textParts = append(textParts, text)
					}
				}
			}

			// user 消息含 tool_result → 输出 tool 消息（可附带同条消息里的文本）
			if len(toolResults) > 0 {
				for _, tr := range toolResults {
					messages = append(messages, tr)
				}
				if len(textParts) > 0 {
					messages = append(messages, map[string]interface{}{
						"role":    msg.Role,
						"content": strings.Join(textParts, "\n"),
					})
				}
				continue
			}

			// assistant 消息含 tool_use → 转为 tool_calls 格式
			if len(toolUses) > 0 {
				am := map[string]interface{}{
					"role":       "assistant",
					"content":    content,
					"tool_calls": toolUses,
				}
				messages = append(messages, am)
				continue
			}
		}

		messages = append(messages, map[string]interface{}{
			"role":    msg.Role,
			"content": content,
		})
	}

	payload := map[string]interface{}{
		"model":    areq.Model,
		"messages": messages,
		"stream":   areq.Stream,
	}

	if areq.MaxTokens > 0 {
		payload["max_tokens"] = areq.MaxTokens
	}
	if areq.Temperature != nil {
		payload["temperature"] = *areq.Temperature
	}
	if areq.TopP != nil {
		payload["top_p"] = *areq.TopP
	}
	if len(areq.StopSequences) > 0 {
		payload["stop"] = areq.StopSequences
	}
	if len(areq.Tools) > 0 {
		payload["tools"] = areq.Tools
	}
	if areq.ToolChoice != nil {
		payload["tool_choice"] = areq.ToolChoice
	}

	return json.Marshal(payload)
}

// 转换 OpenAI 响应 → Anthropic 响应
// reqBody 为转换后的 OpenAI 请求体：上游未返回 usage 时用于本地估算输入 token
// r 用于保护标记（思考标签消毒触发时记录到实时请求）
func convertOpenAIToAnthropic(r *http.Request, raw []byte, model string, reqBody []byte) ([]byte, error) {
	var upstreamResp map[string]interface{}
	if err := json.Unmarshal(raw, &upstreamResp); err != nil {
		return nil, err
	}

	// 提取 choices[0]
	choices, _ := upstreamResp["choices"].([]interface{})
	finishReason := "end_turn"
	textContent := ""
	var toolUseBlocks []map[string]interface{}
	inputTokens := 0
	outputTokens := 0

	if len(choices) > 0 {
		choice, _ := choices[0].(map[string]interface{})
		if msg, ok := choice["message"].(map[string]interface{}); ok {
			// 提取文本内容
			if c, ok := msg["content"].(string); ok {
				textContent = c
			}

			// 末日循环保护：思考标签消毒（ollama cloud 死循环根因防护）
			// 上游泄漏的裸思考标签在 Anthropic 转换前替换为安全文本
			if thinkTagResponseEnabled() && textContent != "" {
				if s, ok := sanitizeThinkTags(textContent); ok {
					fmt.Printf("🛡️ 思考标签消毒: Anthropic 响应含裸思考标签，已替换为安全文本 ([THINK-START]/[THINK-END])\n")
					textContent = s
					markProtection(r, rtProtThinkTagResp)
				}
			}

			// 提取 tool_calls → 转为 Anthropic tool_use 内容块
			if tcRaw, ok := msg["tool_calls"]; ok {
				if tcList, ok := tcRaw.([]interface{}); ok {
					tcSeq := 0
					for _, tc := range tcList {
						if tcMap, ok := tc.(map[string]interface{}); ok {
							toolUseID, _ := tcMap["id"].(string)
							// id 缺失时生成兜底 id（Anthropic 客户端要求 tool_use.id 与
							// tool_result.tool_use_id 配对，空 id 会导致死循环）
							if toolUseID == "" {
								tcSeq++
								toolUseID = "toolu_" + generateMsgID() + fmt.Sprintf("_%d", tcSeq)
							}
							if funcRaw, ok := tcMap["function"].(map[string]interface{}); ok {
								name, _ := funcRaw["name"].(string)
								var input interface{} = funcRaw["arguments"]
								// arguments 可能是 JSON 字符串，要反序列化为对象
								if argsStr, ok := funcRaw["arguments"].(string); ok {
									var argsObj interface{}
									if err := json.Unmarshal([]byte(argsStr), &argsObj); err == nil {
										input = argsObj
									}
								}
								toolUseBlocks = append(toolUseBlocks, map[string]interface{}{
									"type":  "tool_use",
									"id":    toolUseID,
									"name":  name,
									"input": input,
								})
							}
						}
					}
				}
			}
		}

		// 提取 finish_reason
		if fr, ok := choice["finish_reason"].(string); ok && fr != "" {
			finishReason = toAnthropicStopReason(fr)
		}
	}

	// 有 tool_use 块但 finish_reason 不是 tool_use 时强制修正：
	// 部分上游（qwen3 中转等）返回 tool_calls 却给 finish_reason=stop，
	// 客户端会误以为模型没调用工具而重试 → 死循环
	if len(toolUseBlocks) > 0 && finishReason != "tool_use" {
		finishReason = "tool_use"
	}

	// 提取 usage
	cachedTokens := 0
	if usage, ok := upstreamResp["usage"].(map[string]interface{}); ok {
		if pt, ok := usage["prompt_tokens"].(float64); ok {
			inputTokens = int(pt)
		}
		if ct, ok := usage["completion_tokens"].(float64); ok {
			outputTokens = int(ct)
		}
		// 缓存命中（兼容 OpenAI / DeepSeek / Anthropic 多种规范字段）
		cachedTokens = extractCachedTokens(usage)
		markTokenSource(r, tokenSrcUpstream)
		// 上游返回了 usage：打印完整 token 明细（含缓存命中数）
		logTokenUsage("上游", inputTokens, outputTokens, cachedTokens)
	}

	// 上游未返回 usage（部分中转不返回）时本地估算兜底，
	// 保证 Anthropic 客户端（VS Code）上下文窗口占用显示不为 0
	if inputTokens <= 0 || outputTokens <= 0 {
		if inputTokens <= 0 {
			var reqMeta struct {
				Messages []interface{} `json:"messages"`
			}
			json.Unmarshal(reqBody, &reqMeta)
			inputTokens = estimatePromptTokens(reqMeta.Messages)
		}
		if outputTokens <= 0 {
			outputTokens = estimateTokens(textContent)
		}
		markTokenSource(r, tokenSrcEstimate)
		logTokenUsage("估算", inputTokens, outputTokens, cachedTokens)
	}

	id := "msg_" + generateMsgID()
	if idStr, ok := upstreamResp["id"].(string); ok && idStr != "" {
		id = idStr
	}

	// 构建 content 数组：文本块 + tool_use 块
	var contentBlocks []interface{}
	if textContent != "" {
		contentBlocks = append(contentBlocks, map[string]interface{}{
			"type": "text",
			"text": textContent,
		})
	}
	for _, tb := range toolUseBlocks {
		contentBlocks = append(contentBlocks, tb)
	}
	if len(contentBlocks) == 0 {
		contentBlocks = []interface{}{}
	}

	ar := map[string]interface{}{
		"id":            id,
		"type":          "message",
		"role":          "assistant",
		"content":       contentBlocks,
		"model":         model,
		"stop_reason":   finishReason,
		"stop_sequence": nil,
		"usage": map[string]interface{}{
			"input_tokens":  inputTokens,
			"output_tokens": outputTokens,
		},
	}
	// Anthropic 规范：usage.cache_read_input_tokens 为缓存命中 token 数（未命中时省略）
	if cachedTokens > 0 {
		ar["usage"].(map[string]interface{})["cache_read_input_tokens"] = cachedTokens
	}

	return json.Marshal(ar)
}

// OpenAI finish_reason → Anthropic stop_reason 映射
func toAnthropicStopReason(fr string) string {
	switch fr {
	case "stop":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	case "content_filter":
		return "end_turn"
	default:
		return "end_turn"
	}
}

// -------------------- OpenAI API: /v1/models --------------------
func openaiModels(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequestWithContext(r.Context(), "GET", cfg.OpenAIBase+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	fmt.Printf("UPSTREAM MODELS [%s]: %s\n", time.Now().Format("15:04:05"), string(raw))

	// 补 Anthropic 兼容字段（type / display_name / created_at / has_more 等）
	raw = enhanceModelsListCompat(raw)

	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

// modelCreatedAt 本地模型对象的 created / created_at 时间基准。
//
// 为什么固定在进程内：OpenAI 规范里 created 表示模型「最后修改时间」，
// 若每次请求都返回 time.Now()，客户端可能误判模型发生变化而反复刷新模型列表。
// 进程内固定一个值既稳定又无需额外请求上游。
var modelCreatedAt = time.Now()

// enhanceModelsListCompat 给上游模型列表补充 Anthropic 兼容字段。
//
// 为什么需要：/v1/models 这个路径同时被 OpenAI 与 Anthropic 两套客户端使用，
// 但两者期望的响应字段不同：
//   - OpenAI   ：{object:"list", data:[{id, object:"model", created, owned_by}]}
//   - Anthropic：{data:[{type:"model", id, display_name, created_at}], has_more, first_id, last_id}
//
// 上游一般只返回 OpenAI 格式，Anthropic 客户端（Claude Code / anthropic-sdk）
// 拿不到 type / display_name / created_at / has_more 时会解析失败。
//
// 这里只「补字段」不「删字段」：OpenAI 客户端会忽略未知字段，
// 因此一份超集响应可以同时满足两套客户端。解析失败时原样返回（绝不破坏透传）。
func enhanceModelsListCompat(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	var top map[string]interface{}
	if json.Unmarshal(raw, &top) != nil {
		return raw
	}
	data, ok := top["data"].([]interface{})
	if !ok {
		return raw
	}

	nowRFC := modelCreatedAt.UTC().Format(time.RFC3339)
	firstID, lastID := "", ""
	touched := false
	for _, item := range data {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		if _, has := m["object"]; !has {
			m["object"] = "model"
			touched = true
		}
		if _, has := m["type"]; !has {
			m["type"] = "model"
			touched = true
		}
		if _, has := m["display_name"]; !has {
			m["display_name"] = id
			touched = true
		}
		if _, has := m["created_at"]; !has {
			m["created_at"] = nowRFC
			touched = true
		}
		if firstID == "" {
			firstID = id
		}
		lastID = id
	}
	if _, has := top["has_more"]; !has {
		top["has_more"] = false
		touched = true
	}
	if _, has := top["first_id"]; !has {
		if firstID == "" {
			top["first_id"] = nil
		} else {
			top["first_id"] = firstID
		}
		touched = true
	}
	if _, has := top["last_id"]; !has {
		if lastID == "" {
			top["last_id"] = nil
		} else {
			top["last_id"] = lastID
		}
		touched = true
	}
	if !touched {
		return raw
	}

	// 用 Encoder + SetEscapeHTML(false)，避免中文/特殊字符被转义得面目全非
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(top); err != nil {
		return raw
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// -------------------- OpenAI API: /v1/models/{model} --------------------
// OpenAI 规范的「查询单个模型」接口（GET /v1/models/{model}）。
//
// 为什么必须本地实现：部分客户端（Visual Studio 2026 的 BYOM 等）除了 GET /v1/models
// 拉列表之外，还会单独查询某个模型的详情。早期版本没有这条路由 → 落到 default 分支
// 原样转发上游，而 OPENAI_BASE 通常已经以 /v1 结尾，拼出来变成 /v1/v1/models/xxx，
// 上游直接报 Invalid URL (GET /v1/v1/models/xxx)。
//
// 这里不依赖上游是否支持该端点：本地按模型元数据构建标准 OpenAI Model 对象，
// 并附带上下文长度 / 最大输出 / 能力列表等扩展字段（对不认识它们的客户端无害）。
func openaiModelGet(w http.ResponseWriter, r *http.Request, modelParam string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	modelID := strings.TrimSpace(modelParam)
	if modelID == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]interface{}{
				"message": "缺少模型 ID：GET /v1/models/{model}",
				"type":    "invalid_request_error",
				"param":   "model",
				"code":    "invalid_model",
			},
		})
		return
	}

	// 元数据查询用上游真实模型 ID（剥离显示前缀/后缀 + 反查别名），
	// 响应里的 id 仍回客户端请求时用的名字，与 /v1/models 列表保持一致。
	upstreamID := displayNameToUpstreamID(modelID)
	ctxLen, maxOut := getModelMetaFor(upstreamID)
	caps := getModelCapabilities(upstreamID)
	hasVision := hasCapability(caps, "vision")
	hasTools := hasCapability(caps, "tools")

	out := map[string]interface{}{
		"id": modelID,
		// OpenAI 规范字段
		"object":   "model",
		"created":  modelCreatedAt.Unix(),
		"owned_by": "library", // 与 Ollama 官方口径一致（Ollama 默认返回 library）
		// Anthropic 规范字段：同一路径 /v1/models/{model} 也被 Anthropic 客户端使用
		// （Claude Code / anthropic-sdk 读取 type / display_name / created_at）
		"type":         "model",
		"display_name": modelID,
		"created_at":   modelCreatedAt.UTC().Format(time.RFC3339),
		// 扩展字段：上下文长度与输出上限（VS2026 / 部分客户端会读取）
		"context_length":        ctxLen,
		"context_window":        ctxLen,
		"prompt_tokens":         ctxLen,
		"completion_tokens":     ctxLen,
		"total_tokens":          ctxLen,
		"max_input_tokens":      ctxLen,
		"max_output_tokens":     maxOut,
		"max_completion_tokens": maxOut,
		"num_ctx":               ctxLen,
		"capabilities":          caps,
		// 扁平键：部分客户端按字面 key 取值
		"capabilities.supports.vision":    hasVision,
		"capabilities.supports.tools":     hasTools,
		"capabilities.supports.reasoning": true,
		"supports_vision":                 hasVision,
		"supports_tools":                  hasTools,
		"supports_reasoning":              true,
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		return
	}
	json.NewEncoder(w).Encode(out)
}

// displayNameToUpstreamID 把客户端使用的显示名还原为上游真实模型 ID：
// 先剥离 OpenAI_Prefix / OpenAI_Suffix，再按 ModelAlias 反查（别名 → 上游 ID）。
// 用于本地查询模型元数据（ModelDetailedSettings / 上游 /v1/models 都以上游 ID 为键）。
func displayNameToUpstreamID(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	clean := name
	if cfg.OpenAIPrefix != "" {
		clean = strings.TrimPrefix(clean, cfg.OpenAIPrefix)
	}
	if cfg.OpenAISuffix != "" {
		clean = strings.TrimSuffix(clean, cfg.OpenAISuffix)
	}
	clean = strings.TrimSpace(clean)
	// 别名反查：ModelAlias 的 key 是上游模型 ID，value 是显示名称
	for upstreamID, alias := range cfg.ModelAlias {
		if a := strings.TrimSpace(alias); a != "" && a == clean {
			return upstreamID
		}
	}
	if clean != "" {
		return clean
	}
	return name
}

// joinUpstreamURL 拼接上游地址，避免版本前缀重复。
// 典型场景：OPENAI_BASE = "https://api.xxx.com/v1" 时，客户端请求 /v1/models/xxx 若直接
// 拼成 base+path，会得到 /v1/v1/models/xxx 而被上游判为 Invalid URL。
func joinUpstreamURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if path == "" {
		return base
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	// base 已以 /v1 结尾 → 去掉 path 的 /v1 前缀（大小写不敏感）
	if strings.HasSuffix(strings.ToLower(base), "/v1") && strings.HasPrefix(strings.ToLower(path), "/v1/") {
		path = path[len("/v1"):]
	}
	return base + path
}

func ollamaVersion(w http.ResponseWriter, r *http.Request) {
	out := map[string]string{
		"version": "0.24.0.0", // VS 只要看到这个字段就会通过
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
	if cfg.Log_Responses {
		fmt.Println("响应内容:", out)
	}
}

func openaiModelsLegacy(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequestWithContext(r.Context(), "GET", cfg.OpenAIBase+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	fmt.Printf("UPSTREAM LEGACY MODELS [%s]: %s\n", time.Now().Format("15:04:05"), string(raw))

	// 同样补 Anthropic 兼容字段，旧路径也可能被 Anthropic 客户端使用
	raw = enhanceModelsListCompat(raw)

	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

// -------------------- Ollama API: /api/tags --------------------
func ollamaTags(w http.ResponseWriter, r *http.Request) {
	req, _ := http.NewRequest("GET", cfg.OpenAIBase+"/models", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)

	client := &http.Client{Transport: getSharedTransport()}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "upstream error", 500)
		return
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)

	// 先用通用 map 解析上游模型列表，捕获所有可能字段用于提取上下文
	var upstreamModels struct {
		Data []map[string]interface{} `json:"data"`
	}
	json.Unmarshal(raw, &upstreamModels)

	// 从上游获取模型元数据（上下文长度等）
	modelMeta := fetchUpstreamModelMeta()

	// 也尝试从上游模型列表的原始响应中提取字段（有些上游会在 data 数组里直接带元数据）
	for _, modelData := range upstreamModels.Data {
		id, _ := modelData["id"].(string)
		if id == "" {
			continue
		}
		if _, exists := modelMeta[id]; !exists {
			info := upstreamModelMeta{
				ContextLength:   defaultContextLength(),
				MaxOutputTokens: defaultMaxOutputTokens(),
			}
			for _, field := range []string{"context_length", "max_input_tokens", "max_input_length", "context_window", "max_context"} {
				if v := extractNumeric(modelData, field); v > 0 {
					info.ContextLength = v
					break
				}
			}
			for _, field := range []string{"max_output_tokens", "max_completion_tokens", "max_tokens"} {
				if v := extractNumeric(modelData, field); v > 0 {
					info.MaxOutputTokens = v
					break
				}
			}
			modelMeta[id] = info
		}
	}

	const DefaultModelSize = 100 * 1024 * 1024

	var models []map[string]interface{}
	for _, modelData := range upstreamModels.Data {
		modelID, _ := modelData["id"].(string)
		if modelID == "" {
			continue
		}

		// 获取该模型的上文信息
		meta := modelMeta[modelID]
		ctxLen := meta.ContextLength
		maxOut := meta.MaxOutputTokens

		// 显示名称：优先使用 ModelAlias 中的别名，否则用上游 ID，再套上前后缀
		displayName := modelID
		if alias, ok := cfg.ModelAlias[modelID]; ok && alias != "" {
			displayName = alias
		}
		displayName = cfg.OpenAIPrefix + displayName + cfg.OpenAISuffix

		// 获取该模型的能力列表：优先使用 ModelDetailedSettings 中的 Capabilities，否则使用全局 Capabilities
		modelCaps := cfg.Capabilities
		if setting, ok := cfg.ModelDetailedSettings[modelID]; ok && len(setting.Capabilities) > 0 {
			modelCaps = setting.Capabilities
		}

		// 根据模型能力列表动态计算各能力标志
		hasVision := hasCapability(modelCaps, "vision")
		hasTools := hasCapability(modelCaps, "tools")

		models = append(models, map[string]interface{}{
			"name":        displayName, // 显示名（可别名）
			"model":       modelID,     // 实际请求用的模型 ID
			"modelId":     modelID,     // 实际请求用的模型 ID
			"modified_at": time.Now().Format(time.RFC3339),
			"size":        DefaultModelSize,
			"digest":      "sha256:fake",
			"detail":      "Fast, general-purpose model",
			"tooltip":     "This is a tooltip for " + modelID,
			"details": map[string]interface{}{
				"format":             "gguf",
				"family":             modelID,
				"quantization_level": "none",
				"families":           []string{modelID},
			},
			"model_info": map[string]interface{}{
				"general.basename":          displayName,
				"general.architecture":      modelID,
				modelID + ".context_length": ctxLen,
				"num_ctx":                   ctxLen,
				"max_output_tokens":         maxOut,
				"supports_vision":           hasVision,
				"supports_reasoning":        true,
				"supports_tools":            hasTools,
			},
			"capabilities":  modelCaps,
			"contextWindow": ctxLen,
			"options": map[string]interface{}{
				"num_ctx": ctxLen,
			},
			"context_length":                  ctxLen,
			"prompt_tokens":                   ctxLen,
			"completion_tokens":               ctxLen,
			"total_tokens":                    ctxLen,
			"maxInputTokens":                  ctxLen,
			"maxOutputTokens":                 maxOut,
			"capabilities.supports.vision":    hasVision,
			"capabilities.supports.reasoning": true,
			"capabilities.supports.tools":     hasTools,
			"think":                           true,
		})
	}

	out := map[string]interface{}{"models": models}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)

	if cfg.Log_Responses {
		fmt.Println("响应内容:", out)
	}
}

func ollamaShow(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	var req struct {
		Model string `json:"model"`
	}
	json.Unmarshal(body, &req)

	// Ollama 官方是 POST /api/show（body 带 model），
	// 这里额外兼容 REST 风格的 GET /api/show?model=xxx / ?name=xxx，
	// 方便只会发 GET 的客户端也能查到单模型详情。
	if req.Model == "" {
		req.Model = r.URL.Query().Get("model")
	}
	if req.Model == "" {
		req.Model = r.URL.Query().Get("name")
	}

	modelID := req.Model
	if modelID == "" {
		modelID = "deepseek-v4-pro"
	}

	// 从上游获取该模型的元数据（上游不可达 / 未返回元数据时用默认值兜底，
	// 与 ollamaTags 保持一致，避免客户端拿到 context_length=0 而误判模型不可用）
	meta := fetchUpstreamModelMeta()
	modelMeta := meta[modelID]
	ctxLen := modelMeta.ContextLength
	maxOut := modelMeta.MaxOutputTokens
	if ctxLen <= 0 {
		ctxLen = defaultContextLength()
	}
	if maxOut <= 0 {
		maxOut = defaultMaxOutputTokens()
	}

	// 获取该模型的能力列表：优先使用 ModelDetailedSettings 中的 Capabilities，否则使用全局 Capabilities
	modelCaps := cfg.Capabilities
	if setting, ok := cfg.ModelDetailedSettings[modelID]; ok && len(setting.Capabilities) > 0 {
		modelCaps = setting.Capabilities
	}
	hasVision := hasCapability(modelCaps, "vision")
	hasTools := hasCapability(modelCaps, "tools")

	// 显示名称：优先使用 ModelAlias 中的别名，否则用上游 ID，再套上前后缀
	displayName := modelID
	if alias, ok := cfg.ModelAlias[modelID]; ok && alias != "" {
		displayName = alias
	}
	displayName = cfg.OpenAIPrefix + displayName + cfg.OpenAISuffix

	// 默认模型大小：1MB（VS2026 只要 >0 就行）
	const DefaultModelSize = 1 * 1024 * 1024

	out := map[string]interface{}{
		"model": map[string]interface{}{
			"name":        displayName,
			"model":       modelID,
			"modelId":     modelID,
			"modified_at": time.Now().Format(time.RFC3339),
			"size":        DefaultModelSize,
			"digest":      "sha256:fake",
			"details": map[string]interface{}{
				"format":             "gguf",
				"family":             modelID,
				"parameter_size":     "1M",
				"quantization_level": "none",
				"families":           []string{modelID},
				"context_length":     ctxLen,
			},
		},
		"model_info": map[string]interface{}{
			"general.basename":          displayName,
			"general.architecture":      modelID,
			modelID + ".context_length": ctxLen,
			"num_ctx":                   ctxLen,
			"max_output_tokens":         maxOut,
			"num_batch":                 512,
			"num_gpu":                   1,
			"general.file_type":         0,
			"llama.context_length":      ctxLen,
			"general.context_length":    ctxLen,
			"n_ctx_train":               ctxLen,
			"context_length":            ctxLen,
		},
		"capabilities":  modelCaps,
		"contextWindow": ctxLen,
		"options": map[string]interface{}{
			"num_ctx": ctxLen,
		},
		"context_length":                  ctxLen,
		"prompt_tokens":                   ctxLen,
		"completion_tokens":               ctxLen,
		"total_tokens":                    ctxLen,
		"maxInputTokens":                  ctxLen,
		"maxOutputTokens":                 maxOut,
		"capabilities.supports.vision":    hasVision,
		"capabilities.supports.reasoning": true,
		"capabilities.supports.tools":     hasTools,
		"think":                           true,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)

	if cfg.Log_Responses {
		fmt.Println("响应内容:", out)
	}
}

// ollamaPS 处理 Ollama GET /api/ps（List Running Models）
// 返回当前所有模型的信息（来自上游模型列表 + 手动配置），模拟"已加载到内存"状态
func ollamaPS(w http.ResponseWriter, r *http.Request) {
	// 获取所有模型元数据（含 ModelDetailedSettings 手动配置，缓存惰性刷新）
	modelMeta := getModelMetaCache()

	const DefaultModelSize = 100 * 1024 * 1024

	var models []map[string]interface{}
	for modelID, meta := range modelMeta {
		ctxLen := meta.ContextLength
		maxOut := meta.MaxOutputTokens
		if ctxLen <= 0 {
			ctxLen = defaultContextLength()
		}
		if maxOut <= 0 {
			maxOut = defaultMaxOutputTokens()
		}

		// 显示名称：优先使用 ModelAlias 中的别名，否则用上游 ID，再套上前后缀
		displayName := modelID
		if alias, ok := cfg.ModelAlias[modelID]; ok && alias != "" {
			displayName = alias
		}
		displayName = cfg.OpenAIPrefix + displayName + cfg.OpenAISuffix

		// 能力列表：优先使用 ModelDetailedSettings 中的 Capabilities，否则使用全局 Capabilities
		modelCaps := cfg.Capabilities
		if setting, ok := cfg.ModelDetailedSettings[modelID]; ok && len(setting.Capabilities) > 0 {
			modelCaps = setting.Capabilities
		}
		hasVision := hasCapability(modelCaps, "vision")
		hasTools := hasCapability(modelCaps, "tools")

		models = append(models, map[string]interface{}{
			"name":   displayName, // 显示名（可别名）
			"model":  modelID,     // 实际请求用的模型 ID
			"size":   DefaultModelSize,
			"digest": "sha256:fake",
			"details": map[string]interface{}{
				"format":             "gguf",
				"family":             modelID,
				"parameter_size":     "1M",
				"quantization_level": "none",
				"families":           []string{modelID},
			},
			"expires_at":                      time.Now().Add(5 * time.Minute).Format(time.RFC3339),
			"size_vram":                       DefaultModelSize,
			"context_length":                  ctxLen,
			"max_output_tokens":               maxOut,
			"capabilities":                    modelCaps,
			"capabilities.supports.vision":    hasVision,
			"capabilities.supports.reasoning": true,
			"capabilities.supports.tools":     hasTools,
		})
	}

	out := map[string]interface{}{"models": models}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)

	if cfg.Log_Responses {
		fmt.Println("响应内容:", out)
	}
}

// hasImageInBody 检测请求体中是否包含图片
// 支持 Ollama images 数组、Ollama content image 块、Anthropic image 块、OpenAI image_url 四种格式
func hasImageInBody(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	// [高并发内存安全] 不要用 json.Unmarshal 到 map[string]interface{} 来判断有没有图片：
	// 带图片的请求体里 base64 动辄数十 MB，物化成 interface{} 会额外复制一整套字符串，
	// 而本函数只需要回答「是不是带图请求」（仅用于日志图标）。改为字节级标记扫描，零分配。
	// 四种载体：OpenAI image_url data URI / OpenAI 图片块 / Ollama 图片块 / Ollama images 数组。
	for _, marker := range [][]byte{
		[]byte("data:image/"),
		[]byte(`"image_url"`),
		[]byte(`"image_base64"`),
		[]byte(`"images"`),
	} {
		if bytes.Contains(body, marker) {
			return true
		}
	}
	return false
}

// stripModelPrefixSuffix 剥离请求体中的模型名前缀/后缀
// 客户端（VS Code Copilot 等）会用 /api/tags、/v1/models 返回的显示名
// （含 OpenAI_Prefix/OpenAI_Suffix）发起请求，这里还原为上游真实模型 ID。
// 支持 OpenAI /v1/chat/completions、Ollama /api/chat、Anthropic /v1/messages 三种格式。
// 返回 (处理后的请求体, 是否发生了还原)
func stripModelPrefixSuffix(body []byte) ([]byte, bool) {
	if len(body) == 0 || (cfg.OpenAIPrefix == "" && cfg.OpenAISuffix == "") {
		return body, false
	}
	// [高并发内存安全] 预检门禁：请求体里连前缀/后缀字符串都未出现，必然无需剥离，
	// 直接跳过整体反序列化（超大带图片请求体因此完全不会被 map 物化）。
	needPrefix := cfg.OpenAIPrefix != "" && bytes.Contains(body, []byte(cfg.OpenAIPrefix))
	needSuffix := cfg.OpenAISuffix != "" && bytes.Contains(body, []byte(cfg.OpenAISuffix))
	if !needPrefix && !needSuffix {
		return body, false
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	model, _ := req["model"].(string)
	if model == "" {
		return body, false
	}

	cleaned := model
	if cfg.OpenAIPrefix != "" && strings.HasPrefix(cleaned, cfg.OpenAIPrefix) {
		cleaned = strings.TrimPrefix(cleaned, cfg.OpenAIPrefix)
	}
	if cfg.OpenAISuffix != "" && strings.HasSuffix(cleaned, cfg.OpenAISuffix) {
		cleaned = strings.TrimSuffix(cleaned, cfg.OpenAISuffix)
	}
	if cleaned == model {
		return body, false
	}

	req["model"] = cleaned
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Printf("🔧 模型名还原: %q → %q\n", model, cleaned)
	return newBody, true
}

// assistantMsgSignature 生成 assistant 消息签名：content + tool_calls(name+arguments)。
// 与旧版相比的三处健壮化（防误报）：
//  1. 空 content 且无 tool_calls 的消息返回空签名（不参与检测）——避免多条空消息撞成 "C:"
//  2. arguments 兼容 string / 对象两种形态（对象稳定序列化为 JSON）——Ollama 格式不丢参数
//  3. 空 content 的段落不写入签名（避免 "C:" 前缀污染）
//
// 返回空字符串表示该消息不参与循环检测。
func assistantMsgSignature(m map[string]interface{}) string {
	var sb strings.Builder
	if c, ok := m["content"].(string); ok && strings.TrimSpace(c) != "" {
		sb.WriteString("C:" + c)
	}
	if tcs, ok := m["tool_calls"].([]interface{}); ok && len(tcs) > 0 {
		for _, tc := range tcs {
			tcm, ok := tc.(map[string]interface{})
			if !ok {
				continue
			}
			fn, ok := tcm["function"].(map[string]interface{})
			if !ok {
				continue
			}
			name, _ := fn["name"].(string)
			sb.WriteString("|T:" + name + ":")
			switch args := fn["arguments"].(type) {
			case string:
				sb.WriteString(args)
			case nil:
				// 无参数调用：签名以冒号结尾，同名无参调用仍可正确比对
			default:
				// 对象等复杂类型 → 稳定序列化（json.Marshal 的 map key 有序）
				if b, err := json.Marshal(args); err == nil {
					sb.Write(b)
				}
			}
		}
	}
	return sb.String()
}

// detectAssistantLoop 检测请求内 assistant 消息重复（Agent 自问自答循环特征）：
// 仅统计「连续段」内的重复 —— user / system 消息视为正常对话边界，重置连续性，
// 避免长会话中相隔多轮的重复工具调用（如先后两次读同一文件）被误判为循环。
// 签名 = content + tool_calls(name+arguments)；空 content 且无 tool_calls 的消息跳过。
// 连续（中间只有 tool 消息）出现 2 条相同签名的 assistant 消息 → 判定循环。
func detectAssistantLoop(body []byte) bool {
	// [高并发内存安全] 预检门禁：触发条件要求至少两条 assistant 消息签名相同，
	// 因此 assistant 出现次数 < 2 时不可能命中，直接返回（零分配）。
	if bytes.Count(body, []byte(`"assistant"`)) < 2 {
		return false
	}
	var req map[string]interface{}
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	msgs, ok := req["messages"].([]interface{})
	if !ok {
		return false
	}
	lastSig := ""
	for _, rawMsg := range msgs {
		m, ok := rawMsg.(map[string]interface{})
		if !ok {
			continue
		}
		role, _ := m["role"].(string)
		switch role {
		case "user", "system":
			// 正常对话边界：重置连续性（相隔多轮的重复不算循环）
			lastSig = ""
			continue
		case "assistant":
			// 继续下面的签名检测
		default:
			continue // tool 等其他角色不重置连续性
		}
		sig := assistantMsgSignature(m)
		if sig == "" {
			continue // 空消息（无 content 无 tool_calls）不参与检测
		}
		if lastSig != "" && sig == lastSig {
			fmt.Printf("🚨 末日循环保护: 检测到连续 assistant 消息重复 (Agent 自问自答循环), 签名: %s\n", truncateStr(sig, 80))
			return true
		}
		lastSig = sig
	}
	return false
}

// assistantLoopWarned 记录 assistant-loop 警告的注入时间（key → 上次注入时间）。
// 同一会话在冷却期内只注入一次，避免误报时每轮请求都被注入警告污染。
var assistantLoopWarned = struct {
	sync.Mutex
	m map[string]time.Time
}{m: make(map[string]time.Time)}

// assistantLoopWarnCooldown assistant-loop 警告注入冷却时间
const assistantLoopWarnCooldown = 10 * time.Minute

// injectDoomLoopWarning 跨请求注入末日循环警告（C 方案）：
// 上一轮流式响应发生连续重复熔断后，下一轮请求自动注入 system 警告，
// 让 AI 停止复读。只提醒一次（consumeRepeatWarning 消费后清除）。
// clientKey 用于定位会话（由 clientSessionKey 生成：IP + UA 指纹，
// 保证同机多客户端（VS Code / VS2026 / Cherry Studio）状态互不污染），
// 与 markRepeatWarning 的 key 保持一致。
// 返回 (处理后的请求体, 触发原因)："repeat-warn"=上轮熔断/复读提醒 / "assistant-loop"=请求内 assistant 重复 / ""=未注入。
func injectDoomLoopWarning(body []byte, model, clientKey string) ([]byte, string) {
	if !cfg.DoomLoopProtection.Enable || !cfg.DoomLoopProtection.Warn || model == "" || len(body) == 0 {
		return body, ""
	}
	key := clientKey + "|" + model
	// 触发条件：① 上一轮熔断/复读标记（consumeRepeatWarning，跨轮次）
	//           ② 请求内 assistant 消息重复（detectAssistantLoop，Agent 自问自答循环，随 RepeatCheck 开关）
	reason := ""
	if consumeRepeatWarning(key) {
		reason = "repeat-warn"
	} else if cfg.DoomLoopProtection.RepeatCheck && detectAssistantLoop(body) {
		// assistant-loop 警告加冷却：同一会话冷却期内只注入一次，
		// 避免误报（或持续循环）时每轮请求都被注入警告污染上下文
		assistantLoopWarned.Lock()
		now := time.Now()
		// 顺带清理过期记录，防止 map 无限增长
		if len(assistantLoopWarned.m) > 64 {
			for k, t := range assistantLoopWarned.m {
				if now.Sub(t) > assistantLoopWarnCooldown {
					delete(assistantLoopWarned.m, k)
				}
			}
		}
		last := assistantLoopWarned.m[key]
		allowed := now.Sub(last) > assistantLoopWarnCooldown
		if allowed {
			assistantLoopWarned.m[key] = now
		}
		assistantLoopWarned.Unlock()
		if !allowed {
			return body, ""
		}
		reason = "assistant-loop"
	}
	if reason == "" {
		return body, ""
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, ""
	}

	rawMessages, ok := req["messages"].([]interface{})
	if !ok {
		// 非 messages 格式（如 Ollama 单条 prompt 或其它协议）不注入
		return body, ""
	}

	warn := strings.TrimSpace(cfg.DoomLoopProtection.WarnPrompt)
	if warn == "" {
		warn = defaultDoomLoopWarnPrompt
	}

	// 插入到首条 system 消息内容开头；无 system 则在最前面新建一条
	inserted := false
	for _, rawMsg := range rawMessages {
		msg, ok := rawMsg.(map[string]interface{})
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role == "system" {
			if content, ok := msg["content"].(string); ok {
				msg["content"] = warn + "\n\n" + content
				inserted = true
				break
			}
		}
	}
	if !inserted {
		newMsg := []interface{}{map[string]interface{}{
			"role":    "system",
			"content": warn,
		}}
		rawMessages = append(newMsg, rawMessages...)
	}

	req["messages"] = rawMessages
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, ""
	}
	fmt.Printf("🚨 末日循环保护: 已向 [%s] 注入复读警告\n", model)
	return newBody, reason
}

// injectModelContextPrompt 在请求体中注入当前模型信息提示词（模型ID/上下文长度/最大输出）。
// 让 AI 模型了解自身运行环境，更合理地规划思考和输出长度。
// Position 支持 prepend（插入到首条 system 消息开头，无 system 则新建）/ append（追加到末尾）。
// 支持 OpenAI / Ollama chat 的 messages 数组格式。
// 返回 (处理后的请求体, 是否发生了注入)
func injectModelContextPrompt(body []byte, model string) ([]byte, bool) {
	if !cfg.ModelContextPrompt.Enable || model == "" || len(body) == 0 {
		return body, false
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	rawMessages, ok := req["messages"].([]interface{})
	if !ok {
		// 非 messages 格式（如 Ollama 单条 prompt 或其它协议）不注入
		return body, false
	}

	ctxLen, maxOut := getModelMetaFor(model)
	capsList := strings.Join(getModelCapabilities(model), ", ")
	if capsList == "" {
		capsList = "无"
	}
	visionNote := buildVisionNote(model)
	info := renderModelContextTemplate(model, ctxLen, maxOut, capsList, visionNote)
	if strings.TrimSpace(info) == "" {
		return body, false
	}

	position := normalizeCtxPos(cfg.ModelContextPrompt.Position)
	if position == ctxPosAppend {
		rawMessages = append(rawMessages, map[string]interface{}{
			"role":    "system",
			"content": info,
		})
	} else {
		// prepend：插入到首条 system 消息内容开头；若没有 system 消息，则在最前面新建一条
		systemInfo := "【运行环境】" + info
		inserted := false
		for _, rawMsg := range rawMessages {
			msg, ok := rawMsg.(map[string]interface{})
			if !ok {
				continue
			}
			if role, _ := msg["role"].(string); role == "system" {
				if content, ok := msg["content"].(string); ok {
					msg["content"] = systemInfo + "\n\n" + content
					inserted = true
					break
				}
			}
		}
		if !inserted {
			// 没有 system 消息，在数组最前面新建一条
			newMsg := []interface{}{map[string]interface{}{
				"role":    "system",
				"content": systemInfo,
			}}
			rawMessages = append(newMsg, rawMessages...)
		}
	}

	req["messages"] = rawMessages
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Printf("🧭 模型上下文注入 [%s]: %s\n", model, info)
	return newBody, true
}

// applyRequestPromptReplace 客户端请求提示词原文替换：
// 对请求体中的 messages 原文进行查找/替换（不改变消息结构），只替换既有请求内容
// 根据配置的 RequestPromptReplace 规则，查找并替换指定位置消息中的文本
// 返回 (处理后的请求体, 是否发生了替换)
func applyRequestPromptReplace(body []byte) ([]byte, bool) {
	if len(body) == 0 || len(cfg.RequestPromptReplace) == 0 {
		return body, false
	}

	// 检查是否有启用的规则（强制替换模式不需要 prompt）
	hasEnabled := false
	for _, rule := range cfg.RequestPromptReplace {
		if rule.Enable && (rule.Prompt != "" || rule.Mode == replaceModeForce) {
			hasEnabled = true
			break
		}
	}
	if !hasEnabled {
		return body, false
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	modified := false

	// 规则按名称排序执行：map 遍历顺序随机，多条规则作用于同一字段时需要稳定顺序
	ruleNames := make([]string, 0, len(cfg.RequestPromptReplace))
	for name := range cfg.RequestPromptReplace {
		ruleNames = append(ruleNames, name)
	}
	sort.Strings(ruleNames)

	// 处理 messages 数组（OpenAI / Ollama chat 格式）
	if rawMessages, ok := req["messages"].([]interface{}); ok {
		for _, ruleName := range ruleNames {
			rule := cfg.RequestPromptReplace[ruleName]
			if !rule.Enable || (rule.Mode != replaceModeForce && rule.Prompt == "") {
				continue
			}

			if rule.Role != "" && rule.Index != nil {
				// ① role + index 都有值：先按 role 过滤，再用 index 取第 N 条
				roleIdx := 0
				for i, rawMsg := range rawMessages {
					msg, ok := rawMsg.(map[string]interface{})
					if !ok {
						continue
					}
					role, _ := msg["role"].(string)
					if role != rule.Role {
						continue
					}
					if roleIdx == *rule.Index {
						// 找到了第 N 条匹配 role 的消息
						if content, ok := msg["content"].(string); ok && (rule.Mode == replaceModeForce || strings.Contains(content, rule.Prompt)) {
							msg["content"] = replaceRuleContent(content, rule)
							modified = true
							fmt.Printf("🔧 客户端请求提示词原文替换 [%s]: messages[%d] (role=%q, index=%d)%s\n", ruleName, i, rule.Role, *rule.Index, ruleLogDesc(rule))
						}
						break
					}
					roleIdx++
				}
			} else if rule.Role != "" {
				// ② 只有 role 有值：按 role 过滤所有消息，每条都替换
				for i, rawMsg := range rawMessages {
					if msg, ok := rawMsg.(map[string]interface{}); ok {
						if role, _ := msg["role"].(string); role == rule.Role {
							if content, ok := msg["content"].(string); ok && (rule.Mode == replaceModeForce || strings.Contains(content, rule.Prompt)) {
								msg["content"] = replaceRuleContent(content, rule)
								modified = true
								fmt.Printf("🔧 客户端请求提示词原文替换 [%s]: messages[%d] role=%q%s\n", ruleName, i, rule.Role, ruleLogDesc(rule))
							}
						}
					}
				}
			} else if rule.Index != nil {
				// ③ 只有 index 有值：按 index 取第 N 条消息替换
				idx := *rule.Index
				if idx >= 0 && idx < len(rawMessages) {
					if msg, ok := rawMessages[idx].(map[string]interface{}); ok {
						if content, ok := msg["content"].(string); ok && (rule.Mode == replaceModeForce || strings.Contains(content, rule.Prompt)) {
							msg["content"] = replaceRuleContent(content, rule)
							modified = true
							fmt.Printf("🔧 客户端请求提示词原文替换 [%s]: messages[%d]%s\n", ruleName, idx, ruleLogDesc(rule))
						}
					}
				}
			} else {
				// ④ role 与 index 都留空：任意角色、全部消息逐条应用
				for i, rawMsg := range rawMessages {
					if msg, ok := rawMsg.(map[string]interface{}); ok {
						if content, ok := msg["content"].(string); ok && (rule.Mode == replaceModeForce || strings.Contains(content, rule.Prompt)) {
							msg["content"] = replaceRuleContent(content, rule)
							modified = true
							fmt.Printf("🔧 客户端请求提示词原文替换 [%s]: messages[%d] role=%q (任意角色)%s\n", ruleName, i, chatPresetRoleOf(msg), ruleLogDesc(rule))
						}
					}
				}
			}
		}
	}

	// 处理 Ollama 单条 prompt 字段
	if _, ok := req["prompt"].(string); ok {
		for _, ruleName := range ruleNames {
			rule := cfg.RequestPromptReplace[ruleName]
			if !rule.Enable || (rule.Mode != replaceModeForce && rule.Prompt == "") {
				continue
			}
			prompt, ok := req["prompt"].(string)
			if !ok {
				break
			}
			if rule.Role == "" && (rule.Index == nil || *rule.Index == 0) && (rule.Mode == replaceModeForce || strings.Contains(prompt, rule.Prompt)) {
				req["prompt"] = replaceRuleContent(prompt, rule)
				modified = true
				fmt.Printf("🔧 客户端请求提示词原文替换 [%s]: prompt 字段%s\n", ruleName, ruleLogDesc(rule))
			}
		}
	}

	if modified {
		newBody, err := json.Marshal(req)
		if err == nil {
			fmt.Println("✅ 客户端请求提示词原文替换完成，请求体已更新")
			return newBody, true
		}
	}

	return body, false
}

// replaceRuleContent 根据规则模式决定替换方式：
// force（强制替换）→ 不检查匹配，直接整体覆盖为 Replace；
// whole（匹配整段替换）→ 调用方已确认内容包含 Prompt，整体覆盖为 Replace；
// normal（普通模式）→ 仅将 Prompt 出现处替换为 Replace
func replaceRuleContent(content string, rule PromptReplaceRule) string {
	if rule.Mode == replaceModeForce || rule.Mode == replaceModeWhole {
		return rule.Replace
	}
	return strings.ReplaceAll(content, rule.Prompt, rule.Replace)
}

// ruleLogDesc 生成替换日志的描述片段
func ruleLogDesc(rule PromptReplaceRule) string {
	if rule.Mode == replaceModeForce {
		return " 强制替换整条内容 → \"" + rule.Replace + "\""
	}
	if rule.Mode == replaceModeWhole {
		return " 匹配到后整段替换 → \"" + rule.Replace + "\""
	}
	return " 中 \"" + rule.Prompt + "\" → \"" + rule.Replace + "\""
}

// ================= 聊天预设（ChatPreset）=================
// 类似 SillyTavern 的 Chat Completion 预设：按当前激活预设向客户端请求注入条目。
// 支持：角色（system/user/assistant）、位置（最前/系统消息之后/末尾/聊天内深度/预填充）、
// 合并到相邻同角色消息、占位符宏；兼容 OpenAI/Ollama messages、Anthropic 顶层 system、Ollama 单 prompt。

// chatPresetRenderedEntry 已渲染占位符的预设条目
type chatPresetRenderedEntry struct {
	entry   ChatPresetEntry
	content string
}

// chatPresetRoleOf 读取消息对象的 role 字段
func chatPresetRoleOf(msg interface{}) string {
	if m, ok := msg.(map[string]interface{}); ok {
		role, _ := m["role"].(string)
		return role
	}
	return ""
}

// chatPresetHasContentBlock 判断消息 content 数组中是否包含指定类型的块（兼容 Anthropic tool_use/tool_result）
func chatPresetHasContentBlock(msg map[string]interface{}, blockType string) bool {
	blocks, ok := msg["content"].([]interface{})
	if !ok {
		return false
	}
	for _, b := range blocks {
		if bm, ok := b.(map[string]interface{}); ok {
			if bt, _ := bm["type"].(string); bt == blockType {
				return true
			}
		}
	}
	return false
}

// chatPresetRequestHasTools 判断请求是否携带工具定义（OpenAI/Anthropic/Ollama 的 tools 或旧式 functions）
func chatPresetRequestHasTools(req map[string]interface{}) bool {
	for _, key := range []string{"tools", "functions"} {
		if arr, ok := req[key].([]interface{}); ok && len(arr) > 0 {
			return true
		}
	}
	return false
}

// chatPresetInToolTurn 判断当前请求是否处于工具调用轮次：
// 携带 tools/functions 定义，或末尾消息是工具结果 / 带 tool_calls。
// 此时禁用 assistant 预填充：预填充占据末尾 assistant 位置，模型续写 tool_calls 时
// 容易拼出畸形指令（如多余的 </invoke>），客户端解析失败后会直接停止。
func chatPresetInToolTurn(req map[string]interface{}, messages []interface{}) bool {
	if chatPresetRequestHasTools(req) {
		return true
	}
	if len(messages) == 0 {
		return false
	}
	last, ok := messages[len(messages)-1].(map[string]interface{})
	if !ok {
		return false
	}
	if role, _ := last["role"].(string); role == "tool" || role == "function" {
		return true
	}
	if tc, ok := last["tool_calls"].([]interface{}); ok && len(tc) > 0 {
		return true
	}
	if _, ok := last["function_call"]; ok {
		return true
	}
	return chatPresetHasContentBlock(last, "tool_use") || chatPresetHasContentBlock(last, "tool_result")
}

// chatPresetSafeInsertIdx 避免在 tool_calls/tool_use 与其后的工具结果之间插入消息，
// 否则会破坏工具调用闭环（工具结果必须紧跟对应的工具调用消息）。
// 目标位置落在配对中间时，顺延到整组工具结果之后。
func chatPresetSafeInsertIdx(messages []interface{}, idx int) int {
	if idx <= 0 || idx >= len(messages) {
		return idx
	}
	prev, ok := messages[idx-1].(map[string]interface{})
	if !ok {
		return idx
	}
	prevHasCalls := false
	if _, hasTC := prev["tool_calls"]; hasTC {
		prevHasCalls = true
	} else if role, _ := prev["role"].(string); role == "assistant" && chatPresetHasContentBlock(prev, "tool_use") {
		prevHasCalls = true
	}
	if !prevHasCalls {
		return idx
	}
	for idx < len(messages) {
		next, ok := messages[idx].(map[string]interface{})
		if !ok {
			break
		}
		nextRole, _ := next["role"].(string)
		if nextRole != "tool" && nextRole != "function" && !chatPresetHasContentBlock(next, "tool_result") {
			break
		}
		idx++
	}
	return idx
}

// extractLastUserText 提取最后一条 user 消息的文本内容（string 或多模态 text 块）
func extractLastUserText(messages []interface{}) string {
	for i := len(messages) - 1; i >= 0; i-- {
		msg, ok := messages[i].(map[string]interface{})
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role != "user" {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			return c
		case []interface{}:
			var parts []string
			for _, block := range c {
				bm, ok := block.(map[string]interface{})
				if !ok {
					continue
				}
				if bt, _ := bm["type"].(string); bt == "text" || bt == "" {
					if txt, _ := bm["text"].(string); txt != "" {
						parts = append(parts, txt)
					}
				}
			}
			return strings.Join(parts, "\n")
		}
	}
	return ""
}

// renderChatPresetMacros 渲染聊天预设内容中的占位符
// 统一使用双花括号 {{name}}（与既有占位符及酒馆宏写法一致）：预设内容里常混有代码/JSON 等含单花括号的自由文本，
// 单花括号替换会把它们误伤，因此只认双花括号。
// 除基础的模型ID/时间/末条用户消息外，还支持模型上下文模板同款的
// context_length（上下文长度）/ max_output_tokens（最大输出）/ capabilities（能力列表）/ vision（视觉说明）
func renderChatPresetMacros(text, model, lastUser string) string {
	now := time.Now()
	capsList := strings.Join(getModelCapabilities(model), ", ")
	if capsList == "" {
		capsList = "无"
	}
	// 上下文长度/最大输出依赖上游模型元数据：只在内容真正引用时才去解析，避免无谓的上游 /models 请求
	var ctxLen, maxOut int64
	if strings.Contains(text, "{{context_length}}") || strings.Contains(text, "{{max_output_tokens}}") {
		ctxLen, maxOut = getModelMetaFor(model)
	}
	date := now.Format("2006-01-02")
	clock := now.Format("15:04:05")
	dateTime := now.Format("2006-01-02 15:04:05")
	ctxLenStr := fmt.Sprintf("%d", ctxLen)
	maxOutStr := fmt.Sprintf("%d", maxOut)
	visionNote := buildVisionNote(model)
	return strings.NewReplacer(
		"{{model}}", model,
		"{{date}}", date,
		"{{time}}", clock,
		"{{datetime}}", dateTime,
		"{{last_user}}", lastUser,
		"{{context_length}}", ctxLenStr,
		"{{max_output_tokens}}", maxOutStr,
		"{{capabilities}}", capsList,
		"{{vision}}", visionNote,
	).Replace(text)
}

// appendMessageContent 将文本追加到消息 content 末尾（兼容 string 与多模态块数组）。
// sep 仅在 content 为 string 时使用：预填充用 ""（直接续写），普通合并用 "\n\n" 分隔。
func appendMessageContent(msg map[string]interface{}, text, sep string) {
	switch c := msg["content"].(type) {
	case string:
		msg["content"] = c + sep + text
	case []interface{}:
		msg["content"] = append(c, map[string]interface{}{"type": "text", "text": text})
	default:
		msg["content"] = text
	}
}

// mergeOrAppendMessage 插入或合并一条消息：
// merge=true 且末尾已有同角色消息时，把内容追加到该消息；否则新建消息追加到末尾
func mergeOrAppendMessage(messages []interface{}, role, content, sep string, merge bool) []interface{} {
	if merge && len(messages) > 0 {
		if last, ok := messages[len(messages)-1].(map[string]interface{}); ok {
			if lr, _ := last["role"].(string); lr == role {
				appendMessageContent(last, content, sep)
				return messages
			}
		}
	}
	return append(messages, map[string]interface{}{"role": role, "content": content})
}

// anthropicMergeSystem 将内容合并进 Anthropic 顶层 system 字段（string 或块数组）
func anthropicMergeSystem(req map[string]interface{}, content string, prepend bool) {
	cur, exists := req["system"]
	if !exists || cur == nil {
		req["system"] = content
		return
	}
	switch s := cur.(type) {
	case string:
		if s == "" {
			req["system"] = content
		} else if prepend {
			req["system"] = content + "\n\n" + s
		} else {
			req["system"] = s + "\n\n" + content
		}
	case []interface{}:
		block := map[string]interface{}{"type": "text", "text": content}
		if prepend {
			req["system"] = append([]interface{}{block}, s...)
		} else {
			req["system"] = append(s, block)
		}
	default:
		req["system"] = content
	}
}

// chatPresetEntryLogName 条目日志显示名
func chatPresetEntryLogName(e ChatPresetEntry) string {
	if e.Name != "" {
		return e.Name
	}
	return "(未命名)"
}

// chatPresetDepthDesc 深度日志后缀
func chatPresetDepthDesc(e ChatPresetEntry) string {
	if e.Position == cpPosDepth {
		return fmt.Sprintf(" depth=%d", e.Depth)
	}
	return ""
}

// chatPresetMergeDesc 合并日志后缀
func chatPresetMergeDesc(e ChatPresetEntry) string {
	if e.Merge {
		return " (合并)"
	}
	return ""
}

// applyChatPreset 应用指定模型生效的聊天预设，对请求体进行消息注入/预填充。
// 模型未开启「允许使用聊天预设」时不生效；开启后优先级：模型绑定 > 聊天预设面板。
// path 用于识别 Anthropic 协议（/v1/messages*：system 在顶层 system 字段，messages 不能含 system 角色）。
// 工具调用轮次（带 tools/functions 或末尾为工具结果/tool_calls）自动跳过 assistant 预填充，
// 避免预填充干扰模型输出结构化 tool_calls，其余条目（system 等）仍正常注入。
// 返回 (处理后的请求体, 是否发生了修改)
func applyChatPreset(body []byte, path, model string) ([]byte, bool) {
	preset := chatPresetForModel(model)
	if preset == nil {
		return body, false
	}
	return applyPresetEntries(body, path, "🎭 聊天预设 ["+preset.Name+"]", preset.Entries)
}

// applyPresetEntries 将一组预设条目注入请求体（聊天预设与世界书共用）。
// tag 为日志前缀（如 "🎭 聊天预设 [名称]" / "📖 世界书"）。
// 支持 OpenAI/Ollama messages、Anthropic 顶层 system、Ollama 单 prompt；
// 工具调用轮次自动跳过 assistant 预填充，depth 插入避开工具调用配对。
// 返回 (处理后的请求体, 是否发生了修改)
func applyPresetEntries(body []byte, path, tag string, entries []ChatPresetEntry) ([]byte, bool) {
	if len(body) == 0 || len(entries) == 0 {
		return body, false
	}

	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}

	model, _ := req["model"].(string)
	isAnthropic := strings.HasPrefix(path, "/v1/messages")
	rawMessages, hasMessages := req["messages"].([]interface{})

	// Ollama 单条 prompt 格式（/api/generate）：无 messages 时按前后拼接
	if !hasMessages {
		prompt, hasPrompt := req["prompt"].(string)
		if !hasPrompt {
			return body, false
		}
		toolTurn := chatPresetInToolTurn(req, nil)
		var preParts, postParts []string
		for _, e := range entries {
			if !e.Enable || strings.TrimSpace(e.Content) == "" {
				continue
			}
			role := normalizeChatPresetRole(e.Role)
			pos := normalizeChatPresetPos(e.Position)
			if toolTurn && pos == cpPosPrefill {
				fmt.Printf("%s: 检测到工具调用请求，跳过预填充[%s]\n", tag, chatPresetEntryLogName(e))
				continue
			}
			content := renderChatPresetMacros(e.Content, model, "")
			if pos == cpPosBeforeHistory || (role == "system" && pos == cpPosStart) {
				preParts = append(preParts, content)
			} else {
				postParts = append(postParts, content)
			}
		}
		if len(preParts) == 0 && len(postParts) == 0 {
			return body, false
		}
		var b strings.Builder
		for _, p := range preParts {
			b.WriteString(p)
			b.WriteString("\n\n")
		}
		b.WriteString(prompt)
		for _, p := range postParts {
			b.WriteString("\n\n")
			b.WriteString(p)
		}
		req["prompt"] = b.String()
		newBody, err := json.Marshal(req)
		if err != nil {
			return body, false
		}
		fmt.Printf("%s: prompt 字段已更新\n", tag)
		return newBody, true
	}

	lastUser := extractLastUserText(rawMessages)
	toolTurn := chatPresetInToolTurn(req, rawMessages)

	// 渲染所有启用条目（空内容条目跳过）
	var rendered []chatPresetRenderedEntry
	for _, e := range entries {
		if !e.Enable || strings.TrimSpace(e.Content) == "" {
			continue
		}
		e.Role = normalizeChatPresetRole(e.Role)
		e.Position = normalizeChatPresetPos(e.Position)
		if e.Position == cpPosPrefill {
			if toolTurn {
				fmt.Printf("%s: 检测到工具调用请求，跳过预填充[%s]\n", tag, chatPresetEntryLogName(e))
				continue
			}
			e.Role = "assistant"
		}
		rendered = append(rendered, chatPresetRenderedEntry{entry: e, content: renderChatPresetMacros(e.Content, model, lastUser)})
	}
	if len(rendered) == 0 {
		return body, false
	}

	modified := false

	// Anthropic 协议：system 角色条目合并进顶层 system 字段（messages 不允许 system 角色）
	if isAnthropic {
		var kept []chatPresetRenderedEntry
		for _, re := range rendered {
			if re.entry.Role != "system" {
				kept = append(kept, re)
				continue
			}
			prepend := re.entry.Position == cpPosStart
			anthropicMergeSystem(req, re.content, prepend)
			modified = true
			fmt.Printf("%s: 条目[%s] → Anthropic 顶层 system (%s)\n", tag, chatPresetEntryLogName(re.entry), re.entry.Position)
		}
		rendered = kept
	}

	// 基于客户端原始消息数量计算插入索引（与 SillyTavern depth 语义一致：从末尾往前数）
	n := len(rawMessages)
	afterSystemIdx := n
	for i, rawMsg := range rawMessages {
		if chatPresetRoleOf(rawMsg) != "system" {
			afterSystemIdx = i
			break
		}
	}

	inserts := make([][]chatPresetRenderedEntry, n+1)
	var prefills []chatPresetRenderedEntry
	for _, re := range rendered {
		e := re.entry
		var idx int
		switch e.Position {
		case cpPosStart:
			idx = 0
		case cpPosBeforeHistory:
			idx = afterSystemIdx
		case cpPosAfterHistory:
			idx = n
		case cpPosDepth:
			idx = n - e.Depth
			if idx < 0 {
				idx = 0
			}
			if idx > n {
				idx = n
			}
			idx = chatPresetSafeInsertIdx(rawMessages, idx)
		case cpPosPrefill:
			prefills = append(prefills, re)
			continue
		default: // should not occur after normalization
			idx = n
		}
		inserts[idx] = append(inserts[idx], re)
	}

	// 重建消息数组：按索引从小到大插入，同索引按条目配置顺序
	newMessages := make([]interface{}, 0, n+len(rendered))
	for i := 0; i <= n; i++ {
		for _, re := range inserts[i] {
			e := re.entry
			newMessages = mergeOrAppendMessage(newMessages, e.Role, re.content, "\n\n", e.Merge)
			modified = true
			fmt.Printf("%s: 条目[%s] → position=%s role=%s%s%s\n", tag, chatPresetEntryLogName(e), e.Position, e.Role, chatPresetDepthDesc(e), chatPresetMergeDesc(e))
		}
		if i < n {
			newMessages = append(newMessages, rawMessages[i])
		}
	}

	// 预填充：始终位于最末尾（模型从预填充 assistant 内容继续生成）
	for _, re := range prefills {
		e := re.entry
		newMessages = mergeOrAppendMessage(newMessages, "assistant", re.content, "", e.Merge)
		modified = true
		fmt.Printf("%s: 预填充[%s] → 末尾 assistant%s\n", tag, chatPresetEntryLogName(e), chatPresetMergeDesc(e))
	}

	if !modified {
		return body, false
	}
	req["messages"] = newMessages
	newBody, err := json.Marshal(req)
	if err != nil {
		return body, false
	}
	fmt.Printf("✅ %s 已应用，请求体已更新\n", tag)
	return newBody, true
}

// ================= 世界书（WorldBook）=================
// 类似 SillyTavern 的 World Info / Lorebook：扫描聊天历史最近 N 条消息，
// 命中关键词（或常驻）的条目按位置/角色/深度注入请求，复用聊天预设的注入机制。

// worldBookCandidate 世界书候选条目（带所属书名与配置顺序）
type worldBookCandidate struct {
	entry WorldBookEntry
	book  string
	seq   int // 配置顺序（稳定排序用）
}

// worldBookMessageText 提取消息的文本内容（string 或多模态 text 块）
func worldBookMessageText(msg map[string]interface{}) string {
	switch c := msg["content"].(type) {
	case string:
		return c
	case []interface{}:
		var parts []string
		for _, block := range c {
			bm, ok := block.(map[string]interface{})
			if !ok {
				continue
			}
			if bt, _ := bm["type"].(string); bt == "text" || bt == "" {
				if txt, _ := bm["text"].(string); txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// worldBookScanText 提取最近 scanDepth 条非 system 消息的文本，用于关键词匹配
func worldBookScanText(messages []interface{}, scanDepth int) string {
	if scanDepth <= 0 || len(messages) == 0 {
		return ""
	}
	start := len(messages) - scanDepth
	if start < 0 {
		start = 0
	}
	var parts []string
	for _, raw := range messages[start:] {
		msg, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if role, _ := msg["role"].(string); role == "system" {
			continue
		}
		if txt := worldBookMessageText(msg); txt != "" {
			parts = append(parts, txt)
		}
	}
	return strings.Join(parts, "\n")
}

// worldBookScanTextFromBody 从请求体提取用于世界书触发的扫描文本
func worldBookScanTextFromBody(body []byte, scanDepth int) (string, bool) {
	var req map[string]interface{}
	if err := json.Unmarshal(body, &req); err != nil {
		return "", false
	}
	if rawMessages, ok := req["messages"].([]interface{}); ok {
		return worldBookScanText(rawMessages, scanDepth), true
	}
	if prompt, ok := req["prompt"].(string); ok {
		return prompt, true
	}
	return "", false
}

// worldBookIsWordRune 整词匹配的边界字符判断：与酒馆一致，仅 ASCII 字母/数字/下划线视为词内字符
// （中文等非 ASCII 字符不算词内字符，因此中文关键词在中文文本中总能命中）
func worldBookIsWordRune(r rune) bool {
	return r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

// worldBookKeywordHit 判断关键词是否命中扫描文本
func worldBookKeywordHit(text, key string, caseSensitive, wholeWord bool) bool {
	if text == "" || key == "" {
		return false
	}
	if !caseSensitive {
		text = strings.ToLower(text)
		key = strings.ToLower(key)
	}
	if !wholeWord {
		return strings.Contains(text, key)
	}
	for start := 0; start <= len(text)-len(key); {
		idx := strings.Index(text[start:], key)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(key)
		beforeOK := true
		if pos > 0 {
			r, _ := utf8.DecodeLastRuneInString(text[:pos])
			beforeOK = !worldBookIsWordRune(r)
		}
		afterOK := true
		if end < len(text) {
			r, _ := utf8.DecodeRuneInString(text[end:])
			afterOK = !worldBookIsWordRune(r)
		}
		if beforeOK && afterOK {
			return true
		}
		start = pos + 1
	}
	return false
}

// worldBookAnyKeyHit 判断关键词列表中是否有任一命中
func worldBookAnyKeyHit(text string, keys []string, caseSensitive, wholeWord bool) bool {
	for _, k := range keys {
		if worldBookKeywordHit(text, k, caseSensitive, wholeWord) {
			return true
		}
	}
	return false
}

// worldBookAllKeysHit 判断关键词列表是否全部命中
func worldBookAllKeysHit(text string, keys []string, caseSensitive, wholeWord bool) bool {
	for _, k := range keys {
		if !worldBookKeywordHit(text, k, caseSensitive, wholeWord) {
			return false
		}
	}
	return true
}

// worldBookEntryTriggered 判断世界书条目是否被扫描文本触发
func worldBookEntryTriggered(e WorldBookEntry, scanText string) bool {
	if e.Constant {
		return true
	}
	if !worldBookAnyKeyHit(scanText, e.Keys, e.CaseSensitive, e.MatchWholeWords) {
		return false
	}
	if !e.Selective || len(e.SecondaryKeys) == 0 {
		return true
	}
	switch e.SelectiveLogic {
	case 1: // NOT ALL：并非所有次要关键词都命中
		return !worldBookAllKeysHit(scanText, e.SecondaryKeys, e.CaseSensitive, e.MatchWholeWords)
	case 2: // NOT ANY：没有任何次要关键词命中
		return !worldBookAnyKeyHit(scanText, e.SecondaryKeys, e.CaseSensitive, e.MatchWholeWords)
	case 3: // AND ALL：所有次要关键词都命中
		return worldBookAllKeysHit(scanText, e.SecondaryKeys, e.CaseSensitive, e.MatchWholeWords)
	default: // 0 = AND ANY：任一次要关键词命中
		return worldBookAnyKeyHit(scanText, e.SecondaryKeys, e.CaseSensitive, e.MatchWholeWords)
	}
}

// worldBookProbabilityPass 触发概率判定（1-100，0 或 100 视为必定触发）
func worldBookProbabilityPass(prob int) bool {
	if prob <= 0 || prob >= 100 {
		return true
	}
	return mrand.Intn(100) < prob
}

// collectWorldBookEntries 根据扫描文本触发世界书条目并排序/裁剪。
// 规则：
//   - Constant=true 直接触发；否则主关键词任一命中，Selective=true 时再按 SelectiveLogic 判定次要关键词
//   - 概率不通过的条目本轮不触发
//   - 同 Group 的条目互斥：同轮同时命中时随机保留一条；已激活过的组不再激活其它条目
//   - Recursion=true 时，已触发条目的内容会加入扫描文本，继续触发其它条目（最多 wbRecursionRounds 轮）
//   - 按 Order 降序稳定排序（大的先插入），MaxTokens>0 时超预算的条目跳过
func collectWorldBookEntries(books []WorldBook, scanText string, recursion bool, maxTokens int) []worldBookCandidate {
	type candState struct {
		cand    worldBookCandidate
		decided bool // 已触发或已判定不触发（不再参与后续轮次）
	}
	var states []*candState
	for _, b := range books {
		for _, e := range b.Entries {
			if !e.Enable || strings.TrimSpace(e.Content) == "" {
				continue
			}
			states = append(states, &candState{cand: worldBookCandidate{entry: e, book: b.Name, seq: len(states)}})
		}
	}
	if len(states) == 0 {
		return nil
	}

	var activated []worldBookCandidate
	usedGroups := map[string]bool{}
	recursionText := scanText
	rounds := 1
	if recursion {
		rounds = wbRecursionRounds
	}
	for round := 0; round < rounds; round++ {
		var hit []*candState
		for _, st := range states {
			if st.decided {
				continue
			}
			if round > 0 && st.cand.entry.ExcludeRecursion {
				continue
			}
			if worldBookEntryTriggered(st.cand.entry, recursionText) {
				hit = append(hit, st)
			}
		}
		if len(hit) == 0 {
			break
		}
		// 概率判定：不通过的标记为已决定（递归轮次里不重复掷骰）
		var passed []*candState
		for _, st := range hit {
			if worldBookProbabilityPass(st.cand.entry.Probability) {
				passed = append(passed, st)
			} else {
				st.decided = true
			}
		}
		// 分组互斥：同组同时命中的条目只随机保留一条
		byGroup := map[string][]*candState{}
		for _, st := range passed {
			g := st.cand.entry.Group
			if g == "" {
				continue
			}
			if usedGroups[g] {
				st.decided = true
				continue
			}
			byGroup[g] = append(byGroup[g], st)
		}
		for g, grp := range byGroup {
			keep := grp[mrand.Intn(len(grp))]
			usedGroups[g] = true
			for _, st := range grp {
				if st != keep {
					st.decided = true
				}
			}
		}
		var newContent []string
		for _, st := range passed {
			if st.decided {
				continue
			}
			st.decided = true
			activated = append(activated, st.cand)
			newContent = append(newContent, st.cand.entry.Content)
		}
		if len(newContent) == 0 {
			break
		}
		if recursion {
			recursionText = recursionText + "\n" + strings.Join(newContent, "\n")
		}
	}

	if len(activated) == 0 {
		return nil
	}

	// 按 Order 降序稳定排序（数值大的先插入）
	sort.SliceStable(activated, func(i, j int) bool {
		return activated[i].entry.Order > activated[j].entry.Order
	})

	// Token 预算：按排序顺序累加，超出预算的条目跳过
	if maxTokens > 0 {
		total := 0
		kept := activated[:0]
		for _, c := range activated {
			t := estimateTokens(c.entry.Content)
			if total+t > maxTokens {
				continue
			}
			total += t
			kept = append(kept, c)
		}
		activated = kept
	}
	return activated
}

// worldBookEntryLogName 世界书条目日志显示名
func worldBookEntryLogName(e WorldBookEntry, book string) string {
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = "(未命名)"
	}
	if book != "" {
		return book + "/" + name
	}
	return name
}

// triggeredWorldBookEntries 根据指定模型生效的世界书与请求体触发条目，转换为预设条目（复用注入机制）
func triggeredWorldBookEntries(body []byte, model string) []ChatPresetEntry {
	if len(cfg.WorldBook.Books) == 0 || len(body) == 0 {
		return nil
	}
	books := worldBooksForModel(model)
	if len(books) == 0 {
		return nil
	}
	scanDepth := cfg.WorldBook.ScanDepth
	if scanDepth <= 0 {
		scanDepth = wbDefaultScanDepth
	}
	if scanDepth > wbMaxScanDepth {
		scanDepth = wbMaxScanDepth
	}
	scanText, ok := worldBookScanTextFromBody(body, scanDepth)
	if !ok {
		return nil
	}
	cands := collectWorldBookEntries(books, scanText, cfg.WorldBook.Recursion, cfg.WorldBook.MaxTokens)
	if len(cands) == 0 {
		return nil
	}
	entries := make([]ChatPresetEntry, 0, len(cands))
	var names []string
	for _, c := range cands {
		e := c.entry
		role := normalizeChatPresetRole(e.Role)
		pos := normalizeWorldBookPos(e.Position)
		depth := e.Depth
		if depth < 0 {
			depth = 0
		}
		entries = append(entries, ChatPresetEntry{
			Enable:   true,
			Name:     worldBookEntryLogName(e, c.book),
			Role:     role,
			Content:  e.Content,
			Position: pos,
			Depth:    depth,
		})
		names = append(names, worldBookEntryLogName(e, c.book))
	}
	fmt.Printf("📖 世界书: 触发 %d 条条目: %s\n", len(entries), strings.Join(names, ", "))
	return entries
}

// applyWorldBook 应用指定模型生效的世界书：按请求的聊天历史触发条目并注入请求体。
// 模型未开启「允许使用世界书」时不生效；开启后优先级：模型绑定 > 世界书面板。
// 返回 (处理后的请求体, 是否发生了修改)
func applyWorldBook(body []byte, path, model string) ([]byte, bool) {
	entries := triggeredWorldBookEntries(body, model)
	if len(entries) == 0 {
		return body, false
	}
	return applyPresetEntries(body, path, "📖 世界书", entries)
}

func logAllRequests(w http.ResponseWriter, r *http.Request) {
	// 过载保护①：并发闸门。超出上限的请求在此排队（不占内存、不读请求体），
	// 排队超过 QueueTimeoutSec 或客户端断开则返回 503，避免 goroutine 与内存无限堆积。
	// 注意：流式请求会长时间持有槽位，这正是并发控制的目的（防止上游/内存被压垮）。
	if cfg.ProxyLimit.Enable {
		slot, ok := acquireProxySlot(r.Context())
		if !ok {
			fmt.Printf("🛡️ 过载保护: 并发已满，拒绝请求 %s %s (客户端: %s)\n", r.Method, r.URL.Path, clientIP(r))
			writeOverloadError(w, r, http.StatusServiceUnavailable, "服务繁忙：并发请求已满，请稍后重试（可调大「过载保护」的最大并发数）")
			return
		}
		defer releaseProxySlot(slot)
	}

	count := atomic.AddInt64(&requestCount, 1)
	if count >= cfg.Log_Limit {
		CallClear()
		atomic.StoreInt64(&requestCount, 0)
		fmt.Println("🧹 日志已清理")
	}

	// 过载保护②：请求体大小上限（带图片的请求体可能非常大）。
	// 超限直接返回 413，不进入任何解析/注入链，避免内存被单个巨大请求吃掉。
	body, readErr := readRequestBodyLimited(r)
	if readErr != nil {
		if errors.Is(readErr, errRequestBodyTooLarge) {
			fmt.Printf("🛡️ 过载保护: 请求体超过 %d MB，已拒绝 %s %s (客户端: %s)\n", cfg.ProxyLimit.MaxRequestBodyMB, r.Method, r.URL.Path, clientIP(r))
			// 先把剩余请求体丢掉，否则连接被 RST，客户端看不到 413 错误信息
			drainRequestBody(r)
			writeOverloadError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("请求体过大：超过上限 %d MB（可在「过载保护」中调整上限或关闭「限制请求体大小」）", cfg.ProxyLimit.MaxRequestBodyMB))
			return
		}
		body = nil // 读取失败（客户端断开等）：交给后续流程按空请求体处理
	}

	// 实时请求查看：包装响应写入器（捕获状态码/响应体）并登记「进行中」记录，
	// 请求结束时由 finish() 更新为最终状态（响应体/耗时/token 用量）
	var rec *realtimeRecorder
	if normalizeRealtimeLog(cfg.RealtimeLog).Enable {
		w, rec = newRealtimeRecorder(w, r, body)
	}
	defer func() {
		if rec != nil {
			rec.finish()
		}
	}()
	// 把记录器放入请求 context：handler 内部（流式/非流式三条路径）
	// 通过 markProtection(r, ...) 即可标记触发的保护（思考标签消毒/去重/熔断等）
	if rec != nil {
		r = r.WithContext(context.WithValue(r.Context(), realtimeRecorderCtxKey{}, rec))
	}

	// 提取会话标识（Ollama 请求格式支持 session_id，OpenAI 格式支持 user 字段）
	var reqSession struct {
		SessionID string `json:"session_id"`
		User      string `json:"user"`
	}
	json.Unmarshal(body, &reqSession)
	sessionID := reqSession.SessionID
	if sessionID == "" {
		sessionID = reqSession.User
	}
	if sessionID == "" {
		sessionID = "-"
	}

	// 代理请求 API 密钥（入站鉴权）：启用后客户端必须携带任一启用密钥，否则返回 401。
	// 鉴权在日志块之前执行：通过时把密钥名称并入客户端行（区分请求来源）；
	// 失败时仅打印一行拒绝日志（不输出请求细节）。
	keyName, authOK := requireProxyAuth(w, r)
	if !authOK {
		return
	}
	if rec != nil && keyName != "" {
		rec.setClientKey(keyName)
	}

	ts := time.Now().Format("2006-01-02 15:04:05")
	hasImage := hasImageInBody(body)
	// 每轮请求前空一行，方便区分不同轮次的日志
	fmt.Println("")
	if hasImage {
		fmt.Printf("🖼️ [%s] ===== 客户端 请求 (含图片) =====\n", ts)
	} else {
		fmt.Printf("📤 [%s] ========= 客户端 请求 ==========\n", ts)
	}
	if keyName != "" {
		fmt.Printf("📡 客户端: %s | 🔑 %s | 会话: %s\n", clientIP(r), keyName, sessionID)
	} else {
		fmt.Printf("📡 客户端: %s | 会话: %s\n", clientIP(r), sessionID)
	}
	fmt.Println("方法:", r.Method)
	fmt.Println("路径:", r.URL.Path)
	fmt.Println("查询:", r.URL.RawQuery)
	if cfg.Log_Headers {
		fmt.Println("Headers:", r.Header)
	}
	if cfg.Log_Body {
		fmt.Println("Body:", string(body))
	}
	fmt.Println("================================")

	// 剥离模型名前缀/后缀：客户端会用显示名（含 OpenAI_Prefix/OpenAI_Suffix）发起请求，
	// 必须还原为上游真实模型 ID，否则上游报 model_not_found
	if newBody, changed := stripModelPrefixSuffix(body); changed {
		body = newBody
		if rec != nil {
			rec.addProtection(rtProtModelAlias)
		}
	}

	// 末日循环保护：思考标签消毒（请求侧，ollama cloud 死循环根因防护）
	// 客户端历史里已污染的裸 <thinking>/</thinking> 标签在转发上游前替换为安全文本，
	// 防止上游 prompt 渲染器在裸 </thinking> 处截断 assistant 历史导致死循环
	// 按配置的生效角色过滤（默认只处理 assistant），避免工具输出/用户消息里的
	// 字面标签被反复处理造成误报。
	if thinkTagRequestEnabled() {
		if newBody, changed := sanitizeMessagesThinkTags(body, currentThinkTagRoles()); changed {
			body = newBody
			if rec != nil {
				rec.addProtection(rtProtThinkTagReq)
			}
		}
	}

	// 客户端请求提示词原文替换（先执行，避免后加的模型信息被替换规则的 force/whole 整段覆盖）
	if newBody, changed := applyRequestPromptReplace(body); changed {
		body = newBody
		if rec != nil {
			rec.addProtection(rtProtPromptReplace)
		}
	}

	// 模型上下文信息注入：让 AI 了解自身模型/上下文/输出长度，辅助自我认知（最后执行，保证注入稳定不被替换规则误伤）
	var curModel struct {
		Model string `json:"model"`
	}
	json.Unmarshal(body, &curModel)
	if curModel.Model != "" && cfg.ModelContextPrompt.Enable {
		if newBody, changed := injectModelContextPrompt(body, curModel.Model); changed {
			body = newBody
			if rec != nil {
				rec.addProtection(rtProtCtxInject)
			}
		}
	}

	// 末日循环保护（C 方案）：上一轮流式发生连续重复熔断时，本轮注入复读警告
	if curModel.Model != "" {
		var warnReason string
		if newBody, wr := injectDoomLoopWarning(body, curModel.Model, clientSessionKey(r)); wr != "" {
			body = newBody
			warnReason = wr
		}
		if warnReason == "repeat-warn" {
			if rec != nil {
				rec.addProtection(rtProtWarnInject)
			}
		} else if warnReason == "assistant-loop" {
			if rec != nil {
				rec.addProtection(rtProtAssistantLoop)
			}
		}
	}

	// 世界书：类似 SillyTavern 的 World Info / Lorebook，按聊天历史关键词触发条目并注入请求。
	// 模型设置「允许使用世界书」默认关闭；开启后优先级：模型绑定 > 世界书面板。
	// 在聊天预设之前执行：扫描的是客户端原始对话历史，避免预设注入的内容干扰触发判定。
	if newBody, changed := applyWorldBook(body, r.URL.Path, curModel.Model); changed {
		body = newBody
		if rec != nil {
			rec.addProtection(rtProtWorldBook)
		}
	}

	// 聊天预设：类似 SillyTavern 的聊天预设，按模型生效预设向客户端请求注入消息（含 assistant 预填充）。
	// 模型设置「允许使用聊天预设」默认关闭；开启后优先级：模型绑定 > 聊天预设面板。
	// 放在上下文注入/复读警告之后、视觉代理之前执行：保证预填充位于 messages 末尾（最后一条 assistant）。
	// 带 tools / 工具轮次时 applyChatPreset 会自动跳过预填充，只保留其它注入，避免破坏工具调用输出。
	if newBody, changed := applyChatPreset(body, r.URL.Path, curModel.Model); changed {
		body = newBody
		if rec != nil {
			rec.addProtection(rtProtChatPreset)
		}
	}

	// 视觉代理：主模型不支持图片但配置了 VisionProxyModel 时，
	// 先用代理模型识别图片，再把识别文本合并进请求（图片本身不再转发给主模型）
	if hasImage {
		// 提取请求中的模型 ID
		var reqMeta struct {
			Model string `json:"model"`
		}
		json.Unmarshal(body, &reqMeta)
		if reqMeta.Model != "" {
			// 视觉代理识别用独立 context：识别结果会写入本地缓存复用，
			// 客户端断开不应中断已开始的识别（避免浪费已消耗的识别请求）
			if newBody, proxied := applyVisionProxy(context.Background(), body, reqMeta.Model); proxied {
				body = newBody
				if rec != nil {
					rec.addProtection(rtProtVisionProxy)
				}
				// 客户端已断开：识别结果已缓存，直接返回，不再转发主请求
				if r.Context().Err() != nil {
					return
				}
			}
		}
	}

	// 主模型 GIF 转换（可选）：视觉代理路径已在 applyVisionProxy 内部完成 GIF→PNG 转换，
	// 这里只处理仍然带图片的请求（主模型原生支持视觉 / 未配置视觉代理）。
	// 部分上游不接受 GIF（400 invalid image input），按配置在转发前统一转为 PNG 首帧。
	if curModel.Model != "" {
		if newBody, changed := normalizeGifInBody(body, curModel.Model); changed {
			body = newBody
			if rec != nil {
				rec.addProtection(rtProtGifNormalize)
			}
		}
	}

	// 把 body 放回去，否则后面 handler 读不到
	r.Body = io.NopCloser(bytes.NewBuffer(body))

	// 实时请求查看：记录注入链处理后的转发上游请求体（最终形态）
	if rec != nil {
		rec.setUpstreamBody(body)
	}

	// 路由分发
	// 更新模型参数要这样才生效:
	// 1.删掉模型列表,关闭vscode,防止其读取缓存的模型参数
	// 2.api/show 和 api/tags 都要返回新的模型参数,让vscode认为模型列表发生了变化
	// 3.打开vscode,让其获取新的模型参数
	switch {
	case r.URL.Path == "/api/chat":
		ollamaChat(w, r)
	case r.URL.Path == "/api/version":
		ollamaVersion(w, r)
	case r.URL.Path == "/api/tags":
		ollamaTags(w, r)
	case r.URL.Path == "/api/show":
		ollamaShow(w, r)
	case r.URL.Path == "/api/ps":
		ollamaPS(w, r)
	case r.URL.Path == "/v1/chat/completions":
		openaiChat(w, r)
	case r.URL.Path == "/v1/messages/count_tokens":
		anthropicCountTokens(w, r)
	case r.URL.Path == "/v1/messages":
		anthropicMessages(w, r)
	case r.URL.Path == "/v1/models":
		openaiModels(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/models/"): // OpenAI / Anthropic 单模型查询：GET /v1/models/{model}
		openaiModelGet(w, r, strings.TrimPrefix(r.URL.Path, "/v1/models/"))
	case r.URL.Path == "/models": // VSCode 旧版 API
		openaiModelsLegacy(w, r)
	case strings.HasPrefix(r.URL.Path, "/models/"): // 旧版单模型查询：GET /models/{model}
		openaiModelGet(w, r, strings.TrimPrefix(r.URL.Path, "/models/"))
	// case r.URL.Path == "/api/show": // VSCode 旧版 API
	// 	ollamaShow(w, r)
	default:
		// 记录未知请求
		fmt.Println("========== 未知请求 ==========")
		fmt.Println("路径:", r.URL.Path)
		fmt.Println("方法:", r.Method)
		fmt.Println("================================")

		// 尝试转发到上游（joinUpstreamURL 会剔除重复的 /v1 前缀，
		// 避免 OPENAI_BASE 已含 /v1 时拼出 /v1/v1/xxx 被上游判为 Invalid URL）
		if r.URL.Path != "/" {
			req, _ := http.NewRequest(r.Method, joinUpstreamURL(cfg.OpenAIBase, r.URL.Path), bytes.NewBuffer(body))
			req.Header.Set("Authorization", "Bearer "+cfg.OpenAIKey)
			req.Header.Set("Content-Type", "application/json")

			client := &http.Client{Transport: getSharedTransport()}
			resp, err := client.Do(req)
			if err == nil {
				defer resp.Body.Close()
				raw, _ := io.ReadAll(resp.Body)
				w.Header().Set("Content-Type", "application/json")
				w.Write(raw)
			} else {
				http.NotFound(w, r)
			}
		} else {
			http.NotFound(w, r)
		}
	}
}

// 设置控制台标题
func setCMDTitle(title string) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	setConsoleTitleW := kernel32.NewProc("SetConsoleTitleW")
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	setConsoleTitleW.Call(uintptr(unsafe.Pointer(titlePtr)))
}

// 初始化终端清除函数
func initClear() {
	clear = make(map[string]func()) //初始化它
	clear["linux"] = func() {
		cmd := exec.Command("clear") //Linux 示例，已测试
		cmd.Stdout = os.Stdout
		cmd.Run()
	}
	clear["windows"] = func() {
		cmd := exec.Command("cmd", "/c", "cls") //Windows 示例，已测试
		cmd.Stdout = os.Stdout
		cmd.Run()
	}
}

// 调用终端清除函数
func CallClear() {
	value, ok := clear[runtime.GOOS] //runtime.GOOS -> linux, windows, darwin etc.
	if ok {                          //如果我们为该平台定义了一个明确的函数：
		value() //我们执行它
	} else { //不支持的平台
		panic("您的平台不受支持！我无法清除终端屏幕：(")
	}
}

// 主程序
func main() {
	// 设置窗口标题
	setCMDTitle("🐭 Remote API Convert Ollama by.vancat")

	initClear()
	loadConfig()

	fmt.Println("🐭 Remote API Convert Ollama by.vancat")
	fmt.Println("🔗 上游 OpenAI API: " + cfg.OpenAIBase)
	fmt.Println("🌍 本地 Ollama API: http://" + cfg.IP + ":" + cfg.PORT)
	fmt.Printf("📚 自动清理终端日志: %d 条\n", cfg.Log_Limit)
	fmt.Println("🛡️ 本程序不会保留任何调用记录到本地")

	printConfigHelp()

	printModelAliases()

	fmt.Println("🚀 转换器服务已启动 ~")

	// 注册本地配置管理页面
	http.HandleFunc("/config", handleConfigPage)
	http.HandleFunc("/favicon.ico", handleFavicon)
	http.HandleFunc("/api/config", handleConfigAPI)
	http.HandleFunc("/api/config/auth", apiConfigAuthStatus)
	http.HandleFunc("/api/config/login", apiConfigLogin)
	http.HandleFunc("/api/config/logout", apiConfigLogout)
	http.HandleFunc("/api/config/test", apiTestConfig)
	http.HandleFunc("/api/config/reveal", apiRevealProxyKeys)
	http.HandleFunc("/api/config/ca", apiDownloadCA)
	http.HandleFunc("/api/realtime", handleRealtimeAPI)
	http.HandleFunc("/api/realtime/events", handleRealtimeEvents)

	webHost := cfg.IP
	if webHost == "" || webHost == "0.0.0.0" {
		webHost = "127.0.0.1"
	}
	pwHint := ""
	if cfg.WebConfigPassword != "" {
		pwHint = "（已启用访问密码 🔒）"
	}

	if cfg.ProxyAPIKeyEnabled {
		valid := 0
		for _, e := range cfg.ProxyAPIKeys {
			if e.Enable && e.Key != "" {
				valid++
			}
		}
		if valid > 0 {
			fmt.Printf("🔑 代理请求密钥: 已启用（%d 个密钥，客户端请求需携带 API 密钥，错误密钥返回 401）\n", valid)
		} else {
			fmt.Println("🔑 代理请求密钥: 总开关已开启但无有效密钥，鉴权不会生效，请在配置页设置密钥")
		}
	}

	http.HandleFunc("/", logAllRequests)

	// [高并发稳定性] 不要直接用 http.ListenAndServe —— 它没有任何超时，
	// 慢客户端 / 异常连接会无限堆积 goroutine 与文件句柄，高并发下把进程拖死。
	// 注意：绝对不能设 WriteTimeout，否则 SSE 流式对话与实时记录推送会被中途掐断；
	// 同理不设 ReadTimeout，避免大上下文请求体上传被中途截断。
	// 以上参数来自配置页「服务器超时 ServerTimeout」，修改需重启程序生效
	// （Go 的 http.Server 字段不允许在 Serve 之后修改，无法热更新）。
	st := normalizeServerTimeout(cfg.ServerTimeout)

	// ==================== 入站端口（HTTP / HTTPS / 混合，可任意组合） ====================
	// 证书与监听器只能在启动时构建（http.Server / tls.Config 无法在 Serve 之后替换），
	// 因此「入站加密」相关配置修改需重启程序生效。
	tlsSt := normalizeServerTLS(cfg.ServerTLS)
	ports := []inboundPortSpec{{Role: portRoleHTTP, Port: cfg.PORT}}
	if tlsSt.Enable {
		ports = effectiveInboundPorts(tlsSt, cfg.PORT)
	}

	needTLS := false
	for _, p := range ports {
		if p.needsTLS() {
			needTLS = true
			break
		}
	}

	var inboundTLS *tls.Config
	if needTLS {
		cfgTLS, err := buildInboundTLSConfig(tlsSt, cfg.IP)
		if err != nil {
			fmt.Printf("❌ HTTPS 加密启动失败: %v\n   加密端口已降级为明文 HTTP 服务，请在配置页修正证书设置后重启\n", err)
			for i := range ports {
				ports[i].Role = portRoleHTTP
			}
		} else {
			inboundTLS = cfgTLS
			if info := buildTLSInfo(tlsSt, cfg.IP); info.Fingerprint != "" {
				fmt.Println("🔐 CA 证书指纹: " + info.Fingerprint + "（有效期至 " + info.NotAfter + "）")
				fmt.Println("   客户端信任该 CA 后即可用 https:// 访问；配置页「下载 CA 证书」可直接导出")
				if info.Reissued {
					fmt.Println("🔐 服务器证书: 已用自定义 CA 重签（" + info.CertFile + "）")
				}
				for _, w := range info.Warnings {
					fmt.Println("⚠️ HTTPS 证书提示: " + w)
				}
			}
		}
	}

	// 打印端口清单，并挑一个「最适合浏览器打开配置页」的地址做提示
	webURL := ""
	for _, p := range ports {
		addr := cfg.IP + ":" + p.Port
		switch p.Role {
		case portRoleMixed:
			fmt.Printf("🌐 混合端口: %s（同一端口同时支持 HTTP 与 HTTPS，按首字节自动识别）\n", addr)
			webURL = "https://" + webHost + ":" + p.Port + "/config"
		case portRoleHTTPS:
			if tlsSt.HTTPSRedirect {
				fmt.Printf("🔒 HTTPS 端口: %s（仅加密；用 http:// 访问会自动跳转到 https://）\n", addr)
			} else {
				fmt.Printf("🔒 HTTPS 端口: %s（仅加密；明文请求返回 400）\n", addr)
			}
			webURL = "https://" + webHost + ":" + p.Port + "/config"
		default:
			if inboundTLS == nil {
				fmt.Printf("🔓 HTTP 端口: %s（明文）\n", addr)
			} else {
				fmt.Printf("🔓 HTTP 端口: %s（明文；加密端口在其它端口）\n", addr)
			}
			if webURL == "" {
				webURL = "http://" + webHost + ":" + p.Port + "/config"
			}
		}
	}
	if webURL == "" {
		webURL = "http://" + webHost + ":" + cfg.PORT + "/config"
	}
	fmt.Println("⚙️ 配置管理页面: " + webURL + " " + pwHint)

	// 逐个端口启动监听：第一个在主 goroutine 阻塞，其余在后台 goroutine
	for i, p := range ports {
		serve := func() error { return serveInboundPort(p, st, inboundTLS, tlsSt.HTTPSRedirect) }
		if i == len(ports)-1 {
			if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Printf("服务异常退出: %v\n", err)
			}
			return
		}
		go func(role, port string) {
			if err := serve(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Printf("❌ %s 端口 %s 异常退出: %v\n", role, port, err)
			}
		}(p.Role, p.Port)
	}
}

// serveInboundPort 按端口角色启动监听：
//
//	http  → 纯明文 HTTP
//	https → 纯 TLS；明文请求按 redirect 决定「308 跳转」还是「400 拒绝」
//	mixed → 同端口协议自适应（HTTP 与 HTTPS 共存）
func serveInboundPort(p inboundPortSpec, st ServerTimeout, tlsCfg *tls.Config, redirect bool) error {
	addr := cfg.IP + ":" + p.Port
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Printf("❌ 端口 %s 监听失败（%s）: %v\n", p.Port, p.Role, err)
		return err
	}

	// 超时参数沿用「服务器超时 ServerTimeout」
	var readHeaderTimeout, idleTimeout time.Duration
	if st.LimitReadHeader {
		readHeaderTimeout = time.Duration(st.ReadHeaderTimeoutSec) * time.Second
	}
	if st.LimitIdle {
		idleTimeout = time.Duration(st.IdleTimeoutSec) * time.Second
	}
	// ⚠ MaxHeaderBytes 特殊：Go 把 0 当作「使用 DefaultMaxHeaderBytes(1MB)」而不是不限制，
	// 因此不限制时必须显式给一个极大值（约 2GB）。
	maxHeaderBytes := int(^uint32(0) >> 1)
	if st.LimitMaxHeader {
		maxHeaderBytes = st.MaxHeaderMB << 20
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           nil,               // nil = 使用 http.DefaultServeMux（共享同一套路由）
		ReadHeaderTimeout: readHeaderTimeout, // 0 = 不限制；只限制请求头读取（慢速攻击防护，不影响流式）
		IdleTimeout:       idleTimeout,       // 0 = 不限制；空闲 keep-alive 连接超时回收
		MaxHeaderBytes:    maxHeaderBytes,
	}

	switch p.Role {
	case portRoleMixed:
		if tlsCfg == nil {
			return srv.Serve(ln)
		}
		return srv.Serve(newMixedListener(ln, tlsCfg, p.Port))
	case portRoleHTTPS:
		if tlsCfg == nil {
			return srv.Serve(ln)
		}
		return srv.Serve(newHTTPSPortListener(ln, tlsCfg, redirect, p.Port))
	default:
		return srv.Serve(ln)
	}
}
