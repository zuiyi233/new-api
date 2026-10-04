# 15-P1-2-relay 内核吸收专项评审

> 任务：评估上游 `0ed497f06`（hosted-tool 转换 + reasoning 归一 + BillingUsage sidecar）与 `7c044d7c5`（`@model` 修饰符 + canonical billing identity）对本地 relay 权威语义的影响，产出"是否吸收/如何吸收"评审结论；单独立项 `bbd97446c` 计费完整性子项。
> 方法：只读调查（`git show <sha> --stat/-- <path>` + 本地文件对照），未修改源码，未 git add/commit，未派生子代理。
> 快照：本地分支 `codex/upstream-sync-20260530-20260530-002022`（HEAD `e8545c201`），`upstream/main = bdef117505`；评审对象 `0ed497f06`、`7c044d7c5`、`bbd97446c` 均为 upstream/main 祖先提交（2026-09-01/04/03）。
> 背景依据：`02-中继与渠道层.md`（§13 relaykit 兼容层、§14 Claude max_tokens、§16 Gemini 加固、§20 转换器、§21 Compact；`service/relayconvert` 为生产唯一转换语义）、`07c-上游评估-relay渠道插件任务.md`（三提交初评均为 C，bbd 计费子项 B）、`06-上游同步溯源与二开边界.md`（relaykit 反向合并、C3 口径：生产代码直用 `service/relayconvert`，冻结 `dto.Usage`/`RelayInfo` 快照）。
> 约定：证据给文件路径 + 行号（行号为评审时 HEAD 实测）；标"（待确认）"为推断。

---

## 1. 评审范围

| 提交 | 规模 | 主题 | 本报告章节 |
|---|---|---|---|
| `0ed497f06` | 149 文件，+14687/-3002 | hosted-tool 保真（`toolconv` 约 4000 行）+ reasoning 归一（`reasoning/intent.go` 609 行）+ BillingUsage sidecar（`usage_merge.go` 281 行 + `CanonicalUsage`）+ Responses↔Claude↔Gemini 直连转换器 + host 接线 | §2 |
| `7c044d7c5` | 46 文件，+2570/-542 | 显式 `@key:value` 模型修饰符（`relay/helper/model_modifier.go` 278 行）+ canonical billing identity 阶梯（`relay/helper/price.go` + `setting/ratio_setting/model_ratio.go` 397 行大改）+ `reasoning_suffix.go`/`setting/reasoning/suffix.go` 重写 | §3 |
| `bbd97446c`（独立立项） | 约 13 文件（`--stat` 头部所见） | ① Gemini modality 键归一化；② Claude legacy flat cache-creation 同步（含 zeroing）；⑦ 负 Total-Prompt 钳制 + Estimated 跨方言 OR + canonical prompt details 回填；另含 ③ 流状态 gin.Context→RelayInfo、④ Claude 渠道 serving Gemini 客户端、⑤ toolconv legacy 伪工具名、⑥ usage sidecar 挂中间流块 | §4（仅 ①②⑦ 立项；③④⑤⑥ 给出 C/暂缓理由） |

评审边界：不重复 07c 对 `eb48396d5`（JS 插件范式）、`6b659fd61`（联动暂缓）、`49ec46966`（B 适配吸收）的结论；本报告只回答"relay 内核两批大改是否吸收/如何拆粒"与"bbd 计费三子项落点"。

---

## 2. 0ed497f06 评审：整批不吸收，拆粒最多取 reasoning 语义差分

### 2.1 上游改动结构（`git show 0ed497f06 --stat`）

四个正交子项打包在一个提交：

- **A. hosted-tool 保真**：`relaykit/dto/` hosted-tool DTO + `relaykit/relayconvert/internal/toolconv/`（`decode.go` 960 行、`encode.go` 1343 行、`hosted_values.go` 171 行、`model.go` 118 行、`response.go` 515 行、`response_artifacts.go` 816 行）+ loss 策略 + citations/grounding 桥接 + hosted 流生命周期。
- **B. reasoning 归一**：`relaykit/relayconvert/reasoning/intent.go`（新建 609 行：`Effort`/`Mode`/`Source`/`Intent`、`ClientError`、`ErrEffortConflict/ErrUnsupportedEffort/ErrThinkingNotDisabled`）+ `reasoning/claude.go`（303 行）+ `reasoning/gemini.go`（374 行）+ `reasoning/suffix.go` 改写 + `setting/reasoning/suffix.go` 联动。
- **C. BillingUsage sidecar**：`relaykit/dto/usage_merge.go`（新建 281 行：`MergeUsageNonZero`/`MergeBillingUsageNonZero`）+ `relaykit/dto/billing_usage.go`（`CanonicalUsage`/`canonicalOpenAI/Claude/GeminiUsage` 约 +258）+ `service/billing_usage.go`（-158/+5：删除 `usageFrom{OpenAI,Claude,Gemini}BillingUsage` + `addGeminiInputTokenDetail` 本地实现，收敛为 `return usage.BillingUsage.CanonicalUsage()` 单行委托）+ `service/quota.go`/`service/text_quota.go`/`service/billing_session.go` 接线。
- **D. 直连转换器 + host 接线**：Responses↔Claude↔Gemini 直连请求/响应/流转换器（`internal/oai_chat/*`、`internal/oai_responses/*` 大改，删除 8 个 request golden、多个 response golden）+ `relay/channel/{openai,claude,gemini,vertex,aws,newapi}/adaptor.go` + `relay/{claude,gemini,responses,compatible}_handler.go` + `relay/chat_completions_via_responses.go` + `relay/helper/reasoning_suffix.go`（新建 145 行）+ `router/relay-router.go`（count_tokens 端点）。

