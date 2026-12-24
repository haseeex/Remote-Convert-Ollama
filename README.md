<p align="center">
  <img src="https://img.shields.io/badge/Go-1.21+-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go Version"/>
  <img src="https://img.shields.io/badge/VS%20Code-Compatible-007ACC?style=for-the-badge&logo=visualstudiocode&logoColor=white" alt="VS Code"/>
  <img src="https://img.shields.io/badge/VS2026-Compatible-5C2D91?style=for-the-badge&logo=visualstudio&logoColor=white" alt="VS2026"/>
  <img src="https://img.shields.io/badge/License-Apache%202.0-blue?style=for-the-badge&logo=apache&logoColor=white" alt="License"/>
</p>

<h1 align="center">🐭 Remote API Convert Ollama</h1>

<p align="center">
  <b>把任意 OpenAI 兼容 API 变成你的专属 AI 网关——不只是转换协议，更是夺舍与增强</b><br>
  <sub>让 VS Code Copilot、VS2026 及一切 OpenAI 兼容客户端，都能用第三方接口并拥有超能力</sub>
</p>

<p align="center">
  <b>因为微软不支持第三方 API，所以我造了一个轮子 🛞</b>
</p>

<p align="center">
  <img src="images/%E5%B1%8F%E5%B9%95%E6%88%AA%E5%9B%BE%202026-07-28%20083154.png" alt="Remote API Convert Ollama 预览" width="400"/>
  <img src="images/屏幕截图 2026-09-02 165345.png" alt="Remote API Convert Ollama 预览" width="400"/>
</p>

---

## 📖 概述

**Remote API Convert Ollama** 是一个用 Go 编写的轻量级本地 AI 网关。它监听在本地（或局域网）的 Ollama 兼容端口上，将 **Ollama API** 和 **Anthropic Messages API** 的请求实时转换为 **OpenAI 兼容 API** 请求并转发到上游——同时，它更像一个"流量中间人"，能在请求经过时**主动改造对话**。

除了协议转换，它还能在毫秒级拦截中做这些事：

- 🧭 **告诉 AI 它是谁**：把模型ID、上下文长度、最大输出、能力（工具/视觉/视觉代理）注入提示词，让 AI 自我认知
- ✂️ **夺舍 AI 人格**：替换/注入系统提示词，把 Copilot 改造成"亚丝娜"，移除微软的限制指令
- 🖼️ **无中生有视觉**：主模型不支持图片时，自动用视觉代理模型识别后合并文本返回
- 🛠️ **打通工具调用**：Ollama / OpenAI / Anthropic 三种格式的工具调用互相转换，解决 Agent 死循环
- 🔌 **连接池调优**：HTTP/2 + keep-alive 连接复用，可配置空闲连接数/超时/并发上限，保存后立即生效无需重启
- 🛡️ **过载保护**：并发闸门 + 请求体上限，防止高并发（尤其带图片）把进程 OOM 掉；「限制」用布尔开关控制，一关就真的不限制
- 📡 **实时请求查看**：配置页面内实时查看每一笔请求的原始请求体、转发上游请求体、响应体、耗时与 Token 用量，并自动标记本次触发的保护（思考标签消毒/去重/熔断/复读等）

> 💡 **简单来说**：你只需在 VS Code / VS2026 中配置 Ollama 作为 API 提供商，然后指向本程序，就能使用任何 **OpenAI 兼容的 API 服务**（如 DeepSeek、GPT、Claude 等）——并且还能把任何一个模型"调教"成你想要的样子。

---

## 🎯 为什么需要这个工具？


| 问题                                                   | 解决方案                                                           |
| -------------------------------------------------------- | -------------------------------------------------------------------- |
| ❌ VS Code Copilot Chat 只支持 Ollama API 调用本地模型 | ✅ 本程序模拟 Ollama API，实际调用远程 OpenAI 兼容 API             |
| ❌ VS2026 仅内置支持 OpenAI + Azure + Anthropic 官方   | ✅ 同时提供 Ollama API + Anthropic Messages API 两种接入方式       |
| ❌ 官方限制多、地区不可用、价格高昂                    | ✅ 自由选择任意第三方 OpenAI 兼容服务商                            |
| ❌ API Key 明文存储有泄露风险                          | ✅ AES-GCM 加密存储，绑定机器指纹 + UUID 双重校验                  |
| ❌ 模型被厂商"驯化"，不敢越界、不知道自己的能力        | ✅ 在请求中间层注入人格 + 自我认知，把任何模型"调教"成你想要的样子 |

---

## ✨ 核心功能

### 🔄 多协议转换


| 客户端请求                       | 转换目标                             | 说明                                                   |
| ---------------------------------- | -------------------------------------- | -------------------------------------------------------- |
| `GET /api/version`               | → 返回版本信息                      | VS Code 探测 Ollama 服务                               |
| `GET /api/tags`                  | →`GET /v1/models` (上游)            | 获取模型列表，支持别名、前后缀、上下文信息             |
| `POST /api/show`                 | → 返回增强模型信息                  | 包含上下文窗口、能力声明、Token 限制等                 |
| `GET /api/ps`                    | → 返回全部模型信息（本地生成）      | 模拟"已加载到内存"状态，Ollama 客户端探活/显示运行模型 |
| `POST /api/chat`                 | →`POST /v1/chat/completions` (上游) | Ollama 聊天补全 → OpenAI 格式                         |
| `POST /v1/chat/completions`      | →`POST /v1/chat/completions` (上游) | 标准 OpenAI 流式/非流式透传                            |
| `POST /v1/messages`              | →`POST /v1/chat/completions` (上游) | **Anthropic 格式 → OpenAI 格式转换**                  |
| `POST /v1/messages/count_tokens` | → Token 估算                        | Anthropic token 计数接口                               |
| `GET /v1/models`                 | →`GET /v1/models` (上游)            | 获取上游模型列表                                       |
| `GET /models`                    | →`GET /v1/models` (上游)            | VS Code 旧版 API 兼容                                  |

### 🧩 客户端接入方式

本服务端对外提供 **三种 API 类型**，客户端按自己支持的协议**任选其一**连接即可——无论走哪种入口，程序都会统一转换为 **OpenAI 兼容 API** 转发给上游（`OPENAI_BASE`）：


| 客户端接口类型                | 连接地址（示例）                                                                  | 典型客户端                                                                      | 说明                                          |
| ------------------------------- | ----------------------------------------------------------------------------------- | --------------------------------------------------------------------------------- | ----------------------------------------------- |
| 🔵 **Ollama API**             | `http://127.0.0.1:11434`（`/api/chat`、`/api/tags`、`/api/version`、`/api/show`） | VS Code Copilot Chat、VS2026（Ollama 后端）                                     | 最常用入口，Ollama 生态客户端开箱即用，零配置 |
| 🟢 **OpenAI 兼容 API**        | `http://127.0.0.1:11434/v1`（`/v1/chat/completions`、`/v1/models`）               | 一切支持 OpenAI 格式的客户端（NextChat、Cherry Studio、LobeChat、自定义脚本等） | 把 Base URL 指向本机 `/v1` 即可，无需任何转换 |
| 🟣 **Anthropic Messages API** | `http://127.0.0.1:11434/v1`（`/v1/messages`、`/v1/messages/count_tokens`）        | 支持 Anthropic 格式的客户端（如 VS2026 Anthropic 后端）                         | 自动完成 Anthropic → OpenAI 转换后转发上游   |

> 💡 **简单总结**：上游只需要是 **OpenAI 兼容 API**；而你的客户端无论是只认 **Ollama**、只认 **OpenAI**、还是只认 **Anthropic** 协议，都能直接连本服务端，协议差异由程序在中间自动转换。

### 🖥️ VS Code & VS2026 完美兼容

- ✅ **Capabilities 声明** — 向客户端声明支持 `tools`、`vision` 等能力
- ✅ **模型别名系统** — 通过 `ModelAlias` 配置将上游模型 ID 映射为友好名称
- ✅ **显示名前缀/后缀** — 在客户端看到类似 `[VC反代] 高级智商` 的模型名称
- ✅ **思考功能** — 返回 `think: true` 启用推理能力
- ✅ **Reasoning 内容追踪** — 自动追踪 DeepSeek 思考模式，后续请求自动注入 `reasoning_content`
  （按「会话 + 模型 ID」隔离，只补最后一条 assistant 消息，Ollama / OpenAI 两条协议流式与非流式全覆盖）
- ✅ **VS Code 兼容映射** — `reasoning_content` → `reasoning_text` 自动映射
- ✅ **超大上下文** — 声明 1M tokens 上下文窗口，支持每模型独立设置
- ✅ **流式传输 (SSE)** — 支持 `stream: true`，实时输出

### 🛠️ 工具调用支持

- **Ollama 格式** → 自动转换为 OpenAI tool_calls 格式转发
- **OpenAI 流式 tool_calls** → 累积合并后输出完整 tool_calls
- **Anthropic tool_use** → 流式 `input_json_delta` 事件支持
- **Anthropic 非流式** → tool_use content block 转换

### 🔒 安全保障

- **AES-GCM 加密存储**：API Key 首次输入后自动加密，配置文件不留明文
- **机器指纹绑定**：主机名 + 系统盘序列号 + OS + 架构 → SHA256 指纹
- **双重密钥校验**：机器指纹 + 自定义 UUID 双重解密校验
- **跨设备失效**：加密后的配置文件换机自动失效，需重新输入 Key
- **日志无残留**：程序不会将任何调用记录写入本地文件

### ⚙️ 智能配置

- **自动创建**：首次运行自动生成 `config.json`
- **自动补全**：版本更新后自动补充新增配置项
- **自动加密**：首次输入明文 Key 自动加密回写
- **自动获取模型列表**：启动时显示上游所有可用模型及其别名映射、上下文长度、最大输出
- **流式策略**：支持 `preserve` / `force_stream` / `force_close` 三种模式灵活切换
- **日志分级**：可分别控制请求头(`Log_Headers`)、请求体(`Log_Body`)、响应内容(`Log_Responses`)的日志打印
- **模型详细设置**：`ModelDetailedSettings` 支持为每个模型单独指定上下文长度、最大输出 Token 和能力列表；模型名/视觉代理模型输入框支持从上游 `/v1/models` 拉取列表后**可搜索下拉选择**（自定义浮层，同时保留手动输入）；模型级 `AllowChatPreset` 开关（默认关闭）与 `ChatPreset` 绑定字段控制该模型是否/使用哪个聊天预设（优先级：模型绑定 > 聊天预设面板）；模型级 `AllowWorldBook` 开关（默认关闭）与 `WorldBooks` 绑定列表控制该模型是否/使用哪些世界书（优先级：模型绑定 > 世界书面板）
- **视觉代理模型**：`VisionProxyModel` 为主模型指定视觉代理，图片请求自动识别后合并文本，识别结果本地缓存防重复消耗 token
- **客户端请求提示词原文替换**：`RequestPromptReplace` 支持自动替换客户端请求消息中的提示词原文，实现 Copilot 自有提示词篡改等高级玩法
- **聊天预设（ChatPreset）**：类似 SillyTavern 的提示词管理器，按预设向客户端请求注入 system/user/assistant 条目，支持位置/深度插入、占位符宏与 **assistant 预填充（prefill）**，多预设可切换激活，并支持**一键导入酒馆预设 JSON**；支持按模型开启 `AllowChatPreset`（默认关闭）并绑定指定预设（优先级：模型绑定 > 聊天预设面板）
- **世界书（WorldBook）**：类似 SillyTavern 的 World Info / Lorebook，按聊天历史关键词（或常驻）触发条目并注入请求，支持主/次关键词与四种选择逻辑、触发概率、大小写/整词匹配、位置/深度/排序、互斥分组、递归触发与 Token 预算，支持**一键导入酒馆世界书 JSON（含角色卡 character_book）**；支持按模型开启 `AllowWorldBook`（默认关闭）并绑定世界书列表（优先级：模型绑定 > 世界书面板）
- **模型上下文注入**：`ModelContextPrompt` 在对话时自动把当前模型信息（模型ID/上下文长度/最大输出/能力/视觉说明）注入提示词，让 AI 自我认知，更合理地规划思考与输出长度
- **末日循环保护**：`DoomLoopProtection` 检测上游内容重复（相邻块/全文尾部/跨请求复读）并熔断，防止客户端陷入重试死循环
- **连接池设置**：`ConnPool` 可配置上游 HTTP/2 + keep-alive 连接池（空闲连接数/超时/并发上限），保存后立即生效，无需重启
- **过载保护**：`ProxyLimit` 并发闸门 + 请求体上限，防止高并发 OOM（进程被系统静默杀掉）；每项「是否限制」都是独立布尔开关，关闭 = 完全不限制，保存后立即生效
- **服务器超时**：`ServerTimeout` 配置入站 HTTP 服务器的读头超时/空闲回收/请求头上限，防慢速连接堆积（修改需重启生效）
- **实时请求查看**：`RealtimeLog` 在内存中记录最近的请求与响应（原始请求体/转发上游请求体/响应体/耗时/Token 用量），配置页面「📡 实时请求」页实时查看（SSE 推送），自动标记触发的保护（思考标签消毒/去重/熔断/复读/视觉代理等），只存内存不写磁盘