### 2.2 本地对照

| 上游子项 | 本地权威语义 | 对照文件 | 冲突判定 |
|---|---|---|---|
| A hosted-tool | 本地无 hosted-tool 栈；转换注册表为 `service/relayconvert`（`converter_ids.go`/`request_registry.go`/`response_registry.go`/`text_converter_registry.go`），channel 侧 `relay/channel/{claude,gemini}/converter_registry.go` | `service/relayconvert/`（14 文件）、`relaykit/relayconvert/compat.go:1-60`（包注释 "Do not add behavior here"） | **整目录不可拷**：`toolconv/internal/*` 落在 06 §4.4 第 2 条 intentional 删除区（`relaykit/relayconvert/internal/**`、`kitutil/**`、`types/**` 已删，`git diff upstream/main -- relaykit` 为 `+407/-24965`）。拷入即恢复 2.4 万行删除 + 破坏 C3 冻结 |
| B reasoning | 本地 effort 语义：`5243e6a04`（reasoning effort relay/日志/重试/详情全链路统一，经 `relay/common/override.go:215 syncReasoningEffortAfterParamOverride` + `relay/common/relay_info.go` + `relay/claude_handler.go`）+ Responses penalty 收口（`fefde683f/bbc8fafb9/25f2df0a6`）+ 本地后缀解析 `setting/reasoning/suffix.go`（`TrimEffortSuffix`/`ParseOpenAIReasoningEffortFromModelSuffix`/`ParseDeepSeekV4ThinkingSuffix`，约 50 行级）+ 本地无 `relay/helper/model_modifier.go`/`reasoning_suffix.go` | `setting/reasoning/suffix.go:16-38`、`relay/common/override.go:215-260` | **语义可能打架**：上游 `Intent{Mode,Effort,Source}` 四源（explicit/native/suffix/pivot）+ `ErrEffortConflict` 与本地"后缀→effort→paramOverride 同步"链路无对应；但 B 是纯语义层，可做 diff 研读（见 §2.3） |
| C sidecar | 本地计费主权：`service/billing_usage.go`（273 行，保留 `usageFrom{OpenAI,Claude,Gemini}BillingUsage` + `addGeminiInputTokenDetail` + `normalizeBillingUsage/Input/OutputDetails`，`common.SaturatingTokenSum/NormalizeTokenCount` 全链路饱和）+ `service/billing_session.go`（BillingSession durable truth：租约/差额对账/`recordWalletConsumed`/`rollbackDurableRelayBillingExtensionsLocked`）+ `dto/billing_usage.go`（226 行本地 constructors/clone）+ 本地吸收过 `f11641428` 的 InputTokensDetails 合并 | `service/billing_usage.go:69-235`、`service/billing_session.go:34-454`、`dto/billing_usage.go:5-198`、`relaykit/dto/dto.go:4-20` | **方向相反，不可吸收**：上游把 `service/billing_usage.go` 的三路解码删成 `CanonicalUsage()` 单行委托（relaykit DTO 成为唯一真源）；本地恰好是反向——relaykit 只是 `type Usage = dto.Usage` 别名（`relaykit/dto/dto.go:15,20`），真源在主模块 `dto/` + `service/`。吸收 C = 把计费真源让渡给 relaykit，与 C3 口径直接冲突 |
| D 直连转换器 | 本地转换增量：`relay/channel/gemini/gemini_to_chat.go`（322 行 LOCAL-ONLY）+ `relay/channel/openai/chat_via_responses.go`（586 行，vs upstream +660/-268）+ `relay/channel/gemini/relay-gemini.go`（+1616）、`relay-claude.go`（+1100，含 max_tokens 缺省链 §14） | `relay/channel/gemini/gemini_to_chat.go`、`relay/channel/openai/chat_via_responses.go`、`service/relayconvert/chat_to_responses*.go` | **不可整批**：D 删上游 golden（8 个 request golden 删除）并重写 `internal/*`，而本地对应语义在 `service/relayconvert` 注册表 + channel 本地转换器中已有不同形态实现；整批覆盖冲掉 LOCAL-ONLY 转换器 |

补充证据——上游删除、本地保留的关键分叉点：`git show 0ed497f06 -- service/billing_usage.go` 显示上游删除 `usageFromOpenAIBillingUsage`（含 InputTokensDetails→PromptTokensDetails 回填）、`usageFromClaudeBillingUsage`（含 5m/1h 回退）、`usageFromGeminiBillingUsage`（含 modality switch + `TotalTokens==0` 派生）；本地 `service/billing_usage.go:99-235` 三函数完整保留且已加饱和换算（`common.SaturatingTokenSum`、`common.NormalizeTokenCount`），即本地在上游删除点上做了"保留 + 加固"。

### 2.3 拆粒建议

- **整批吸收：否**。149 文件四合一，A/C/D 均命中本地权威语义或冻结区，无 cherry-pick 可行路径（跨 `relaykit/internal`、`service/`、`relay/channel/*handler`，golden 删除不可逆）。
- **可独立取的子项**：
  1. **B-reasoning intent 语义差分（研读级，P2）**：单独研读 `relaykit/relayconvert/reasoning/intent.go`（609 行）+ `reasoning/claude.go` + `reasoning/gemini.go`，输出与本地 `5243e6a04` 链路的语义 diff（重点：`Source` 四源 vs 本地后缀/paramOverride 两源；`ErrEffortConflict` vs 本地静默覆盖；adaptive Claude thinking vs 本地 thinking floor 1280 `relay-claude.go:206-213`；explicit zero-token 兼容）。产物为 diff 笔记，不合入代码。若 diff 发现本地缺口（如 adaptive 模式），再单独立项手工移植到 `service/relayconvert` + `setting/reasoning/suffix.go` 形态。
  2. **A-hosted-tool（条件移植，P3，按需）**：仅当出现真实业务需求（Gemini grounding/citations、Responses hosted file_search/web_search 跨协议保真、Claude server_tool_use 跨转换）时，手工移植到 `service/relayconvert` 注册表（走本地 `converter_ids.go` 体系新增 converter id，不引入 `toolconv/` 目录，不动 relaykit）。移植前需回答 loss 策略与本地 fail-closed 退款语义的交互（待确认：上游 loss policy 的"丢弃"是否产生计费争议）。
  3. **D-`relay/helper/reasoning_suffix.go`（145 行）与 count_tokens 端点（P3）**：前者是 host 侧小文件，可研读；若本地需要，在 `service/relayconvert` 形态下重写（本地 `relay/helper/` 无此文件，冲突面小）。Claude count_tokens 端点（`controller/relay_count_tokens_test.go` 73 行 + `router/relay-router.go` 1 行）若有业务需求可单独评估，与转换层解耦。
- **不可取的子项**：C-BillingUsage sidecar 全套（含 `usage_merge.go`、`CanonicalUsage`、`service/billing_usage.go` 单行委托化、`service/quota.go`/`text_quota.go` 接线）。理由：与本地 BillingSession durable truth 主权冲突；本地 `service/billing_usage.go` 已有等价解码 + 饱和加固（上游 `CanonicalUsage` 无 `SaturatingTokenSum`，为普通 `+=`，见 `git show 0ed497f06 -- relaykit/dto/billing_usage.go` 的 `canonicalGeminiUsage` `+=` 累加——本地同等位置用 `common.SaturatingTokenSum`，`service/billing_usage.go:202-208`）。吸收 C 是计费安全倒退（违反 AGENTS.md Rule 2 饱和换算子约束）。

### 2.4 评审结论（0ed497f06）

**C（整批暂缓），与 07c 初评一致**。拆粒上限为"研读 B + 按需手工移植 A/D"，C 子项永久不吸收（除非未来重做本地计费真源，届时另立范式决策项）。

---

## 3. 7c044d7c5 评审：不吸收；model_modifier.go 可研读不可合入

### 3.1 上游改动结构（`git show 7c044d7c5 --stat`，46 文件）