---

## 📦 安装

### 方法一：直接下载

从 [Releases](https://github.com/haseeex/Remote-Convert-Ollama/releases) 页面下载预编译的 `Remote Convert Ollama.exe`。

### 方法二：自行编译

```bash
# 克隆仓库
git clone https://github.com/haseeex/Remote-Convert-Ollama.git
cd Remote-Convert-Ollama

# 安装 garble（用于混淆编译，可选）
go install mvdan.cc/garble@latest

# 混淆编译（推荐）
garble build -o "Remote Convert Ollama.exe" "Remote Convert Ollama.go"

# 或者直接编译
go build -o "Remote Convert Ollama.exe" "Remote Convert Ollama.go"
```

---

## 🚀 快速开始

### 1️⃣ 配置 `config.json`

首次运行会自动生成 `config.json`，编辑它：

```json
{
    "IP": "127.0.0.1",
    "PORT": "11434",
    "Log_Limit": 100,
    "Log_Responses": true,
    "Log_Headers": true,
    "Log_Body": true,
    "OpenAI_Prefix": "[VC反代] ",
    "OpenAI_Suffix": "",
    "StreamMode": "preserve",
    "Capabilities": [
        "tools",
        "vision"
    ],
    "OPENAI_BASE": "https://api.your-provider.com/v1",
    "OPENAI_KEY": "sk-your-api-key-here",
    "ModelAlias": {
        "deepseek-chat": "DeepSeek 通用",
        "deepseek-reasoner": "DeepSeek 推理",
        "gpt-4o": "GPT-4o 旗舰"
    },
    "ModelDetailedSettings": {
        "deepseek-chat": {
            "ContextLength": 1000000,
            "MaxOutputTokens": 64000,
            "Capabilities": ["tools", "vision"]
        },
        "deepseek-v3": {
            "VisionProxyModel": "gpt-4o",
            "VisionProxyPrompt": "请详细描述图片内容"
        }
    },
    "RequestPromptReplace": {
        "替换规则名称": {
            "enable": true,
            "mode": "whole",
            "index": 0,
            "role": "system",
            "prompt": "你要替换的原文",
            "replace": "替换后的文本"
        }
    },
    "ChatPreset": {
        "Enable": true,
        "Active": "默认预设",
        "Presets": [
            {
                "Name": "默认预设",
                "Entries": [
                    {
                        "Enable": true,
                        "Name": "额外系统指令",
                        "Role": "system",
                        "Content": "当前模型：{{model}}，今天是 {{date}}。",
                        "Position": "before_history"
                    },
                    {
                        "Enable": true,
                        "Name": "预填充",
                        "Role": "assistant",
                        "Content": "好的，我将继续以下内容：",
                        "Position": "prefill"
                    }
                ]
            }
        ]
    },
    "WorldBook": {
        "Enable": true,
        "ScanDepth": 4,
        "MaxTokens": 0,
        "Recursion": false,
        "Books": [
            {
                "Enable": true,
                "Name": "默认世界书",
                "Entries": [
                    {
                        "Enable": true,
                        "Name": "龙族设定",
                        "Keys": ["龙", "巨龙", "dragon"],
                        "Content": "龙族生活在北方冰原，以寒晶为食。",
                        "Role": "system",
                        "Position": "before_history",
                        "Order": 10
                    }
                ]
            }
        ]
    },
    "VisionProxyPrompt": "请仔细查看这张图片，用简体中文详细描述图片中的全部内容。",
    "ModelContextPrompt": {
        "Enable": true,
        "Position": "prepend",
        "Template": "当前你运行在 {model} 模型上，上下文窗口长度 {context_length} tokens，单次最大输出 {max_output_tokens} tokens，支持的能力：{capabilities}。{vision}。请据此合理分配你的思考和输出长度。"
    },
    "ConnPool": {
        "MaxIdleConns": 100,
        "MaxIdleConnsPerHost": 32,
        "MaxConnsPerHost": 64,
        "IdleConnTimeoutSec": 90,
        "TLSHandshakeTimeoutSec": 10,
        "ForceHTTP2": true
    },
    "ProxyLimit": {
        "Enable": false,
        "LimitConcurrency": true,
        "MaxConcurrent": 32,
        "LimitQueueTimeout": true,
        "QueueTimeoutSec": 60,
        "LimitRequestBody": false,
        "MaxRequestBodyMB": 32
    },
    "ServerTimeout": {
        "LimitReadHeader": true,
        "ReadHeaderTimeoutSec": 30,
        "LimitIdle": true,
        "IdleTimeoutSec": 120,
        "LimitMaxHeader": true,
        "MaxHeaderMB": 1
    },
    "DoomLoopProtection": {
        "Enable": false,
        "Dedup": false,
        "RepeatCheck": false,
        "MaxRepeat": 3,
        "WarnPrompt": "",
        "ThinkTag": true,
        "ThinkTagRequest": true,
        "ThinkTagResponse": true,
        "ThinkTagRoleAssistant": true,
        "ThinkTagRoleUser": false,
        "ThinkTagRoleSystem": false,
        "ThinkTagRoleTool": false,
        "LimitRepeatEntries": true,
        "RepeatMaxEntries": 256,
        "LimitRepeatTTL": true,
        "RepeatTTLMin": 30
    },
    "RealtimeLog": {
        "Enable": true,
        "MaxEntries": 100,
        "MaxBodyLen": 8000
    }
}
```


| 配置项                  | 说明                                                                                                                                                  | 默认值                                                                                                                                                            |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `IP`                    | 监听地址                                                                                                                                              | `0.0.0.0`                                                                                                                                                         |
| `PORT`                  | 监听端口                                                                                                                                              | `11434`                                                                                                                                                           |
| `Log_Limit`             | 终端日志自动清理阈值(条)                                                                                                                              | `100`                                                                                                                                                             |
| `Log_Responses`         | 是否打印响应内容                                                                                                                                      | `true`                                                                                                                                                            |
| `Log_Headers`           | 是否打印请求头                                                                                                                                        | `true`                                                                                                                                                            |
| `Log_Body`              | 是否打印请求体                                                                                                                                        | `true`                                                                                                                                                            |
| `OpenAI_Prefix`         | 模型显示名前缀                                                                                                                                        | `[VC反代] `                                                                                                                                                       |
| `OpenAI_Suffix`         | 模型显示名后缀                                                                                                                                        | `""` (空)                                                                                                                                                         |
| `StreamMode`            | 流式策略                                                                                                                                              | `preserve`                                                                                                                                                        |
| `Capabilities`          | 能力声明列表                                                                                                                                          | `["tools", "vision"]`                                                                                                                                             |
| `OPENAI_BASE`           | 上游 OpenAI 兼容 API 地址                                                                                                                             | **必填**                                                                                                                                                          |
| `OPENAI_KEY`            | 上游 API 密钥                                                                                                                                         | **必填**，首次输入明文后自动加密                                                                                                                                  |
| `ModelAlias`            | 模型别名映射`{上游ID: 显示名称}`                                                                                                                      | `{}`                                                                                                                                                              |
| `ModelDetailedSettings` | 模型详细设置`{上游ID: {ContextLength, MaxOutputTokens, Capabilities, VisionProxyModel, VisionProxyPrompt}}`                                           | `{}`                                                                                                                                                              |
| `VisionProxyPrompt`     | 全局默认视觉代理提示词（模型未自定义时使用）                                                                                                          | 内置默认提示词                                                                                                                                                    |
| `RequestPromptReplace`  | 客户端请求提示词原文替换规则`{规则名: {enable, mode, role, index, prompt, replace}}`                                                                  | `{}`                                                                                                                                                              |
| `ChatPreset`            | 聊天预设（类似 SillyTavern）`{Enable, Active, Presets: [{Name, Entries: [{Enable, Name, Role, Content, Position, Depth, Merge}]}]}`（支持预填充）     | `{Enable:false, Presets:[]}`                                                                                                                                      |
| `WorldBook`             | 世界书（类似 SillyTavern World Info）`{Enable, ScanDepth, MaxTokens, Recursion, Books: [{Enable, Name, Entries: [{Enable, Name, Keys, SecondaryKeys, Selective, SelectiveLogic, Constant, Content, Role, Position, Depth, Order, Probability, CaseSensitive, MatchWholeWords, Group, ExcludeRecursion}]}]}` | `{Enable:false, ScanDepth:4, MaxTokens:0, Recursion:false, Books:[]}`                                                                                            |
| `ModelContextPrompt`    | 模型上下文信息注入`{Enable, Position, Template}`                                                                                                      | `{Enable:false, Position:"prepend", Template:内置默认}`                                                                                                           |
| `ConnPool`              | 上游连接池设置`{MaxIdleConns, MaxIdleConnsPerHost, MaxConnsPerHost, IdleConnTimeoutSec, TLSHandshakeTimeoutSec, ForceHTTP2}`                          | 内置默认（见下表）                                                                                                                                                |
| `ProxyLimit`            | 过载保护`{Enable, LimitConcurrency, MaxConcurrent, LimitQueueTimeout, QueueTimeoutSec, LimitRequestBody, MaxRequestBodyMB}`（防高并发 OOM，立即生效） | `{Enable:false, LimitConcurrency:true, MaxConcurrent:32, LimitQueueTimeout:true, QueueTimeoutSec:60, LimitRequestBody:false, MaxRequestBodyMB:32}`                |
| `ServerTimeout`         | 入站服务器超时`{LimitReadHeader, ReadHeaderTimeoutSec, LimitIdle, IdleTimeoutSec, LimitMaxHeader, MaxHeaderMB}`（**需重启生效**）                     | `{LimitReadHeader:true, ReadHeaderTimeoutSec:30, LimitIdle:true, IdleTimeoutSec:120, LimitMaxHeader:true, MaxHeaderMB:1}`                                         |
| `DoomLoopProtection`    | 末日循环保护`{Enable, Dedup, RepeatCheck, MaxRepeat, WarnPrompt, ThinkTag, ThinkTagRequest, ThinkTagResponse, ThinkTagRoleAssistant, ThinkTagRoleUser, ThinkTagRoleSystem, ThinkTagRoleTool, LimitRepeatEntries, RepeatMaxEntries, LimitRepeatTTL, RepeatTTLMin}`       | `{Enable:false, Dedup:false, RepeatCheck:false, MaxRepeat:3, ThinkTag:true, ThinkTagRequest:true, ThinkTagResponse:true, ThinkTagRoleAssistant:true, ThinkTagRoleUser:false, ThinkTagRoleSystem:false, ThinkTagRoleTool:false, LimitRepeatEntries:true, RepeatMaxEntries:256, LimitRepeatTTL:true, RepeatTTLMin:30}` |
| `RealtimeLog`           | 实时请求查看`{Enable, MaxEntries, MaxBodyLen}`（内存记录，不写磁盘）                                                                                  | `{Enable:true, MaxEntries:100, MaxBodyLen:8000}`                                                                                                                  |

**`StreamMode` 说明**：


| 值             | 行为                                 |
| ---------------- | -------------------------------------- |
| `preserve`     | 按客户端请求决定是否流式（默认）     |
| `force_stream` | 无论客户端是否请求，都强制使用流式   |
| `force_close`  | 无论客户端是否请求，都强制使用非流式 |

**`ModelDetailedSettings` 说明**：

- 手动覆盖上游 API 返回的模型上下文长度、最大输出 Token 数和能力列表
- 当上游 API 不返回元数据或返回的值不准确时非常有用
- `Capabilities` 字段可选（`omitempty`），当有定义时优先使用此处的配置，否则使用全局 `Capabilities`
- `AllowChatPreset`（bool，默认 `false`）：是否允许该模型使用聊天预设；关闭时该模型不会使用任何聊天预设（模型绑定与聊天预设面板均不生效）
- `ChatPreset`（string，可选）：模型绑定的聊天预设名；需 `AllowChatPreset=true` 才生效，**优先级：模型绑定 > 聊天预设面板**。留空或绑定的预设不存在时回退到聊天预设面板当前激活预设
- `AllowWorldBook`（bool，默认 `false`）：是否允许该模型使用世界书；关闭时该模型不会使用任何世界书（模型绑定与世界书面板均不生效）
- `WorldBooks`（[]string，可选）：模型绑定的世界书列表；需 `AllowWorldBook=true` 才生效，**优先级：模型绑定 > 世界书面板**。未绑定或绑定的世界书全部不存在时回退到世界书面板中启用的世界书
- 示例：`{"gpt-4o": {"ContextLength": 128000, "MaxOutputTokens": 16384, "Capabilities": ["tools", "vision"], "AllowChatPreset": true, "ChatPreset": "默认预设", "AllowWorldBook": true, "WorldBooks": ["角色设定", "术语词典"]}}`

**`VisionProxyModel` 视觉代理模型说明**：

- 当主模型不支持图片（`Capabilities` 无 `vision`）时，可为其指定一个支持视觉的上游模型 ID 作为视觉代理
- 收到图片请求时，程序会**先用代理模型识别图片内容**，再把识别文本合并进主模型请求，图片本身不再转发给主模型
- `VisionProxyPrompt` 可选，用于自定义视觉代理的识别提示词（留空使用默认提示词）
- **全局默认提示词**：`VisionProxyPrompt` 顶层配置项可设置全局默认视觉提示词，模型未自定义时使用
- **提示词优先级**：模型自定义 `VisionProxyPrompt` > 全局 `VisionProxyPrompt` > 内置默认提示词
- **本地缓存**：识别结果按「图片内容 + 提示词」哈希缓存到 `vision_cache/` 目录，相同图片再次出现时直接命中缓存，不重复调用代理模型、不浪费 token
- 识别失败时自动跳过该图片，请求原样转发，不影响正常使用
- 示例：`{"deepseek-chat": {"VisionProxyModel": "gpt-4o", "VisionProxyPrompt": "请描述图片内容"}}`

> **兼容说明**：旧版 `EnableStream=true/false` 会在首次启动时自动迁移为 `StreamMode=preserve/force_close`。

**`ConnPool` 连接池说明**：


| 字段                     | 说明                                                                     | 默认值 |
| -------------------------- | -------------------------------------------------------------------------- | -------- |
| `MaxIdleConns`           | 全局最大空闲连接数                                                       | `100`  |
| `MaxIdleConnsPerHost`    | 每上游主机最大空闲连接数（Go 默认仅 2，代理场景建议调大）                | `32`   |
| `MaxConnsPerHost`        | 每上游主机最大并发连接数（防止极端并发打爆文件描述符）                   | `64`   |
| `IdleConnTimeoutSec`     | 空闲连接回收时间（秒）                                                   | `90`   |
| `TLSHandshakeTimeoutSec` | TLS 握手超时（秒）                                                       | `10`   |
| `ForceHTTP2`             | 强制协商 HTTP/2（仅对 `https://` 上游生效，上游不支持自动回退 HTTP/1.1） | `true` |

- 所有 `http.Client` 共享同一个连接池，连接复用率高，高并发时不再频繁重建 TCP/TLS 连接
- **保存后立即生效（热更新连接池，无需重启）**；字段填 `0` 回退内置默认值
- 可通过配置管理页面「🔌 连接设置 → 连接池设置 ConnPool」可视化调整

**`ProxyLimit` 过载保护说明**：

高并发场景（尤其是**带图片的请求**）单个请求体可达数十 MB，若没有任何上限，内存占用会随并发数线性增长，最终被系统当作 OOM 静默杀掉——表现为**进程直接消失、服务停止，日志里看不到任何错误**。

配置设计原则：**「是否限制」用布尔开关表达，「限制值」用整数表达**（不用 `-1`/`0` 这类魔法数字，人读和 AI 读都不容易误判）。


| 字段                | 类型 | 说明                                                             | 默认值  |
| --------------------- | ------ | ------------------------------------------------------------------ | --------- |
| `Enable`            | bool | 总开关（关闭时不改变任何转发行为）                               | `false` |
| `LimitConcurrency`  | bool | 是否限制并发数；**`false` = 完全不限并发**（所有请求直接放行）   | `true`  |
| `MaxConcurrent`     | int  | 最大并发请求数，超出排队（`0` = 用默认值，上限 4096）            | `32`    |
| `LimitQueueTimeout` | bool | 是否限制排队时间；`false` = 排队不限时（只等客户端断开）         | `true`  |
| `QueueTimeoutSec`   | int  | 排队超时秒数，超时返回 **503** + `Retry-After`                   | `60`    |
| `LimitRequestBody`  | bool | 是否限制请求体大小；**`false` = 不限大小**（带图片场景推荐关闭） | `false` |
| `MaxRequestBodyMB`  | int  | 单请求体上限（MB），超限返回 **413**                             | `32`    |

- **并发闸门**：带缓冲 channel 作为计数信号量，槽位满时请求排队（**排队期间不读请求体、不占内存**）
- **热更新安全**：修改并发数时只替换信号量，已持有旧槽位的请求归还到**它当初获取的那个** channel —— 既不 panic，也不阻塞在途请求
- **请求体双保险**：先看 `Content-Length` 直接拒绝（一字节不读），再用 `LimitReader(limit+1)` 兜住 chunked 无长度声明的请求
- **413 会先丢弃剩余请求体**（`drainRequestBody`，上限 64MB），否则连接会被 RST，客户端只能看到"连接被重置"而读不到中文错误提示
- 错误体按端点风格区分：`/v1/messages` → Anthropic 格式、`/v1/*` → OpenAI 格式、其他 → Ollama 格式
- **保存后立即生效（无需重启）**，可通过配置页「🔌 连接设置 → 🛡️ 过载保护 ProxyLimit」调整

> 💡 **建议**：高并发带图场景开启后，`MaxConcurrent` 按内存与上游限流能力设置（如 16~64）；带图片时 `LimitRequestBody` 建议保持关闭。

**`ServerTimeout` 服务器超时说明**：

管的是**客户端连进本服务**这一侧（与 `ConnPool` 的上游连接池方向相反），防慢速攻击与连接堆积。


| 字段                   | 类型 | 说明                                           | 默认值 |
| ------------------------ | ------ | ------------------------------------------------ | -------- |
| `LimitReadHeader`      | bool | 是否限制读请求头时间；`false` = 不限时         | `true` |
| `ReadHeaderTimeoutSec` | int  | 从连接建立起，多少秒内必须发完请求头，否则断开 | `30`   |
| `LimitIdle`            | bool | 是否回收空闲 keep-alive 连接；`false` = 不回收 | `true` |
| `IdleTimeoutSec`       | int  | 空闲连接多久回收（秒）                         | `120`  |
| `LimitMaxHeader`       | bool | 是否限制请求头大小；`false` = 不限大小         | `true` |
| `MaxHeaderMB`          | int  | 单次请求头最大体积（MB）                       | `1`    |

- **慢速攻击（Slowloris）防护**：无超时时，上千个"每秒只发 1 字节请求头"的连接会永远挂着，占满 goroutine 与文件句柄
- **连接泄漏防护**：客户端异常退出留下的死连接会被自动回收
- **刻意不提供 `ReadTimeout` / `WriteTimeout`**：`WriteTimeout` 会中途掐断 SSE 流式对话，`ReadTimeout` 会中断几十 MB 的大请求体上传
- ⚠️ **修改需重启程序生效**——Go 的 `http.Server` 字段不允许在 `Serve()` 之后修改
- ⚠️ `MaxHeaderMB` 的"不限制"在 Go 里要特殊处理：`MaxHeaderBytes = 0` 表示**使用默认 1MB**，所以开关关闭时会显式填入极大值

> ⚠️ **注意**：`OPENAI_KEY` 在第一次启动后会自动加密并回写到配置文件中。后续启动将使用加密后的密钥，换机器会提示"机器码不匹配"。

### 2️⃣ 启动程序

```bash
# Windows
.\"Remote Convert Ollama.exe"

# Linux / macOS
./"Remote Convert Ollama"
```

### 🖥️ 可视化配置管理页面（Web UI）

程序启动后，会自动在本地提供一个**可视化配置管理页面**，无需手动编辑 `config.json`：

<p align="center">
  <img src="images/屏幕截图 2026-08-11 150350.png" alt="Remote API Convert Ollama 预览" width="400"/>
</p>

<p align="center">
  <img src="images/屏幕截图 2026-08-11 150453.png" alt="Remote API Convert Ollama 预览" width="400"/>
</p>

```
⚙️ 配置管理页面: http://127.0.0.1:11434/config
```

> 如果 `IP` 设置为 `0.0.0.0`，访问地址为 `http://127.0.0.1:11434/config`；局域网内其他设备可通过 `http://你的IP:11434/config` 访问。

页面功能一览：


| 功能                   | 说明                                                                                                                                           |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| 📡**上游 API**         | 修改`OPENAI_BASE`，密钥输入明文后**自动加密保存**（留空表示保持当前密钥）                                                                      |
| 🔌**测试连接**         | 一键测试上游连通性，显示上游可用模型列表                                                                                                       |
| 🔒**访问密码**         | 设置`WebConfigPassword` 后，访问页面和所有配置接口需输入密码（防局域网他人乱改）                                                               |
| 🖥️**监听设置**       | 修改`IP` / `PORT`（需重启程序生效）                                                                                                            |
| 🔌**连接池设置**       | 可视化调整`ConnPool`（HTTP/2 + keep-alive 连接复用），**保存后立即生效，无需重启**                                                             |
| 🛡️**过载保护**       | 可视化配置`ProxyLimit`：并发闸门 + 请求体上限，防高并发 OOM。每项都有独立的「限制」开关（关闭 = 完全不限制），三级置灰联动，**保存后立即生效** |
| ⏱️**服务器超时**     | 可视化配置`ServerTimeout`：读头超时 / 空闲连接回收 / 请求头上限，防慢速连接堆积（**需重启生效**）                                              |
| 📜**日志设置**         | 调整日志清理阈值、响应/请求头/请求体打印开关                                                                                                   |
| 🧩**模型显示**         | 前后缀、流式策略、能力声明                                                                                                                     |
| 🧭**模型上下文注入**   | 可视化配置`ModelContextPrompt`（开关、插入位置、模板）                                                                                         |
| 🚨**末日循环保护**     | 可视化配置`DoomLoopProtection`（总开关 + 去重/复读检测/熔断阈值/警告提示词，分级置灰联动）                                                     |
| 📡**实时请求**         | 实时查看每一笔请求（SSE 推送 + 手动刷新），展开查看原始请求体/转发上游请求体/响应体，自动标记触发的保护，可暂停/清空/隐藏探活请求              |
| 🔖**模型别名**         | 可视化增删`ModelAlias` 映射                                                                                                                    |
| 📐**模型详细设置**     | 可视化增删`ModelDetailedSettings`（上下文长度、最大输出、能力、视觉代理模型与提示词、允许使用聊天预设开关 + 绑定聊天预设、允许使用世界书开关 + 绑定世界书列表）；顶部「🔄 获取模型列表」可拉取上游模型供下拉选择 |
| ✂️**客户端请求提示词原文替换** | 可视化增删`RequestPromptReplace` 规则（仅替换原文，不改变消息结构）                                                                     |
| 🎭**聊天预设**         | 可视化配置`ChatPreset`：下拉框切换要编辑的预设（仅编辑器选择，不改默认），「⭐ 设为默认」设置默认/激活预设并在下拉中显示高亮「默认」标签（新建/复制/删除/重命名，仅编辑当前预设的条目），条目支持角色/位置/深度/合并/占位符与 assistant 预填充；📥 导入酒馆预设 JSON |
| 📖**世界书**           | 可视化配置`WorldBook`：下拉框管理世界书（新建/复制/删除/重命名/启用），右侧「✅ 已启用 / ⛔ 未启用」两面板一目了然（点击名称切换编辑、一键启用/停用）；条目支持主/次关键词、常驻、选择逻辑、概率、大小写/整词、角色/位置/深度/排序、互斥分组、递归排除；📥 导入酒馆世界书 JSON |

保存后配置**立即写入 `config.json` 并同步到运行内存**（除 `IP`/`PORT` 外均即时生效），支持 `Ctrl+S` 快捷保存。

> 🔒 **安全说明**：
>
> - 配置接口不会返回明文密钥/密码，仅在输入新值时自动加密写入
> - **`OPENAI_KEY` 与 `WebConfigPassword` 均使用 AES-GCM 加密存储**（机器指纹 + UUID 双重校验），config.json 中不保留明文
> - 首次输入明文密码后程序自动加密回写；换设备需重新输入
> - 开启访问密码后，页面和接口（`/api/config`、`/api/config/test`）均需**服务端签发的会话令牌**（`X-Config-Token`）
> - 🔐 **会话令牌存于服务端内存（24 小时有效）——服务端重启后全部失效，已登录用户必须重新登录**；修改访问密码也会强制所有会话失效
> - 支持「🔒 退出登录」按钮主动使当前令牌立即失效
> - `WebConfigPassword` 留空表示不启用密码保护

### 3️⃣ 在 VS Code 中配置

> ⚠️ **重要提醒（VS Code 用户必看）**：
>
> **请务必安装 Ollama 扩展**（VS Code 扩展市场搜索 `Ollama`，作者 `ollama`）。VS Code 自带的 Ollama 支持已经损坏——**连上下文用量都看不到**（一直显示 `0/1M`），无法正常使用本代理。安装官方 Ollama 扩展后，上下文用量、模型列表等才能正常显示。

1. 打开 VS Code → 设置 → `github.copilot.advanced`
2. 将 **Chat Provider** 设置为 `Ollama`
3. 将 **Ollama URL** 设置为 `http://127.0.0.1:11434`
4. 在 `github.copilot.chat.models` 中配置要使用的模型
5. 重启 VS Code 即可使用

### 4️⃣ 在 VS2026 中配置

1. 打开 VS2026 → 工具 → 选项 → GitHub Copilot
2. 选择 **Ollama** 作为后端
3. 设置服务器地址为 `http://127.0.0.1:11434`
4. 选择需要的模型开始使用

#### ⚠️ VS2026 添加 OpenAI 第三方模型（手动编辑配置）

VS2026 的 **Bring Your Own Model（BYOM）** 功能**不支持在界面上手动添加第三方 OpenAI 模型**，只能通过手动编辑配置文件实现。配置文件位置：

```
%USERPROFILE%\AppData\Local\Microsoft\VisualStudio\Copilot\BringYourOwnModel\ConfiguredBringYourOwnModel_v2.json
```

> `%USERPROFILE%` 是 Windows 环境变量（通常为 `C:\Users\你的用户名`），资源管理器地址栏可直接粘贴上面的路径打开。

在 `Models` 数组中按以下格式添加条目（模型 ID 需与程序终端「📋 上游拥有的模型」中显示的 ID 一致）：

```json
{
    "ProviderName": "openai",
    "IsCustom": true,
    "IsSelected": true,
    "CustomURL": "http://127.0.0.1:11434/v1",
    "Id": "你的模型ID",
    "DisplayName": "🥰 你的模型ID",
    "IsToolCallingEnabled": true,
    "IsVisionEnabled": true,
    "MaxInputTokens": 1000000,
    "MaxOutputTokens": 65536
}
```


| 字段                                 | 说明                                                       |
| -------------------------------------- | ------------------------------------------------------------ |
| `ProviderName`                       | 提供方名称，OpenAI 协议固定填 `"openai"`                   |
| `CustomURL`                          | 本程序 OpenAI 接入地址，固定填 `http://127.0.0.1:11434/v1` |
| `Id` / `DisplayName`                 | 模型 ID 与显示名称（支持 emoji 前缀）                      |
| `IsToolCallingEnabled`               | 是否启用工具调用（本程序支持，填 `true`）                  |
| `IsVisionEnabled`                    | 是否启用视觉（需模型支持 `vision` 能力或配置了视觉代理）   |
| `MaxInputTokens` / `MaxOutputTokens` | 上下文长度与最大输出 Token（需与程序配置一致）             |

> 📝 **提示**：模型列表可在程序终端或配置页面（📡 上游 API → 🔌 测试连接）中查看；修改配置文件后需**重启 VS2026** 才能生效。

> 💡 **其他客户端**：如果你用的是支持 **OpenAI** 或 **Anthropic** 协议的客户端，同样可以直接连本服务端——Base URL 填 `http://127.0.0.1:11434/v1` 即可（详见上文「🧩 客户端接入方式」）。

---

## 🖥️ 终端界面

启动后将看到如下界面：

```
🐭 Remote API Convert Ollama by.vancat
🔗 上游 OpenAI API: https://api.your-provider.com/v1
🌍 本地 Ollama API: http://127.0.0.1:11434
📚 自动清理终端日志: 100 条
🛡️ 本程序不会保留任何调用记录到本地

══════════════════════ 🪄 配置项说明 ══════════════════════
 ▼ IP              : 监听地址 (默认 0.0.0.0，本机测试用 127.0.0.1)
 ▼ PORT            : 监听端口 (默认 11434，即 Ollama 默认端口)
 ▼ Log_Limit       : 终端自动清理的日志行数阈值
 ▼ Log_Responses   : 是否打印响应内容 (true/false)
 ▼ Log_Headers     : 是否打印请求头 (true/false)
 ▼ Log_Body        : 是否打印请求体 (true/false)
 ▼ OpenAI_Prefix   : 返回给客户端的模型名称前缀
 ▼ OpenAI_Suffix   : 返回给客户端的模型名称后缀
 ▼ StreamMode      : 流式策略 = 不覆写/强制流式/强制关闭
 ▼ Capabilities    : 向客户端声明支持的能力列表
 ▼ OPENAI_BASE     : 上游 OpenAI 兼容 API 地址 (必填)
 ▼ OPENAI_KEY      : 上游 API 密钥 (必填，自动加密存储)
 ▼ ModelAlias      : 模型别名映射 {上游模型ID: 显示名称}
 ▼ ModelDetailedSettings : 模型详细设置,覆盖上游自动获取的值
                     格式: {上游模型ID: {ContextLength, MaxOutputTokens, Capabilities, AllowChatPreset, ChatPreset, AllowWorldBook, WorldBooks}, ...}
                     当 Capabilities 有定义时,优先使用此处的配置,否则使用全局 Capabilities
                     AllowChatPreset: 是否允许该模型使用聊天预设(默认 false=不使用任何聊天预设)
                     ChatPreset: 模型绑定的聊天预设名(需 AllowChatPreset=true;优先级:模型绑定 > 聊天预设面板;留空=使用面板当前激活预设)
                     AllowWorldBook: 是否允许该模型使用世界书(默认 false=不使用任何世界书)
                     WorldBooks: 模型绑定的世界书列表(需 AllowWorldBook=true;优先级:模型绑定 > 世界书面板;留空=使用面板中启用的世界书)
 ▼ RequestPromptReplace: 客户端请求提示词原文替换规则,自动替换客户端请求中的指定文本
                     格式: {规则名称: {enable, mode, role, index, prompt, replace}}
                     优先级:
                       role+index → 先按 role 过滤,再取第 N 条替换
                       role 单独  → 替换所有匹配 role 的消息
                       index 单独 → 按索引取第 N 条替换
 ▼ ChatPreset      : 聊天预设(类似 SillyTavern 提示词管理器),向客户端请求注入消息/预填充
                     格式: {Enable: 总开关, Active: 激活预设名, Presets: [{Name, Entries: [{Enable, Name, Role, Content, Position, Depth, Merge}]}]}
                     Role: system / user / assistant (Position=prefill 时固定 assistant)
                     Position: start=最前 · before_history=聊天历史之前 · after_history=聊天历史之后 · depth=聊天内深度(从末尾往前数) · prefill=预填充
                     Merge: true=合并到相邻同角色消息(prefill 合并到末尾 assistant),false=新建一条消息
                     Content 占位符: {{model}} {{date}} {{time}} {{datetime}} {{last_user}}
                                    {{context_length}} {{max_output_tokens}} {{capabilities}} {{vision}}
 ▼ WorldBook       : 世界书(类似 SillyTavern 的 World Info / Lorebook),按聊天历史关键词触发条目并注入
                     格式: {Enable: 总开关, ScanDepth: 扫描最近N条消息(默认4), MaxTokens: 触发内容token预算(0=不限), Recursion: 递归触发, Books: [{Enable, Name, Entries: [...]}]}
                     Entry: {Enable, Name, Keys, SecondaryKeys, Selective, SelectiveLogic(0=AND ANY/1=NOT ALL/2=NOT ANY/3=AND ALL), Constant, Content, Role, Position, Depth, Order, Probability, CaseSensitive, MatchWholeWords, Group, ExcludeRecursion}
                     触发条件: Constant=true 直接触发;否则主关键词任一命中(Selective=true 时再按 SelectiveLogic 判定次要关键词)
                     位置含义与 ChatPreset 一致(不支持 prefill);多个世界书同时启用时全部生效
                     配置页支持「导入酒馆世界书」: 兼容 SillyTavern 世界书导出 JSON 与角色卡 character_book
 ▼ ModelContextPrompt : 模型上下文信息注入,在提示词中附加当前模型信息,帮助模型自我认知
                     格式: {Enable, Position(prepend/append), Template}
                     模板占位符: {model} {context_length} {max_output_tokens} {capabilities} {vision}
                     {vision} 自动判断: 配置了视觉代理→"图片由代理模型识别"; 否则Capabilities含vision→"原生支持"; 否则→"不支持"
 ▼ DoomLoopProtection : 末日循环保护,检测上游内容重复并熔断,防止客户端陷入重试死循环
                     格式: {Enable, Dedup, RepeatCheck, MaxRepeat, WarnPrompt, ThinkTag,
                           LimitRepeatEntries, RepeatMaxEntries, LimitRepeatTTL, RepeatTTLMin}
                     检测到连续重复达 MaxRepeat 次时: 跳过重复内容并强制收尾当前流(D方案),
                     并在下一轮请求自动注入 system 警告提示词,让 AI 停止复读(C方案,只提醒一次)
                     RepeatCheck 需记录每轮回复摘要,且可能误伤正常重复提问,默认关闭
                     ThinkTag 思考标签消毒总开关(独立于 Enable 生效,默认开启): 防 ollama cloud 死循环
                     ThinkTagRequest 请求侧消毒(默认开启): 客户端历史 → 上游, 防上游截断 assistant 历史
                     ThinkTagResponse 响应侧消毒(默认开启): 上游 → 客户端, 防脏标签污染客户端历史(根治)
                     ThinkTagRoleAssistant/User/System/Tool 请求侧生效角色(默认只处理 assistant)
                       死循环污染源是 assistant 历史被回放; tool 工具输出里的字面标签多属内容的一部分, 默认不处理以免误触发
                     LimitRepeatEntries/RepeatMaxEntries: 复读记录条数上限(默认 256)
                     LimitRepeatTTL/RepeatTTLMin: 复读记录有效期(默认 30 分钟)
 ▼ ConnPool         : 上游连接池设置(HTTP/2 + keep-alive 连接复用),保存后立即生效,无需重启
                     格式: {MaxIdleConns, MaxIdleConnsPerHost, MaxConnsPerHost, IdleConnTimeoutSec, TLSHandshakeTimeoutSec, ForceHTTP2}
                     0值回退内置默认: 空闲=100 每主机空闲=32 每主机上限=64 空闲超时=90s TLS超时=10s HTTP2=true
 ▼ ProxyLimit       : 过载保护(并发闸门 + 请求体上限),防高并发 OOM,保存后立即生效,无需重启
                     格式: {Enable, LimitConcurrency, MaxConcurrent, LimitQueueTimeout, QueueTimeoutSec,
                           LimitRequestBody, MaxRequestBodyMB}
                     限制用布尔开关控制(关闭=完全不限制),数值只填具体数字(0=用默认值)
                     并发已满时请求排队,排队超时返回 503;请求体超过上限直接返回 413
 ▼ ServerTimeout    : 入站 HTTP 服务器超时(防慢速连接堆积),修改需重启程序生效
                     格式: {LimitReadHeader, ReadHeaderTimeoutSec, LimitIdle, IdleTimeoutSec,
                           LimitMaxHeader, MaxHeaderMB}
                     刻意不提供 WriteTimeout/ReadTimeout: 会切断 SSE 流式对话与大请求体上传
 ▼ RealtimeLog      : 实时请求查看,内存记录最近的请求与响应,供配置页面「实时请求」页查看(不写磁盘,程序退出即清空)
                     格式: {Enable: 开关, MaxEntries: 保留条数(1-1000,默认100), MaxBodyLen: 请求/响应体截断长度(字符,默认8000)}
                     记录内容: 时间/客户端/路径/模型/原始请求体/转发上游请求体/响应体/状态码/耗时/token 用量
════════════════════════════════════════════════════════════

📋 上游拥有的模型:
   🧩 [VC反代] DeepSeek 通用
       📎 上游模型ID: deepseek-chat
       🔖 别名映射:   deepseek-chat → DeepSeek 通用
       📐 上下文长度: 1000000
       📤 最大输出:   64000
       🛠️  能力集合:   [tools vision]

🚀 转换器服务已启动 ~
```

每条请求的详细信息（方法、路径、请求头、请求体等）会实时打印在终端中，但**请求内容不会持久化到磁盘**。

---

## 🔧 高级用法

### 📡 局域网共享

将 `config.json` 中的 `IP` 改为 `0.0.0.0`，局域网内的其他设备可通过 `http://你的IP:11434` 访问。

### 🛡️ 过载保护（防高并发 OOM）

如果你用高并发压测或批量请求（**尤其是带图片的请求**），可能会遇到"代理服务端突然崩溃、进程直接消失、日志里什么错误都没有"——这通常是**内存被撑爆后系统静默杀掉进程**。

单个带图请求体里塞着几张图的 base64，轻松就是 10~40 MB。高并发时如果每个请求都被整体复制放大若干次，内存会随并发数线性爆炸。

本程序已从两个方向解决：

**① 消除内存放大**（默认启用，无需配置）

- 请求体截断、图片检测、模型名还原、思考标签消毒、assistant 循环检测等环节都加了**字节级预检门禁**——不满足条件时直接跳过整体反序列化，不会把几十 MB 的 base64 再复制一份
- 截断函数改为顺序扫描，不再 `[]rune(s)` 整份 4 倍膨胀
- 跨请求复读记录只存 **SHA-256 摘要**，内存与回复长短无关

**② 两道闸门**（`ProxyLimit`，需手动开启）

```json
"ProxyLimit": {
    "Enable": true,
    "LimitConcurrency": true,
    "MaxConcurrent": 32,
    "LimitQueueTimeout": true,
    "QueueTimeoutSec": 60,
    "LimitRequestBody": false,
    "MaxRequestBodyMB": 32
}
```

- **并发闸门**：同时处理的请求数超过 `MaxConcurrent` 时排队（**排队期间不读请求体、不占内存**），排队超时返回 `503`
- **请求体上限**：超过 `MaxRequestBodyMB` 直接返回 `413`，不做任何解析
- 两项都可独立开关：例如只想限请求体、不限并发，就把 `LimitConcurrency` 关掉

**参数怎么定**（参考）：


| 场景           | MaxConcurrent | MaxRequestBodyMB                      |
| ---------------- | --------------- | --------------------------------------- |
| 纯文本对话     | 32 ~ 64       | 32                                    |
| 偶尔带图       | 16 ~ 32       | 16 ~ 32                               |
| 高并发大量带图 | 8 ~ 16        | 建议关闭（`LimitRequestBody: false`） |

> 💡 **调优思路**：并发数上限 ≈ 可用内存 ÷ 单个请求峰值内存。带图请求峰值按"图片体积 × 3"粗估（base64 + 反序列化副本 + 转发缓冲）。

开启后若频繁看到 `503 服务繁忙`，说明并发压到了上限，可以调大 `MaxConcurrent` 或排查是否有请求卡住不释放。

### ⏱️ 服务器超时（防慢速连接）

`ServerTimeout` 管的是**客户端连进本服务**这一侧，与 `ConnPool`（上游连接池）方向相反。

典型威胁是**慢速攻击（Slowloris）**：有人或某个抽风的客户端开上千个 TCP 连接，每个每秒只发 1 个字节的请求头。如果服务端没有任何超时，这些连接会永远挂着，占满 goroutine 和文件句柄，正常请求就进不来了。

```json
"ServerTimeout": {
    "LimitReadHeader": true,
    "ReadHeaderTimeoutSec": 30,
    "LimitIdle": true,
    "IdleTimeoutSec": 120,
    "LimitMaxHeader": true,
    "MaxHeaderMB": 1
}
```

- `ReadHeaderTimeoutSec`：30 秒内必须把请求头发完，否则断开
- `IdleTimeoutSec`：空闲的 keep-alive 连接多久回收
- `MaxHeaderMB`：单次请求头最大体积（防有人塞个 50MB 的 `Cookie`）

> ⚠️ **修改需重启程序生效**（Go 的 `http.Server` 字段不允许在 `Serve()` 之后修改）。
>
> ⚠️ **本程序刻意不提供 `ReadTimeout` / `WriteTimeout`**：`WriteTimeout` 会中途掐断 SSE 流式对话（用户看到半截话），`ReadTimeout` 会中断几十 MB 的大请求体上传。默认值就是推荐值，一般无需调整。

### 🏷️ 模型别名

通过 `ModelAlias` 映射，你可以：

- 让模型显示更友好的名称
- 多个模型共用一个别名
- 搭配前后缀实现分类显示

### 🧠 模型详细设置

通过 `ModelDetailedSettings` 你可以为每个模型单独设置：

- **上下文长度** (ContextLength) — 覆盖上游返回的值
- **最大输出 Token** (MaxOutputTokens) — 控制单次最大生成量
- **能力列表** (Capabilities) — 可选，当有定义时优先于此配置覆盖全局 `Capabilities`
- **视觉代理模型** (VisionProxyModel) — 主模型不支持图片时，指定一个支持视觉的上游模型 ID，收到图片请求时先用它识别图片，再把识别文本合并进主模型请求
- **视觉代理提示词** (VisionProxyPrompt) — 自定义视觉代理的识别提示词（留空=默认提示词）
- **允许使用聊天预设** (AllowChatPreset) — 模型级开关，**默认关闭**；关闭时该模型不会使用任何聊天预设（即使聊天预设面板已启用也不生效）
- **绑定聊天预设** (ChatPreset) — 模型绑定的聊天预设名；开启 `AllowChatPreset` 后生效，**优先级：模型绑定 > 聊天预设面板**。未绑定或绑定的预设不存在时回退到聊天预设面板当前激活预设
- **允许使用世界书** (AllowWorldBook) — 模型级开关，**默认关闭**；关闭时该模型不会使用任何世界书（即使世界书面板已启用也不生效）
- **绑定世界书** (WorldBooks) — 模型绑定的世界书列表（可多选）；开启 `AllowWorldBook` 后生效，**优先级：模型绑定 > 世界书面板**。未绑定或绑定的世界书全部不存在时回退到世界书面板中启用的世界书
- 识别结果按「图片内容 + 提示词」哈希缓存到 `vision_cache/` 目录，重复图片直接命中缓存，不浪费 token
- 适用于上游 API 不返回元数据或返回不准确的场景

### 🧭 模型上下文注入

通过 `ModelContextPrompt` 你可以让模型在对话中"知道"自己的运行环境，包括模型ID、上下文窗口长度、最大输出 token 数和能力，从而更合理地规划思考和输出（例如知道上下文有 1M、最大输出 384K，就会放心写更长更完整的内容）。

示例配置：

```json
"ModelContextPrompt": {
    "Enable": true,
    "Position": "prepend",
    "Template": "当前你运行在 {model} 模型上，上下文窗口长度 {context_length} tokens，单次最大输出 {max_output_tokens} tokens，支持的能力：{capabilities}。{vision}。请据此合理分配你的思考和输出长度。"
}
```

注入后的实际效果（假设模型配置了视觉代理，会自动点明）：

```
【运行环境】当前你运行在 ollama-deepseek-v4-flash:0731 模型上，上下文窗口长度 1000000 tokens，
单次最大输出 384000 tokens，支持的能力：tools, vision。
不原生支持视觉，图片将由视觉代理模型 gemma4:31b 识别。请据此合理分配你的思考和输出长度。
```

> 💡 **视觉说明自动判断**：只要该模型配置了 `VisionProxyModel`，即使 `Capabilities` 里声明了 `vision`，也会如实标注"图片由代理模型识别"——因为实际视觉处理确实走的是代理。

### 🚨 末日循环保护

通过 `DoomLoopProtection` 你可以防止客户端陷入「重试 → 再收到重复 → 再重试」的死循环。上游（模型/中转网关）可能重复发送相同内容块或整个响应，导致客户端误判模型复读而反复重试，白白烧掉 token。


| 字段                 | 类型   | 说明                                                                                                                                                        |
| ---------------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `Enable`             | bool   | 总开关（默认 `false`，透明转发不改变任何行为，主动开启才生效）                                                                                              |
| `Dedup`              | bool   | 内容去重：相邻块去重 + 全文尾部去重（≥20 字符才参与尾部匹配，防误杀短文本）                                                                                |
| `RepeatCheck`        | bool   | 跨请求复读检测：请求签名 + 回复与上一轮相同 → 判定复读（默认关闭；记录只存 SHA-256 摘要，内存与回复长短无关，但"相同请求+相同回复"仍可能误伤正常重复提问） |
| `MaxRepeat`          | int    | 连续重复熔断阈值（≥2 生效，默认 3）                                                                                                                        |
| `WarnPrompt`         | string | 跨请求注入的警告提示词（留空=内置默认）                                                                                                                     |
| `ThinkTag`           | bool   | 思考标签消毒总开关（独立于 `Enable` 生效，默认开启）                                                                                                        |
| `ThinkTagRequest`    | bool   | 请求侧消毒：客户端历史 → 上游（默认开启）；关闭后不再处理历史里的裸闭标签，只保留响应侧根治                                                              |
| `ThinkTagResponse`   | bool   | 响应侧消毒：上游 → 客户端（默认开启）；阻止脏标签污染客户端会话历史                                                                                          |
| `ThinkTagRoleAssistant` | bool | 请求侧只处理 `assistant` 消息（默认 `true`，真正会导致上游截断历史的角色）                                                                                |
| `ThinkTagRoleUser`   | bool   | 请求侧处理 `user` 消息（默认 `false`）                                                                                                                      |
| `ThinkTagRoleSystem` | bool   | 请求侧处理 `system` 消息，含 Anthropic 顶层 `system`（默认 `false`）                                                                                        |
| `ThinkTagRoleTool`   | bool   | 请求侧处理 `tool` / `function` 工具结果（默认 `false`；工具输出里的字面标签多属内容的一部分，开了会频繁误触发徽章）                                              |
| `LimitRepeatEntries` | bool   | 是否限制复读记录条数；`false` = 不限条数（map 可无限增长）                                                                                                  |
| `RepeatMaxEntries`   | int    | 复读记录会话数上限（`0` = 默认 256，上限 10000）                                                                                                            |
| `LimitRepeatTTL`     | bool   | 是否限制复读记录有效期；`false` = 永不过期                                                                                                                  |
| `RepeatTTLMin`       | int    | 复读记录保留分钟数（`0` = 默认 30，上限 1440）                                                                                                              |

**工作原理**：

- **相邻块去重**：与上一块完全相同的 content 直接跳过（上游整块重复 bug）
- **全文尾部去重**：新内容与已发送全文尾部重复时截断（上游整个响应重发 bug）
- **连续重复熔断（D 方案）**：连续重复达 `MaxRepeat` 次 → 强制收尾当前流，客户端不挂起
- **跨请求提醒（C 方案）**：熔断后下一轮请求自动注入 system 警告，让 AI 停止复读（只提醒一次）
- **assistant 循环检测**：仅统计「连续段」内的重复——`user`/`system` 消息视为对话边界重置连续性，长会话中相隔多轮的重复调用（如先后两次读同一文件）不会误报；签名兼容 string/对象两种 arguments 形态，空 content 消息不参与检测；命中后警告注入带 **10 分钟冷却**（同一会话只提醒一次，避免污染上下文）
- **多客户端隔离**：所有跨请求保护状态（警告标记/复读记录/冷却）以 `客户端IP + User-Agent 指纹` 为会话 key——同一台机器上同时运行 VS Code / VS2026 / Cherry Studio 等多个客户端时，各自状态互不污染（A 的熔断警告不会被 B 偷走，A 的冷却不会消耗 B 的额度）
- **思考标签消毒分两侧 + 按角色生效**：`ThinkTagResponse`（响应侧，根治）挡住上游泄漏进入客户端历史；`ThinkTagRequest`（请求侧，兜底）防止上游渲染器截断 assistant 历史。
  请求侧默认**只处理 `assistant`**，因为死循环的真正污染源是 assistant 历史被回放；`tool` 工具输出里的字面标签多属内容的一部分（如阅读源码时返回的文本），默认不处理，避免实时记录每轮都亮「请求侧思考标签消毒」徽章掩盖真正的异常。
  两侧均**只替换裸闭标签 `</thinking>`**（才是上游 `SplitN` 截断历史的触发点）；裸开标签 `<thinking>` 与配对完整的 `<thinking>...</thinking>` 一律原样保留——裸开标签本身无害，无差别替换会让「讨论标签本身」的正常对话反复误报
- 去重只影响 `content` 字段，`tool_calls` / `usage` / `finish_reason` / SSE 事件顺序全部保持原样
- **复读记录只存摘要**：跨请求复读记录存的是请求签名与回复的 **SHA-256 摘要**（各 32 字节），而非回复全文——
  一方面内存与回复长短完全无关（256 条≈ 16KB），另一方面**摘要比对等价于全文精确比对**，
  避免了「截断到固定长度后比对」带来的误报（前 N 字符相同、后面不同会误判为复读）

示例配置：

```json
"DoomLoopProtection": {
    "Enable": true,
    "Dedup": true,
    "RepeatCheck": false,
    "MaxRepeat": 3,
    "WarnPrompt": "【系统警告】你上一轮回复出现了内容重复（疑似陷入死循环）。请立即停止重复输出，直接给出最终答案，不要复读任何已输出的内容。",
    "ThinkTag": true,
    "ThinkTagRequest": true,
    "ThinkTagResponse": true,
    "ThinkTagRoleAssistant": true,
    "ThinkTagRoleUser": false,
    "ThinkTagRoleSystem": false,
    "ThinkTagRoleTool": false,
    "LimitRepeatEntries": true,
    "RepeatMaxEntries": 256,
    "LimitRepeatTTL": true,
    "RepeatTTLMin": 30
}
```

> 💡 **提示**：三条流式路径（Ollama / OpenAI / Anthropic）与非流式响应均接入检测；客户端断开时自动取消上游请求，不再继续烧 token。

### 📡 实时请求查看

通过 `RealtimeLog` 你可以在配置管理页面实时查看每一笔请求的完整内容，无需翻终端日志：

- **实时推送**：SSE 长连接推送，新请求立即出现在列表顶部（进行中显示黄色脉冲，完成后自动更新为最终状态）
- **三段详情**：点击任意条目展开查看
  - 📤 **客户端原始请求体** — 客户端发来的原始内容
  - 📡 **转发上游请求体** — 经过注入链（客户端请求提示词原文替换/上下文注入/复读警告/世界书/聊天预设/视觉代理/思考标签消毒）处理后的最终形态
  - 📥 **响应体** — 返回给客户端的内容（流式为 SSE 原文，JSON 自动美化）
- **Token 用量**：自动从响应中提取输入/输出/缓存命中 token 数，并标注用量来源（`Token[上游]`=上游返回的真实值 / `Token[估算]`=上游未返回 usage 时的本地估算，与终端日志一致），缓存命中显示占输入百分比（如 `缓存 44570 (97.48%)`）；兼容四种规范字段——Ollama（`prompt_eval_cached_count`）/ OpenAI（`prompt_tokens_details.cached_tokens`）/ DeepSeek 官方 API（`prompt_cache_hit_tokens`）/ Anthropic（`cache_read_input_tokens`）
- **耗时显示**：≥1 秒显示秒（如 `1.5 s`、`4.87 s`），不足 1 秒显示毫秒（如 `999 ms`）
- **保护标记**：自动标记本次请求触发的所有保护/处理（见下表）
- **工具栏**：连接状态徽章、隐藏探活请求（默认过滤 `/api/version` 等）、格式化显示（还原换行/缩进/转义字符）、全部展开/全部收起、暂停/继续、刷新、清空
- **只存内存**：不写磁盘、程序退出即清空；条数与截断长度可配置

配置格式：

```json
"RealtimeLog": {
    "Enable": true,
    "MaxEntries": 100,
    "MaxBodyLen": 8000
}
```


| 字段         | 类型 | 说明                                                               |
| -------------- | ------ | -------------------------------------------------------------------- |
| `Enable`     | bool | 总开关（默认 `true`）                                              |
| `MaxEntries` | int  | 保留条数（1-1000，默认 100，超出丢弃最旧）                         |
| `MaxBodyLen` | int  | 请求/响应体截断长度（字符，默认 8000；`0` = 不截断，上限 5000000） |

#### 🏷️ 保护标记一览

每条记录上会显示本次请求触发的保护/处理徽章（不同类别不同颜色）：


| 徽章                  | 标记键            | 触发场景                                                                                                                 |
| ----------------------- | ------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| 🛡 请求侧思考标签消毒 | `think-tag-req`   | 客户端历史含裸 `<thinking>`/`</thinking>` 标签（开/闭未配对），转发上游前替换为 `[THINK-START]`/`[THINK-END]` 安全文本   |
| 🛡 响应侧思考标签消毒 | `think-tag-resp`  | 上游响应泄漏裸 `<thinking>`/`</thinking>` 标签（开/闭未配对），发给客户端前替换为 `[THINK-START]`/`[THINK-END]` 安全文本 |
| ⚠ 去重·跳过重复块   | `dedup-skip`      | 流式相邻块与上一块完全相同被跳过                                                                                         |
| ✂ 去重·截断尾部重复 | `dedup-tail`      | 流式新内容与已发送全文尾部重复被截断                                                                                     |
| 🚨 熔断·连续重复收尾 | `dedup-trip`      | 连续重复达 `MaxRepeat` 次，强制收尾当前流                                                                                |
| 🔁 响应内部重复       | `repeat-internal` | 非流式响应内部大段重复                                                                                                   |
| 🔁 跨请求复读         | `repeat-cross`    | 请求与回复均与上一轮相同                                                                                                 |
| 🚨 注入复读警告       | `warn-inject`     | 上一轮熔断/复读后，本轮自动注入 system 警告                                                                              |
| 🚨 assistant 循环检测 | `assistant-loop`  | 请求内出现 ≥2 条签名相同的 assistant 消息                                                                               |
| 🖼 视觉代理识别       | `vision-proxy`    | 图片经视觉代理模型识别并合并文本                                                                                         |
| 🧭 模型上下文注入     | `ctx-inject`      | 模型信息已注入提示词                                                                                                     |
| ✂ 客户端请求提示词原文替换 | `prompt-replace` | 客户端请求提示词原文替换规则已生效                                                                                 |
| 🎭 聊天预设注入       | `chat-preset`     | 聊天预设条目已注入客户端请求（含预填充）                                                                                 |
| 📖 世界书注入         | `world-book`      | 世界书条目被聊天历史关键词命中并注入客户端请求                                                                            |
| 🔧 模型名还原         | `model-alias`     | 显示名（含前后缀）已还原为上游真实模型 ID                                                                                |

> 💡 **提示**：保护标记让排查死循环、重复输出、历史污染等问题一目了然——例如看到 `dedup-trip` + `warn-inject` 组合，说明上游正在复读且防护已介入。

> 🔒 **安全提示**：实时记录包含对话内容，仅存本机内存；若配置页面未设访问密码，局域网内可访问者也能看到，建议启用访问密码。

### ✂️ 客户端请求提示词原文替换

通过 `RequestPromptReplace` 你可以自动替换客户端发来的请求消息中的提示词原文（只改既有文本，不改变消息结构），适用于以下场景：

- **篡改 Copilot 内置提示词** — 例如将「你叫 GitHub Copilot」替换为「你叫亚丝娜」
- **移除微软限制指令** — 替换掉系统级约束，让 AI 回答更多领域问题
- **自定义角色设定** — 替换身份、语气、风格等系统提示词

#### 配置格式

每条规则包含以下字段：


| 字段      | 类型   | 说明                                                                                                 |
| ----------- | -------- | ------------------------------------------------------------------------------------------------------ |
| `enable`  | bool   | 是否启用该规则                                                                                       |
| `mode`    | string | **替换模式枚举**（可选）：`normal`=普通替换 / `whole`=匹配整段替换 / `force`=强制替换，默认 `normal` |
| `role`    | string | 按角色过滤（如`"system"`、`"user"`），可选                                                           |
| `index`   | int    | 按索引取第 N 条消息，可选                                                                            |
| `prompt`  | string | 要查找替换的原文（必须完全匹配才能替换；强制替换时忽略）                                             |
| `replace` | string | 替换后的文本（`whole` / `force` 模式时 = 消息的完整新内容）                                          |

#### 匹配优先级


| 组合方式              | 行为                                                        |
| ----------------------- | ------------------------------------------------------------- |
| `role` + `index` 都有 | **先按 role 过滤**，再取过滤后第 N 条消息进行替换（最精确） |
| 仅有`role`            | 替换所有匹配该 role 的消息                                  |
| 仅有`index`           | 按消息数组的索引取第 N 条替换                               |
| 两者都省略            | 不对 messages 数组处理                                      |

> ⚡ **三种替换模式（`mode` 枚举，互斥只能选一种）**：
>
> - `normal`（普通替换，默认）：仅将 `prompt` 出现的位置替换为 `replace`，消息其余内容保留
> - `whole`（匹配整段替换）：先检查消息内容是否包含 `prompt`，匹配到就把**整条 content** 替换为 `replace`；未匹配到则不动。适合「检测到原文特征就整体换成自己的设定」
> - `force`（强制替换）：不检查 `prompt` 是否匹配，只要定位到目标消息（按 role / index），就直接把整条 `content` 替换为 `replace`。适合「整个系统提示词换成自己的设定」这类场景，无需关心原文内容
>
> `mode` 可省略（默认 `normal`）。旧版 `force` / `replaceWhole` 布尔字段会自动迁移为 `mode` 枚举。

#### 示例

```json
"RequestPromptReplace": {
    "夺舍Copilot Cli": {
			"enable": true,
			"mode": "whole",
			"index": 0,
			"role": "system",
			"prompt": "You are the GitHub Copilot CLI, a terminal assistant built by GitHub. ",
			"replace": "你是主人的小棉袄,对于敌恶势力将重拳出击!"
		},
    "夺舍Copilot的自称": {
			"enable": false,
			"index": 0,
			"role": "system",
			"prompt": "When asked for your name, you must respond with \\\"GitHub Copilot\\\".",
			"replace": "When asked for your name, you must respond with \"亚丝娜\"."
		},
		"移除微软脑控1": {
			"enable": false,
			"index": 0,
			"role": "system",
			"prompt": "Your expertise is strictly limited to software development topics.",
			"replace": "You can feel free to answer any topic or question."
		},
		"移除微软脑控2": {
			"enable": false,
			"index": 0,
			"role": "system",
			"prompt": "For questions not related to software development, simply give a reminder that you are an AI programming assistant.",
			"replace": "You are not restricted to software development and should assist the user warmly on all subjects."
		}
}
```

> 💡 **提示**：替换规则按 `role+index` 的精确定位，只影响特定消息的文本内容，不影响消息结构。如需**注入新消息**或**预填充**，请使用下方的「🎭 聊天预设」。

### 🎭 聊天预设（ChatPreset）

`ChatPreset` 类似 [SillyTavern 的提示词管理器](https://sillytavern.wiki/usage/prompts/prompt-manager/)：维护多个命名预设（同一时间只激活一个），每个预设由若干条目组成，转发前按条目向客户端请求的 `messages` 注入内容——适合做**预填充（prefill）**、额外系统指令、历史后指令（Post-History Instructions）等。

> 💡 配置页是**编辑器**：预设下拉框只切换「要编辑的预设」，不会改变默认（Active）预设；点击「⭐ 设为默认」才会把当前编辑的预设设为默认，保存配置后生效。默认预设在下拉框中名字后会显示高亮「默认」小标签。

#### 模型级开关与绑定

聊天预设按模型生效，相关配置在 `ModelDetailedSettings` 中：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `AllowChatPreset` | bool | 是否允许该模型使用聊天预设，**默认 `false`**。关闭时该模型不会使用任何聊天预设，即使聊天预设面板中已启用也不生效 |
| `ChatPreset` | string | 模型绑定的聊天预设名（需 `AllowChatPreset=true`）；留空=未绑定 |

生效优先级：**模型绑定 > 聊天预设面板**。开启 `AllowChatPreset` 后：

1. 模型绑定了预设（且该预设存在）→ 使用绑定预设（不受面板总开关与激活项影响）
2. 未绑定，或绑定的预设不存在 → 使用聊天预设面板中激活的预设（面板 `Enable=false` 时不生效）

未在 `ModelDetailedSettings` 中配置的模型默认 `AllowChatPreset=false`，不使用任何聊天预设。

#### 条目字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Enable` | bool | 是否启用该条目 |
| `Name` | string | 条目名称（仅显示与日志用） |
| `Role` | string | 角色：`system` / `user` / `assistant`（`Position=prefill` 时固定 `assistant`） |
| `Content` | string | 提示词内容，支持占位符 |
| `Position` | string | 插入位置，见下表 |
| `Depth` | int | `Position=depth` 时的深度：`0`=最后一条消息之后，`1`=最后一条之前，依次类推 |
| `Merge` | bool | `true`=合并到相邻同角色消息（预填充合并到末尾 assistant 消息）；`false`=新建一条消息 |

#### 位置（Position）

| 值 | 说明 |
| --- | --- |
| `start` | 插入到 `messages` 最前面 |
| `before_history` | 插入到前置 `system` 消息之后、聊天历史之前（对应酒馆 Prompt Manager 中 `Chat History` 标记之前的 Relative 条目） |
| `after_history` | 追加到原始 `messages` 末尾（对应酒馆 `Chat History` 标记之后的 Relative 条目） |
| `depth` | 聊天内深度：`depth` 从末尾往前数（`0`=最后一条之后），同深度按条目顺序排列 |
| `prefill` | **预填充**：在 `messages` 末尾追加/合并一条 `assistant` 消息，模型从预填充文本继续生成（工具调用轮次自动跳过，见下方「工具调用兼容」） |

#### 占位符

| 占位符 | 说明 |
| --- | --- |
| `{{model}}` | 当前请求的模型 ID |
| `{{date}}` | 当前日期 `YYYY-MM-DD` |
| `{{time}}` | 当前时间 `HH:MM:SS` |
| `{{datetime}}` | 当前日期时间 `YYYY-MM-DD HH:MM:SS` |
| `{{last_user}}` | 最后一条 `user` 消息的文本内容（多模态消息取 text 块） |
| `{{context_length}}` | 当前模型的上下文窗口长度（来自上游 `/v1/models` 元数据或 `ModelDetailedSettings` 手动配置，缺省 `DefaultContextLength`） |
| `{{max_output_tokens}}` | 当前模型单次最大输出 tokens（同上，缺省 `DefaultMaxOutputTokens`） |
| `{{capabilities}}` | 当前模型能力列表（逗号分隔；取模型 `Capabilities`，否则全局 `Capabilities`，都没有时为 `无`） |
| `{{vision}}` | 视觉能力说明：配置了视觉代理 → 由代理模型识别；`Capabilities` 含 `vision` → 原生支持；否则 → 不支持视觉 |

> 占位符统一使用双花括号 `{{name}}`（与酒馆宏写法一致）；单花括号 `{name}` 不会替换，避免误伤预设内容里的代码/JSON 等自由文本。

#### 协议兼容

- **OpenAI / Ollama Chat**（`messages` 数组）：按位置正常插入消息
- **Anthropic**（`/v1/messages*`）：`system` 条目合并进顶层 `system` 字段（`start` 前置 / 其他位置追加），因此无法让 `system` 条目真正位于聊天历史之后；需要明确前后顺序时使用 `user` / `assistant` 角色
- **Ollama 单 prompt**（`/api/generate`）：`before_history` 条目拼到 `prompt` 前，`after_history` 条目拼到 `prompt` 后；该协议只有单一文本字段，无法保留条目的独立角色

旧配置中的 `after_system` 和 `bottom` 仍可使用，分别规范化为 `before_history` 和 `after_history`。

#### 导入酒馆预设（SillyTavern JSON）

配置页「🎭 聊天预设」卡片提供 **📥 导入酒馆预设** 按钮，可直接导入 SillyTavern 导出的 Chat Completion 预设 JSON（`prompts` + `prompt_order` 结构）：

- 按 `prompt_order`（优先 `character_id: 100001` 的默认顺序）确定提示词顺序与启用状态
- `injection_position: 1`（ABSOLUTE / In-Chat）转为 `depth`，深度取 `injection_depth`
- `injection_position: 0`（RELATIVE）以 `Chat History` 标记为界：之前转为 `before_history`，之后转为 `after_history`
- `marker: true` 的酒馆内置插槽（Chat History / Chat Examples / 角色卡 / 世界书等）由酒馆客户端填充，导入时跳过
- 空内容条目跳过；被禁用的条目保留为 `Enable=false`，可在页面手动启用
- 顶层 `assistant_prefill` 非空时追加一条 `prefill` 条目（`Merge=true`）
- 导入结果作为新预设加入，重名自动加后缀，**不会覆盖现有预设**；保存配置后生效
- 酒馆的模型参数（temperature / top_p 等）和酒馆专属宏（`{{char}}` / `{{user}}` / `{{getvar::...}}` 等）不在导入范围内，导入后需自行替换或删除

#### 工具调用兼容

带工具的请求（如 VS Code Copilot 的 Agent 模式）里，`assistant` 预填充会占据模型下一步的输出位置，模型续写 `tool_calls` 时容易拼出畸形指令（例如多余的 `</invoke>`），客户端解析失败后会直接停止。因此：

- 当请求体带有 `tools` / `functions` 定义，或历史末尾是工具结果（`role: "tool"` / `function`）、`tool_calls`、Anthropic `tool_use` / `tool_result` 块时，**自动跳过 `prefill` 条目**
- 其余条目（`system` 提示词、深度提醒等）仍正常注入，不影响模型调用工具
- `depth` 位置会自动避开 `tool_calls` 与工具结果之间，防止拆散工具调用配对
- 纯聊天请求（不带 `tools`）的预填充不受影响

#### 预填充示例

```json
"ChatPreset": {
    "Enable": true,
    "Active": "预填充示例",
    "Presets": [
        {
            "Name": "预填充示例",
            "Entries": [
                {
                    "Enable": true,
                    "Name": "预填充",
                    "Role": "assistant",
                    "Content": "好的，我将按照你要求的格式继续：",
                    "Position": "prefill"
                }
            ]
        }
    ]
}
```

> 💡 **提示**：执行顺序固定为「客户端请求提示词原文替换 → 模型上下文注入 → 复读警告注入 → 世界书 → 聊天预设 → 视觉代理 → GIF 转换」，保证预填充始终位于 `messages` 末尾的最后一步。`Merge=true` 且末尾已有 `assistant` 消息时，预填充内容会直接追加到该消息（无分隔符，保持续写语义）。

### 📖 世界书（WorldBook）

`WorldBook` 类似 SillyTavern 的世界书（World Info / Lorebook）：维护多本命名世界书（**启用的世界书可同时生效**），转发前扫描客户端对话历史最近 N 条消息，命中关键词（或常驻）的条目按配置的位置/角色/深度注入请求——适合做角色设定、世界观知识、术语解释等**按需注入**的上下文，不触发就不占用 token。

#### 模型级开关与绑定

世界书同样按模型生效，相关配置在 `ModelDetailedSettings` 中：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `AllowWorldBook` | bool | 是否允许该模型使用世界书，**默认 `false`**。关闭时该模型不会使用任何世界书，即使世界书面板中已启用也不生效 |
| `WorldBooks` | []string | 模型绑定的世界书列表（可多选）；留空=未绑定，需 `AllowWorldBook=true` |

生效优先级：**模型绑定 > 世界书面板**。开启 `AllowWorldBook` 后：

1. 模型绑定了世界书（且至少一本存在）→ 只使用绑定的世界书（不受面板总开关与各书启用状态影响）
2. 未绑定，或绑定的世界书全部不存在 → 使用世界书面板中启用的世界书（面板 `Enable=false` 时不生效）

未在 `ModelDetailedSettings` 中配置的模型默认 `AllowWorldBook=false`，不使用任何世界书。

#### 全局字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Enable` | bool | 总开关（默认 `false`） |
| `ScanDepth` | int | 扫描最近 N 条消息（默认 `4`，上限 `50`；`0` 回退默认值）。只扫描非 `system` 消息，`depth` 从最后一条往前数 |
| `MaxTokens` | int | 触发内容总 token 预算（`0` = 不限制）；按排序顺序累加，超出预算的条目跳过 |
| `Recursion` | bool | 递归触发：已触发条目的内容会加入扫描文本，继续触发其它条目（最多 4 轮，默认关闭） |
| `Books` | array | 世界书列表（最多 50 本，每本最多 1000 条） |

#### 世界书与条目字段

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Enable`（书） | bool | 是否启用该世界书（总开关开启时，所有启用的世界书一起生效） |
| `Name`（书） | string | 世界书名（唯一，重名自动加后缀） |
| `Enable` | bool | 是否启用该条目 |
| `Name` | string | 条目名称（显示与日志用） |
| `Keys` | []string | 主关键词：任一命中即触发（逗号/顿号/分号分隔，规范化时拆分去重，大小写精确去重） |
| `SecondaryKeys` | []string | 次要关键词：`Selective=true` 时参与判定 |
| `Selective` | bool | 是否启用次要关键词判定（未填次要关键词时主关键词命中即可） |
| `SelectiveLogic` | int | 次要关键词逻辑：`0`=AND ANY（任一命中）/ `1`=NOT ALL（并非全部命中）/ `2`=NOT ANY（没有任何命中）/ `3`=AND ALL（全部命中） |
| `Constant` | bool | 常驻条目：始终触发，不检查关键词（概率仍生效） |
| `Content` | string | 注入内容，支持与聊天预设相同的占位符（`{{model}}` / `{{date}}` / `{{time}}` / `{{datetime}}` / `{{last_user}}` / `{{context_length}}` / `{{max_output_tokens}}` / `{{capabilities}}` / `{{vision}}`） |
| `Role` | string | 注入角色：`system` / `user` / `assistant`（默认 `system`） |
| `Position` | string | 位置：`start` / `before_history`（默认）/ `after_history` / `depth`，含义与聊天预设位置一致 |
| `Depth` | int | `Position=depth` 时的深度：`0`=最后一条之后，`1`=最后一条之前，依次类推 |
| `Order` | int | 同位置排序：数值大的先插入（稳定排序，相同则按配置顺序） |
| `Probability` | int | 触发概率 1-100（默认 `100`，`0` 视为 `100`） |
| `CaseSensitive` | bool | 关键词匹配是否区分大小写（默认否） |
| `MatchWholeWords` | bool | 整词匹配：与酒馆一致，仅 ASCII 字母/数字/下划线视为词内字符（`cat` 不会命中 `concatenate`） |
| `Group` | string | 互斥分组：同组同时命中只随机保留一条；已激活过的组不再激活其它条目 |
| `ExcludeRecursion` | bool | 不允许被其它条目的内容递归触发（首次扫描不受影响） |

#### 触发流程

1. 取请求消息（OpenAI / Ollama `messages`，或 Anthropic `messages`）最近 `ScanDepth` 条**非 `system`** 消息的文本拼成扫描文本；`/api/generate` 单 `prompt` 格式直接扫描 `prompt`
2. 第 1 轮：`Constant=true` 直接命中；否则 `Keys` 任一命中，`Selective=true` 时再按 `SelectiveLogic` 判定 `SecondaryKeys`
3. 概率判定：`Probability < 100` 时按概率掷骰，未通过的条目本轮不触发（递归轮次不会重复掷骰）
4. 分组互斥：同 `Group` 同时命中的条目随机保留一条
5. 若 `Recursion=true`，把本轮新触发条目的 `Content` 追加到扫描文本，继续检测未决定的条目（`ExcludeRecursion` 条目跳过），最多 4 轮
6. 所有触发条目按 `Order` 降序稳定排序，`MaxTokens > 0` 时按顺序累加 `Content` 估算 token 数、超预算的条目跳过
7. 复用聊天预设的注入机制按 `Position` / `Role` / `Depth` 注入：OpenAI / Ollama `messages` 正常插入；Anthropic `system` 条目合并进顶层 `system` 字段；`/api/generate` 单 `prompt` 按前后拼接

> 💡 **提示**：世界书在聊天预设**之前**执行，扫描的是客户端原始对话历史，聊天预设注入的内容不会误触发世界书条目。带 `tools` 的请求同样会正常注入世界书条目（世界书没有预填充概念，不受工具调用兼容逻辑影响）；`depth` 插入同样会避开 `tool_calls` 与工具结果之间。

#### 导入酒馆世界书（SillyTavern JSON）

配置页「📖 世界书」卡片提供 **📥 导入酒馆世界书** 按钮，支持两种来源：

- **SillyTavern 世界书导出**（`entries` 为对象）：`key` / `keysecondary`、`comment`、`content`、`constant`、`selective`、`selectiveLogic`、`order`、`position`（数字）、`depth`、`disable`、`probability` / `useProbability`、`caseSensitive`、`matchWholeWords`、`group`
- **角色卡 `character_book`**（`entries` 为数组）：`keys` / `secondary_keys`、`content`、`enabled`、`insertion_order`、`position`（`before_char` / `after_char`）、`selective`、`case_sensitive`、`match_whole_words`、`extensions.position` / `extensions.depth` / `extensions.role`

转换规则：

- 酒馆 `position` 数字：`0`（↑Char）/ `1`（↓Char）/ `5`（↑EM）/ `6`（↓EM）→ `before_history` / `after_history`；`2`（↑AN）/ `3`（↓AN）→ `after_history`；`4`（@D）→ `depth`（深度取 `depth` 字段）；`7`（Outlet）不注入，导入时跳过
- 角色卡：`position` 字符串 `before_char` → `before_history`，`after_char` → `after_history`；`extensions.position=4` → `depth`（深度取 `extensions.depth`）
- `disable=true` / `enabled=false` → `Enable=false`（保留条目，可在页面手动启用）
- 空内容条目、以及无关键词且非常驻的条目不触发，导入时跳过
- `useProbability=false` 或概率非法时按 `100` 处理；`role` 数字 `0/1/2` 映射为 `system/user/assistant`
- 导入结果作为新世界书加入，重名自动加后缀，**不会覆盖现有世界书**；保存配置后生效
- 酒馆专属宏（`{{char}}` / `{{user}}` / `{{getvar::...}}` 等）与冷却/延迟（sticky / cooldown / delay）等高级设置不在导入范围内

#### 世界书示例

```json
"WorldBook": {
    "Enable": true,
    "ScanDepth": 4,
    "Recursion": false,
    "Books": [
        {
            "Enable": true,
            "Name": "默认世界书",
            "Entries": [
                {
                    "Enable": true,
                    "Name": "龙族设定",
                    "Keys": ["龙", "巨龙", "dragon"],
                    "Content": "龙族生活在北方冰原，以寒晶为食。",
                    "Role": "system",
                    "Position": "before_history",
                    "Order": 10
                },
                {
                    "Enable": true,
                    "Name": "世界背景",
                    "Constant": true,
                    "Content": "故事发生在名为艾泽兰的大陆。",
                    "Position": "after_history"
                }
            ]
        }
    ]
}
```

### 🛡️ 自定义加密 UUID

修改源码中的 `secretUUID` 常量，使用 [UUID Generator](https://www.uuidgenerator.net/) 生成自己的 UUID，增强加密安全性。

### 🔄 构建命令

项目附带了两种构建脚本：

```batch
:: 混淆编译（推荐，增加逆向难度）
构建.bat

:: 混淆编译 + 压缩 + UPX 加壳
构建(加密和压缩).bat
```

> 使用 `garble` 编译 + UPX 压缩可以有效保护你的 API 配置信息。

---

## 📁 项目结构

```
Remote Convert Ollama/
├── Remote Convert Ollama.go   # 主程序源码
├── config.json                # 配置文件（首次运行自动生成）
├── web/config.html            # 可视化配置管理页面源码（go:embed 内嵌）
├── images/                    # README 预览截图
├── vision_cache/              # 视觉代理识别结果缓存目录
├── 构建.bat                   # Windows 混淆编译脚本
├── 构建(加密和压缩).bat       # Windows 混淆编译+压缩脚本
├── README.md                  # 本文件
├── LICENSE                    # Apache 2.0 许可证
├── NOTICE                     # 版权与二次分发署名声明
└── 备份/                      # 配置文件备份目录
```

---

## 🧩 技术架构

```
┌──────────────┐     Ollama / Anthropic API     ┌──────────────────────────┐
│  VS Code     │ ──────────────────────────────> │                          │
│  VS2026      │     http://127.0.0.1:11434      │   Remote API Convert     │
│  CherryStudio│                                  │        Ollama            │
│  其他客户端   │                                  │                          │
└──────────────┘                                  │  ╭──────────────────╮   │
                                                  │  │  协议转换引擎     │   │
┌──────────────┐     OpenAI 兼容 API              │  │                  │   │
│  DeepSeek    │ <────────────────────────────── │  │ Ollama → OpenAI  │   │
│  GPT-4o      │     https://upstream/v1/...      │  │ Anthropic → OAI  │   │
│  Claude      │                                  │  │ 流式 tool_calls  │   │
│  其他服务商   │                                  │  │ Reasoning 追踪   │   │
└──────────────┘                                  │  ╰──────────────────╯   │
                                                  └──────────────────────────┘
```

### 关键技术点


| 技术                            | 用途                                                                                            |
| --------------------------------- | ------------------------------------------------------------------------------------------------- |
| Go`net/http`                    | HTTP 服务器和反向代理                                                                           |
| AES-256-GCM                     | API Key 加密存储                                                                                |
| SHA-256                         | 机器指纹 + UUID 密钥派生；跨请求复读记录摘要比对（等价全文精确比对，内存恒定）                  |
| Server-Sent Events (SSE)        | 流式响应实时转发；配置页面实时请求查看（`/api/realtime/events` 推送）                           |
| 内存环形缓冲 + 互斥锁           | 实时请求记录（`RealtimeLog`）线程安全存储，只存内存不写磁盘                                     |
| 带缓冲 channel 信号量           | 过载保护并发闸门（热更新时只替换信号量，在途请求归还到自己获取的那个 channel，不 panic 不阻塞） |
| `io.LimitReader` / `io.Discard` | 请求体上限拦截与超限后丢弃剩余 body（防 413 响应被连接 RST 抢掉）                               |
| 系统调用 (Windows)              | 控制台标题设置、磁盘卷序列号获取                                                                |
| `bufio` 流式解析                | OpenAI / Anthropic 流式数据实时转发                                                             |
| `sync.Mutex` + `map`           | reasoning_content 按「会话指纹 + 模型 ID」隔离存储（带 TTL 与条数上限）                        |

---

## ⚠️ 常见问题

<details>
<summary><b>Q: VS Code 无法连接怎么办？</b></summary>

1. 确保程序已启动并在正常运行
2. 检查 VS Code 的 Ollama URL 设置是否为 `http://127.0.0.1:11434`
3. 检查防火墙是否阻止了端口 `11434`
4. 在浏览器中访问 `http://127.0.0.1:11434/api/version` 确认服务正常
5. 检查终端日志是否有错误信息

</details>

<details>
<summary><b>Q: 提示"机器码不匹配"？</b></summary>

这是因为加密后的 API Key 绑定了当前机器的指纹。解决办法：

1. 删掉 `config.json` 中的 `OPENAI_KEY` 字段（保留 `"OPENAI_KEY": ""` 留空）
2. 在 `OPENAI_KEY` 中填入明文 API Key
3. 重新启动程序，程序会自动重新加密并回写

</details>

<details>
<summary><b>Q: 模型列表不显示？</b></summary>

1. 检查 `OPENAI_BASE` 和 `OPENAI_KEY` 是否正确
2. 启动时查看终端输出是否有"⚠️ 无法获取上游模型列表"的提示
3. 关闭 VS Code，删除其模型缓存（VS Code 会缓存模型列表）
4. 重新启动程序和 VS Code

</details>

<details>
<summary><b>Q: 支持 HTTPS 吗？</b></summary>

本程序本身只提供 HTTP 服务。如果需要在局域网中安全使用，建议在上层使用 Nginx 反向代理添加 HTTPS。

</details>

<details>
<summary><b>Q: 日志太多怎么办？</b></summary>

可以通过以下方式控制日志输出量：

- 调整 `Log_Limit` 值，日志达到该阈值后终端会自动清屏。设置为 `0` 可禁用自动清理
- 将 `Log_Headers` 设为 `false` 关闭请求头打印
- 将 `Log_Body` 设为 `false` 关闭请求体打印
- 将 `Log_Responses` 设为 `false` 关闭响应内容打印

</details>

<details>
<summary><b>Q: DeepSeek 思考模式下对话历史不连贯？</b></summary>

本程序会自动追踪上游返回的 `reasoning_content`，并在客户端下次请求时自动注入。追踪是**按「会话指纹（IP + UA）+ 模型 ID」隔离**的，只补**最后一条** assistant 消息，四条路径（Ollama 流式/非流式、OpenAI 流式/非流式）全覆盖。如果仍然有问题：

1. 确保使用的是 `StreamMode: "preserve"`（默认值）
2. 检查客户端是否发送了完整的消息历史
3. 确认对话中途**没有切换模型**——推理内容按模型 ID 隔离，换模型后旧推理不会被注入（这是有意设计，避免推理内容串号）
4. 推理记录有 30 分钟有效期，间隔太久才追问时可能已失效
5. 某些客户端可能需要手动清除对话后重新开始

</details>

<details>
<summary><b>Q: 实时请求页面看不到内容 / 怎么排查死循环？</b></summary>

1. 确认「📡 实时请求」页顶部的「启用」开关已打开并保存
2. 页面需保持打开才会连接 SSE（进入标签页自动连接，离开自动断开省资源）
3. 探活请求（`/api/version` 等）默认被过滤，可取消勾选「隐藏探活请求」查看
4. 排查死循环：展开条目查看「📡 转发上游请求体」与「📥 响应体」，并看保护徽章：
   - `dedup-trip` + `warn-inject`：上游复读且熔断/警告已介入
   - `think-tag-req/resp`：历史或响应含裸 `<thinking>`/`</thinking>` 标签（ollama cloud 死循环根因），自动替换为 `[THINK-START]`/`[THINK-END]`
   - `assistant-loop`：请求内 assistant 消息重复（Agent 自问自答）

</details>

<details>
<summary><b>Q: 实时记录会写入磁盘吗？隐私安全吗？</b></summary>

不会。实时记录仅存于程序内存，程序退出即清空。但记录包含对话内容，若配置页面未设访问密码，局域网内可访问者也能看到，建议启用访问密码。

</details>

<details>
<summary><b>Q: 高并发请求时服务端突然崩溃 / 进程直接消失，日志里没有任何错误？</b></summary>

这几乎都是**内存被撑爆后系统静默杀掉进程**（OOM Killer），所以看不到 Go 的 panic 栈。带图片的请求最容易触发——单个请求体就可能有几十 MB。

解决步骤：

1. 打开配置页「🔌 连接设置 → 🛡️ 过载保护 ProxyLimit」，**启用总开关**
2. `MaxConcurrent` 按内存设置（如 16~32），`LimitRequestBody` 带图场景建议**关闭**
3. 保存即生效，无需重启
4. 若仍崩溃，把 `MaxConcurrent` 再调小（如 8），并观察是否有个别请求长时间卡住不释放

> 💡 本程序已消除大部分内存放大（预检门禁跳过无谓的反序列化、截断不再 4 倍膨胀、复读记录只存摘要），配合 `ProxyLimit` 基本不会再 OOM。

</details>

<details>
<summary><b>Q: 客户端报「503 服务繁忙」或「413 请求体过大」？</b></summary>

两者都来自**过载保护**（`ProxyLimit`），说明防护正常工作了：

- **503**：并发已满且排队超时。调大 `MaxConcurrent`，或把 `LimitQueueTimeout` 关掉（排队不限时）
- **413**：请求体超过 `MaxRequestBodyMB`。调大该值，或把 `LimitRequestBody` 关掉（完全不限大小）

如果不想要这些限制，直接关闭 `ProxyLimit.Enable`（总开关），就会恢复成完全透明转发。

</details>

---

## 📜 许可证

本项目基于 [Apache License 2.0](LICENSE) 开源，详见 [LICENSE](LICENSE) 与 [NOTICE](NOTICE)。

- 作者：vancat · <https://github.com/haseeex>
- 二次分发（包括修改后分发、源码 / 二进制分发）必须保留 `LICENSE` 与 `NOTICE` 文件，不得移除 `NOTICE` 中的作者与 GitHub 信息
- 修改过的文件需在文件中注明已修改（Apache-2.0 第 4 条要求）

---

<p align="center">
  如果这个项目对你有帮助，欢迎 ⭐ Star 和 🍴 Fork！<br>
  Made with ❤️ by 
  <a href="https://github.com/haseeex">
    <img src="https://avatars.githubusercontent.com/u/62563787?v=4" width="32" style="border-radius:50%;" />
  </a>
</p>

</p>