- **新建** `relay/helper/model_modifier.go`（278 行）：`@key:value` 修饰解析（thinking/effort/temperature/topp）、未知键/非法值 400、`modelModifierExemptionHint` 豁免提示、去重诊断（rightmost wins）。
- **重写** `relay/helper/reasoning_suffix.go`（221 行 diff）：新增 `ApplyReasoningModelSuffix` + `parseRequestModelName`/`parseHostModelSuffix`/`overlayMappedModelModifiers`，裸别名（`-thinking`/`-nothinking`/`-thinking-<budget>`/effort tails）仅正匹配家族（gpt-*/o-series、claude-*、gemini-* 含 vendor 命名空间；`qwen-max` 保持 opaque；`EffortTailModelIDs` 为逃生舱）。
- **大改** `setting/ratio_setting/model_ratio.go`（397 行）：新增 `RoutingMatchModelName`（`FormatMatchingModelName(hostreasoning.BaseModelName(name))`）+ `HasPriceOrRatioEntry` + `HasConfiguredModelRatio`；计费阶梯收敛到 `ModelPriceHelper`（`relay/helper/price.go` +51 行）：请求名 → canonical billing 名（`base@effort:E@thinking:S` → `base@thinking:S`；顺序/重复/budget 无关；temperature/topp 永不参与定价）→ base；路由与 token limits 走 `RoutingMatchModelName`；定价查询保持 wildcard-only。
- **联动**：`setting/reasoning/suffix.go`（+210）、`setting/model_setting/global.go`（+97，豁免黑名单 + `re:` 正则）、`middleware/distributor.go`、`relay/common/relay_info.go`（`OriginModelName` 提取）、`relaykit/relayconvert/internal/shared/{claude/reasoning.go,gemini/request.go}`、i18n 七语言。
- **Breaking**：删除 OpenRouter host-invented `-thinking` 别名（`kimi-k2-thinking` 被误伤案例）；迁移路径为 `some-model@thinking:on` 或渠道映射。

### 3.2 本地对照：三处深水 + 两处无对应包袱

1. **计费身份阶梯 vs 本地定价主权**：本地 `setting/ratio_setting/model_ratio.go`（`GetModelPrice/GetModelRatio/GetCompletionRatio/GetAudioRatio` 全经 `FormatMatchingModelName` 归一，`model_ratio.go:378,414,454,477,641,649`）+ `setting/billing_setting/tiered_billing.go:48-49`（tiered 按归一化键查快照）+ `relay/helper/price.go`（`QuotaFromFloatStrict` 饱和调用点 `price.go:121,130,179,227`）构成"归一化键 → 通配符/表达式 → 饱和换算"闭环。上游阶梯引入第二套身份（canonical billing 名 `base@effort:E@thinking:S`），与本地键空间不兼容：本地价格表/表达式键无 `@` 形态，阶梯的第二跳（canonical 名）在本地永远 miss，只会回退到 base——即**合入后行为等价于"解析开销 + 诊断噪音"，零定价收益**（待确认：需实测本地价格表对含 `@` 键的匹配行为，但按 `FormatMatchingModelName` 通配符语义可推断 miss）。
2. **`@` 语法 vs 本地后缀/路由体系**：本地 compact 后缀（`setting/ratio_setting/compact_suffix.go:8 WithCompactModelSuffix`，`-openai-compact`，`model_mapped.go:75` 经 `OriginModelName` 传播）+ Advanced Custom 路由（`relay/channel/advancedcustom/adaptor.go:321 routeURL`/`365 buildRouteURL`，按模型路由到不同上游）+ 本地 effort 后缀（`setting/reasoning/suffix.go:16 TrimEffortSuffix`，`-max/-xhigh/-high/...`）。`@` 修饰符与三者存在优先级三问（均为待确认，需单独立项回答后才可动）：① `@effort:high` vs `-high` 后缀同时出现谁赢；② `@` 解析是否先于 `UpstreamModelName` 映射/`OriginModelName`（`relay/common/relay_info.go:78,105,250,287`，本地无 `BillingModelName`/`GetBillingModelName` 字段——`grep` 无命中，而上游 `price.go` 写入 `info.BillingModelName`）介入，若先于 Advanced Custom 路由匹配则改变路由结果；③ `temperature/topp never priced` 与本地条件倍率/参数覆盖审计（`relay/common/override.go:2125 BuildParamOverrideContext`）口径是否一致。
3. **`setting/ratio_setting/model_ratio.go` 397 行大改 vs 本地 tiered/billingexpr 区**：该文件是本地 billingexpr 表达式键 + tiered 快照的定价地基（Rule 7：`pkg/billingexpr/expr.md` 为准）。上游改动虽以新增函数为主，但 `FormatMatchingModelName` 语义被 `RoutingMatchModelName` 包裹一层（先 `BaseModelName` 剥修饰再归一），任何本地键若含 `@` 或与剥离逻辑交互都会改变定价（本地 compact 键含 `-` 不含 `@`，直接风险低，但间接风险在"未来本地键扩展"）。
4. **本地无 OpenRouter 包袱**：breaking change 删除的 `-thinking` 别名（`4f6d16e36` 引入）在本地无对应实现（本地 `relay/helper/` 无 `model_modifier.go`/`reasoning_suffix.go`，`ls` 确认），故该 breaking 的迁移收益本地吃不到。
5. **本地无 `re:` 黑名单需求**：上游豁免黑名单（`re:` 前缀 Go 正则）解决的是"真名含 `@tag:value`"问题；本地后缀体系用显式后缀常量，无此问题类。

### 3.3 评审结论（7c044d7c5）

- **整批吸收：否（C，暂缓），与 07c 初评一致**。
- **`@effort:` 类能力业务需求：当前无**。若未来用户提出，单独立项并前置回答 §3.2 的优先级三问 + 与 tiered 表达式键空间的兼容方案；在答案确定前，任何 `@` 解析代码不得进入请求路径（尤其不得先于 `UpstreamModelName`/`OriginModelName`/Advanced Custom 路由）。
- **`model_modifier.go` 单独研读：可以，但不合入**。作为新文件冲突面为零，研读价值在于借鉴"未知键 400 + 右值 wins + 豁免提示"三件套的错误治理形态（可用于本地后缀解析的错误信息改进，另立小项）。`6b659fd61`（effort 不再隐式重映射）随本决策联动暂缓（07c 已定 C，本地 `5243e6a04` 语义保持）。

---

## 4. bbd97446c 计费完整性子项独立立项（①②⑦）

> 说明：bbd 共 7 项，本节仅对计费完整性三子项（①②⑦）立项；③④⑤⑥ 在 §4.4 一次性给出 C/暂缓理由，不立项。

### 4.1 子项 ①：Gemini modality 键归一化

- **上游改动**：`relaykit/dto/billing_usage.go`（`canonicalGeminiUsage` + `addGeminiInputTokenDetail` 的 `switch detail.Modality` 改为 `switch normalizeGeminiModality(detail.Modality)`）+ `relaykit/dto/usage_merge.go`（新增 `normalizeGeminiModality = strings.ToUpper(strings.TrimSpace(modality))` + `mergeGeminiTokenDetails` 双路径求和）+ `relay/channel/openai/helper.go`（18 行，stream merge 路径）+ `relay/channel/gemini/relay_gemini_usage_test.go`（125 行回归）。
- **本地现状对照**：
  - `service/billing_usage.go:225-234` `addGeminiInputTokenDetail`：`switch detail.Modality` 精确匹配 `"AUDIO"/"IMAGE"/"TEXT"` 三大写常量，无归一化——**大小写/空白变体直接落空，不计入任何 bucket**（与上游修复前同病）。
  - `service/billing_usage.go:202-208` Candidates 侧同文件同病（`switch detail.Modality` 精确匹配）。
  - 本地无 `mergeGeminiTokenDetails` 等价（本地无 stream merge 归一层；`grep MergeGemini/usage_merge` 在 `service/ dto/` 无命中）——但本地 Candidates/Input 两处均用 `common.SaturatingTokenSum` 累加，重复条目求和语义已有（仅缺归一化）。
  - 上游 `normalizeGeminiModality` 本身无饱和（`+=` 累加），本地移植时必须用饱和形态。
- **优先级：P1（最高）**。独立 audio/image 计价丢计量 = 少收费（计费完整性直接缺口），且修复面积极小。
- **落点**：
  1. `service/billing_usage.go:225`（`addGeminiInputTokenDetail`）+ `:202`（Candidates switch）：`switch detail.Modality` → `switch normalizeGeminiModality(detail.Modality)`，新增本地 helper（`strings.ToUpper(strings.TrimSpace(...))`），累加保持 `common.SaturatingTokenSum` 不变（AGENTS.md Rule 2）。
  2. 回归测试仿上游 `relay_gemini_usage_test.go` 精简：大小写（`image`/`Audio`/` text `）+ 空白 + 重复条目求和 + 未知 modality 不污染现有 bucket（行为待定：丢弃 vs 进 TEXT，测试中锁定其一，推荐丢弃并计数（待确认：本地是否有未知 modality 审计口径））。
  3. 不碰 `relaykit/`（本地 relaykit 为别名层，无独立 modality switch）；不引入 `usage_merge.go`。

### 4.2 子项 ②：Claude legacy flat cache-creation 同步（含 zeroing）

- **上游改动**：`relaykit/dto/billing_usage.go` `canonicalClaudeUsage`：以 `CacheCreation != nil`（presence，非零值）为判别——有子对象则 5m/1h 全取子对象（含显式零，覆盖 flat 旧值），无子对象才回退 flat（`ClaudeCacheCreation5m/1hTokens`）；`usage_merge.go` `MergeClaudeUsageNonZero`（bbd 由小写提升为导出 + 同步块：`incoming.CacheCreation != nil` 时 flat 整体覆写为子对象值，含零值）+ `relay/channel/claude/adaptor_test.go`（97 行回归）。堵住"级联部署中 1h-cache 旧高水位残留导致超收"。
- **本地现状对照**：
  - `service/billing_usage.go:151-157`：`cacheCreation5m = GetCacheCreation5mTokens(); if == 0 → flat`（零值回退）。**上游指出的 bug 在本地存在**：子对象显式零（1h-cache 被修正为 0）会被 flat 旧高水位覆盖 → 级联超收。
  - `relay/channel/claude/relay-claude.go:714-722`：归一化保留 `raw.CacheCreation != nil` 分支（子对象各字段 `NormalizeTokenCount`），但未做"子对象→flat 回写同步"，flat 与子对象可能分叉。
  - `dto/billing_usage.go:173 cloneClaudeUsage` + `service/billing_usage.go:244-245` `normalizeBillingUsage` 对 flat 字段的保留行为与 zeroing 的交互需在移植时一并锁定（待确认：`normalizeBillingUsage` 是否会复活已 zero 的 flat 值）。
- **优先级：P1（与 ① 并列）**。超收是面向用户的计费事故类缺口；修复为纯条件改写，风险低。
- **落点**：
  1. `service/billing_usage.go:151-157`：改零值回退为 presence 判别——需确认本地 `dto.ClaudeUsage.CacheCreation` 为指针非 nil 即可用（`relay-claude.go:719` 已用 `raw.CacheCreation != nil`，DTO 侧具备条件（待确认：`dto.ClaudeUsage` 定义中 `CacheCreation` 指针类型））。语义：`if claudeUsage.CacheCreation != nil { 5m/1h = Get*(...)（含零） } else { 5m/1h = flat }`。
  2. `relay/channel/claude/relay-claude.go:719-722` 分支内补 flat 回写（子对象→`normalized.ClaudeCacheCreation5m/1hTokens`，含零），与上游 merge 侧同步块同义、用本地归一化形态。
  3. 回归测试：子对象显式零 + flat 旧高水位 → 期望 flat 被 zero（超收关闭）；无子对象 + flat 有值 → 回退保留；双双为零 → 零。
  4. 不引入 `MergeClaudeUsageNonZero`（本地无 merge 层）；不碰 relaykit。

### 4.3 子项 ⑦：负 Total-Prompt 钳制 + Estimated 跨方言 OR + canonical prompt details 回填

- **上游改动**：`relaykit/dto/billing_usage.go` `canonicalGeminiUsage`：`CompletionTokens = TotalTokens - PromptTokens` 后补 `if < 0 → 0`；`canonicalOpenAIUsage`：InputTokensDetails→PromptTokensDetails 由逐字段 `== 0` 回填改为"整对象 field-wise merge"（`filled = *InputTokensDetails; mergeInputTokenDetails(&filled, PromptTokensDetails)`，PromptTokensDetails 已有值者优先）；`usage_merge.go` `MergeBillingUsageNonZero`：跨方言替换时 `replaced.Estimated = current.Estimated || incoming.Estimated`。
- **本地现状对照**：
  - **负派生**：本地 `service/billing_usage.go:213-217` 已有守卫 `if usage.TotalTokens == 0 → 求和 else if CompletionTokens <= 0 → if TotalTokens > PromptTokens 才减`——**负值已被 `>` 守卫挡掉，等价于钳制**（语义等价，无需移植；上游是先减后钳，本地是先判后减，结果一致）。
  - **Estimated OR**：本地 `service/billing_usage.go:39-50` 按 `BillingUsage.Estimated` 分流记 `*-estimated` billing path（`usageBillingPath{OpenAI,Anthropic,Gemini}Estimated`）；但本地无跨方言替换语义（无 merge 层），**无 OR 的附着点**——移植 Estimated OR 的前提是引入 merge 层，而 merge 层已在 §2.3 判为不吸收。故本项本地无落点（待确认：本地流式路径是否存在"方言替换丢 Estimated"的实例；若有，应以本地形态单修，不抄 OR）。
  - **prompt details 回填**：本地 `service/billing_usage.go:116-140` 为逐字段 `== 0` 回填（与上游修复前同构）。上游 field-wise merge 与本地语义差异：重叠字段谁优先（上游：PromptTokensDetails 优先；本地：同，`== 0` 才填）——**两者在"零值"语义下等价**；差异仅在"显式零 vs 缺失"的区分度（本地 DTO 若不区分零/缺失，则两种写法行为一致（待确认：`InputTokenDetails` 字段是否为非指针标量））。若一致，则此项无需移植；若本地未来引入可空语义，再取 merge 形态。
- **优先级：P2（观察）**。三小项中：负派生本地已有等价（不移植）；Estimated OR 无附着点（不移植）；details 回填大概率等价（确认后关闭）。
- **落点**：先做两个（待确认）点的代码确认（`InputTokenDetails` 零/缺失语义；流路径 Estimated 丢失实例），确认等价即关闭本项，不写代码。若确认 details 语义有差，落点为 `service/billing_usage.go:116-140` 改 field-wise merge（保持饱和语义）。

### 4.4 bbd 其余项（③④⑤⑥）：不立项

| 项 | 内容 | 不立项理由 |
|---|---|---|
| ③ | 流状态 gin.Context→RelayInfo（`relay/common/relay_info.go` +16 行 `ClaudeToChatStreamState/ChatToGeminiStreamState: any` + `InitChannelMeta` 重置）+ `relay/channel/claude/adaptor.go` 12 行 | `RelayInfo` 字段增减触兼容层快照（§5）；`any` 类型状态与本地错误治理（`types/upstream_error_*`）风格冲突；"重试重置流状态"思想可记为 P3 技术债，未来以本地类型化形态实现，不取 `any` 字段 |
| ④ | Claude 渠道 serving Gemini 客户端（经 Chat 枢轴；`relay-claude.go` +99、`relay-gemini.go` +3） | 触本地大改文件（`relay-claude.go` +1100、`relay-gemini.go` +1616）上的流状态管理；本地 `gemini_to_chat.go` 已覆盖 Gemini→Chat 方向，剩余方向（Claude 渠道 serving Gemini）无业务需求证据；等转换层决策（C） |
| ⑤ | toolconv legacy 伪工具名（googleSearch/codeExecution/urlContext） | 依赖 `toolconv/` 目录（§2.2-A 已判整目录不可拷）；本地 Gemini→Chat 转换器若遇同类伪工具名，以本地形态单修（另立 P3，需复现） |
| ⑥ | usage sidecar 挂中间流块 + Claude 流 merge 保 sidecar | 依赖 sidecar + merge 两层（§2.3-C 已判不吸收）；"流首包即带上游真值"的结算时效思想记 P3（待确认：本地流式结算是终端 usage 还是累积，01 计费域确认） |

---

## 5. relaykit 冻结保护核查

冻结内容（06 §4.4 + C3 口径）：`relaykit/` 为 re-export 兼容层（`relaykit/dto/dto.go:15,20` `type Usage = dto.Usage`/`type BillingUsage = dto.BillingUsage` 别名；`relaykit/relayconvert/compat.go` 全量委托 `service/relayconvert`，包注释禁行为）；`dto.Usage`/`RelayInfo` 快照 + 回归测试（`relaykit/relayconvert/compat_test.go:16,45`、`dto/billing_usage_test.go`）。

| 吸收动作 | 是否破冻结 | 落地方式（不动 relaykit） |
|---|---|---|
| 0ed 整批 | **破**：`relaykit/dto/*`（billing_usage/usage_merge/hosted-tool DTO/openai_request/openai_response/claude/gemini/reasoning_state/channel_settings）+ `relaykit/relayconvert/internal/*` 全量恢复 + `relaykit/types/conversion.go`（convdiag）+ golden 删除；`RelayInfo` +88 行（`relay/common/relay_info.go`）改快照 | 不吸收，无落地问题 |
| 0ed-B 研读 | 不破（只读） | diff 笔记；若立项移植，落 `service/relayconvert` + `setting/reasoning/suffix.go` |
| 0ed-A/D 按需移植 | 不破（条件：走本地注册表，不建 `toolconv/`，不改 `relaykit/`） | 新增 converter id（`service/relayconvert/converter_ids.go`）+ channel 本地转换器形态 |
| 7c 整批 | **破**：`setting/ratio_setting/model_ratio.go`（本地 tiered 键区）+ `relay/helper/price.go`（`info.BillingModelName` 写入——本地 `RelayInfo` 无此字段，`grep BillingModelName` 在 `relay/service` 无命中，合入即改 `RelayInfo` 快照）+ `relaykit/relayconvert/internal/shared/*` + `setting/model_setting/global.go` 豁免黑名单 | 不吸收；`model_modifier.go` 只读研读 |
| bbd-①② | **不破**：仅 `service/billing_usage.go` + `relay/channel/claude/relay-claude.go` + 测试，无 `RelayInfo`/DTO 形状变更（presence 判别与 flat 回写均为赋值语义，不增字段） | 直接落 §4.1/§4.2 落点；回归测试放 `service/` + `relay/channel/claude/` 本地测试文件 |
| bbd-⑦ | 不破（若确认等价则零改动；若改 details 回填，仅 `service/billing_usage.go` 函数内改写） | 同上 |
| bbd-③ | **破**（`RelayInfo` +`any` 字段改快照） | 不取（已判 C） |

核查结论：**本报告推荐的所有吸收动作（bbd-①② + 研读类）均不破坏 relaykit 冻结**；所有会破坏冻结的动作（0ed/7c 整批、bbd-③）均已判不吸收。移植铁律：任何吸收以本地 `service/relayconvert` 形态落地（新增 converter id / 本地函数改写 / 本地测试），`relaykit/` 目录零改动；`RelayInfo` 零字段增减；`dto.Usage`/`dto.BillingUsage` 零形状变更（仅函数内语义修正）。

---

## 6. 结论与推荐

### 6.1 结论表

| 对象 | 结论 | 一句话理由 |
|---|---|---|
| `0ed497f06` 整批（149 文件） | **C：不吸收** | A/C/D 命中 relaykit 冻结区 + 本地计费/转换主权；C（sidecar）还是计费安全倒退（缺饱和） |
| `0ed497f06`-B reasoning intent | **研读级拆粒（P2）**：单读 `intent.go`/`claude.go`/`gemini.go` 出语义 diff，不合入 | 唯一可独立研读的子项；与 `5243e6a04` 的打架点需 diff 先行 |
| `0ed497f06`-A hosted-tool / D 直连转换器 | **按需手工移植（P3）**，走 `service/relayconvert` 注册表 | 无当前业务需求证据；移植禁建 `toolconv/`、禁动 relaykit |
| `0ed497f06`-C sidecar | **永久不吸收** | 计费真源让渡 + 缺 `SaturatingTokenSum`，违 Rule 2 |
| `7c044d7c5` 整批（46 文件） | **C：不吸收** | canonical 阶梯本地零收益 + `@` 与 compact/AdvancedCustom 三问未答 + `model_ratio.go` 定价地基风险 |
| `7c044d7c5` `@effort:` 能力 | **无业务需求，不立项**；`model_modifier.go` 可研读（错误治理三件套借鉴） | 未来立项前置 §3.2 三问 |
| `bbd97446c`-① modality 归一化 | **B：独立移植，P1** | 少收费缺口；落点 `service/billing_usage.go:202,225` + 测试 |
| `bbd97446c`-② flat cache-creation zeroing | **B：独立移植，P1** | 超收缺口；落点 `service/billing_usage.go:151-157` + `relay-claude.go:719-722` + 测试 |
| `bbd97446c`-⑦ 三小项 | **P2 观察**：负派生已有等价（不移植）；Estimated OR 无附着点（不移植）；details 回填待确认后大概率关闭 | 先做两处代码确认，零改动关闭优先 |
| bbd-③④⑤⑥ | **不立项（C/暂缓）** | ③破 RelayInfo 快照；④⑥依赖不吸收的转换/sidecar 地基；⑤依赖 toolconv 目录 |
| relaykit 冻结 | **安全**：推荐动作零破坏 | 铁律：`relaykit/` 零改动、`RelayInfo` 零字段、`dto` 零形状变更 |

### 6.2 推荐执行顺序

1. **本周可做（P1）**：bbd-① + bbd-② 手工移植（含回归测试），两处均在 `service/billing_usage.go`（+ `relay-claude.go` 一处），可单 PR 合批（均属计费完整性，需 01 计费域复核口径：未知 modality 处置、flat 回退语义）。
2. **次周（P2）**：0ed-B reasoning 语义 diff 笔记；bbd-⑦ 两处（待确认）代码确认后关闭或微修。
3. **按需（P3）**：hosted-tool/直连转换器/count_tokens 端点、`model_modifier.go` 错误治理借鉴、bbd-③思想（类型化重试重置）——均需先有业务需求或复现，不主动排期。
4. **持续冻结**：`relaykit/`、`RelayInfo`、`dto.Usage/BillingUsage` 形状变更需经本评审铁律（§5）复核；`setting/ratio_setting/model_ratio.go` 的任何改动需经 tiered/billingexpr 域（Rule 7）复核。

### 6.3 验证缺口与限制（必须说明）

- 只读调查：未编译、未跑测试，所有"等价/缺口"判定基于文本对照；P1 移植 PR 必须补回归测试并跑 `service/` + `relay/channel/claude|gemini/` 相关用例。
- 四处"（待确认）"需在执行前闭环：① 未知 modality 处置口径；②-⑦ `normalizeBillingUsage` 与 zeroing 的交互、`dto.ClaudeUsage.CacheCreation` 指针类型；⑦ `InputTokenDetails` 零/缺失语义、流路径 Estimated 实例；A-hosted-tool loss 策略与 fail-closed 退款交互；§3.2 `@` 三问（含本地价格表对 `@` 键实测）。
- 本报告未评估 `0ed497f06` 中 `relay/helper/price.go` 33 行（`HandleGroupRatio` 相关）与 `service/text_quota.go` 79 行测试的独立价值（被 C 子项整体否决时连带搁置；若未来有人主张单取，需另立小项）。
- 上游 ref 漂移风险：评审基于 `0ed497f06/7c044d7c5/bbd97446c` 三个提交的 `git show`；若 `upstream/main` 在此三提交之后对同文件有跟进修复，移植时需以 `bdef11750` 树为准 rebase 语义。
