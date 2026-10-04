# 07c-上游评估：relay / 渠道 / 模型 / 插件 / 任务域（f11641428..upstream/main，bdef11750）

> 评估人：relay/渠道/插件/任务域评估员 ｜ 日期：2026-09-10 ｜ 只读调查，未改源码，未派生子代理。
> 区间：本地基线 `f11641428`（2026-08-18）→ `upstream/main` `bdef11750`（2026-09-09）。
> 必读对照：`02-中继与渠道层.md`（21 功能点）、`00-总览 §3.3`、`06-上游同步溯源与二开边界.md`（§4 分类法 + 同名大模块覆盖风险清单）。
> 分类口径（沿用 08-15 Trellis）：**A=立即吸收 / B=适配后吸收 / C=暂缓（待范式决策）/ D=已覆盖无需 / E=不适用或不值得**。

## 导言

本区间上游在 relay/任务域发生了**范式级迁移**：`eb48396d5`（336 文件）删除全部 Go 任务适配器、代之以沙箱 JS 插件体系（`pkg/jsplugin` + `plugins/tasks/*.js` + `relay/channel/task/jsplugin`），后续 10+ 个提交（轮询钩子、别名解析、MiniMax-H3、wan3.0、Sora 字段保留、插件市场 web）全部建在这套新地基上。与此同时 `0ed497f06`（149 文件）与 `7c044d7c5`（46 文件）在 relaykit 内核大改转换/推理归一/计费身份——恰好命中本地三处权威语义（`service/relayconvert` 注册表、`relaykit` 薄兼容层冻结、`BillingSession`/饱和防溢出计费体系）。因此本报告的核心结论是**分层处理**：插件体系整体 C（等范式决策），但其上承载的新模型能力（wan3.0、MiniMax-H3）B（手工移植到本地 Go 适配器）；relay 内核大改 C（暂缓整批），其中点状修复 B（逐项手工移植）；小补丁多为 A/B。

本地对照关键事实（现场命令验证）：

- 本地 `relay/channel/task/` 下 Go 适配器**全部健在**：`ali/doubao/gemini/hailuo/jimeng/kling/sora/suno/vertex/vidu/taskcommon`；本地无 `pkg/jsplugin`、无 `plugins/` 目录。
- 本地 `relaykit/` 仅 `doc.go + dto + relayconvert/compat.go`（薄兼容层，冻结 `dto.Usage`/RelayInfo 快照）；`relaykit/relayconvert/internal/**` 系 intentional 删除。
- 本地 `service/relayconvert/` 为薄注册表（converter_ids/request/response/text registry），是生产唯一转换语义。
- **渠道编号冲突**：本地 `NewAPI=59/Sub2API=60/Dummy=61`；上游本区间新增 `ChannelTypeTaskPlugin = 61`——与本地 `Dummy=61` **同号碰撞**。任何吸收前必须先解决编号。
- 本地无 `relay/helper/model_modifier.go`、`reasoning_suffix.go`（`7c044d7c5` 新增文件，冲突面小；但它改的 `setting/ratio_setting/model_ratio.go` 是本地 tiered 计费区）。
- 本地火山引擎 `GetRequestURL` 已用 `/api/v3/...`（`relay/channel/volcengine/adaptor.go:252-275`），与 `876903a8e` 的修复方向一致。

---

### eb48396d5 feat(task): replace built-in task adaptors with a sandboxed JS plugin system（336 文件）

- 功能说明：删除 `relay/channel/task/{ali,doubao,gemini,hailuo,jimeng,kling,sora,suno,vertex,vidu}` 全部 Go 适配器（及 constants/tests），新增：`pkg/jsplugin`（沙箱引擎 goja 系 + registry + routing + 模型别名折叠）、`plugins/tasks/*.js`（10 个任务插件：alibaba/doubao/google/hailuo/jimeng/kling/sora/sunoapi/vertex-ai/vidu）、`relay/channel/task/jsplugin`（统一 Go 宿主适配器 1430 行 + 测试）、`controller/task_plugin*.go` + `plugin_protocol*.go`（插件协议/调试/限流 API）、`constant.ChannelTypeTaskPlugin = 61`、`docs/plugin-api/`（v1 协议文档/d.ts/schema），以及 `web/src` 插件市场前端。任务体系从"每渠道一个 Go adaptor"迁移为"一个 Go 宿主 + N 个 JS 插件"。
- 本地对照：本地任务渠道是改写最重的资产之一——Task Ali 适配器 +516 行（Wan2.7/双阶段校验/canonical 缓存/时长钳制）、kling/hailuo/sora 均有本地差分、egress 出站代理透传接在各任务渠道、任务退款 durable 收据 + fail-closed 批量退款绑在 `service/task_billing*.go`/`task_polling.go`。本地完全没有 JS 插件栈。整批 cherry-pick = 用上游实现**整体替换**本地深度改写，属 06 文档"同名大模块整目录覆盖"最高风险项。
- 分类：**C（暂缓，待范式决策）**——这是任务体系的范式迁移，不是增量补丁。
- 建议动作：① 不整批吸收；② 若决定迁移，需先做映射表（本地 Ali Wan2.7 语义/egress 透传/退款收据/fail-closed → 插件协议的对应缺口），以 ali 为试点逐渠道替换；③ 若不迁移，则后续所有插件栈提交（本报告 9df450fe5/6c22550ea/aece11d2f/73afad588/3b4652269/a20574136/9bf328d97 等）一律按"语义手工移植到 Go 适配器"处理。
- 风险：`ChannelTypeTaskPlugin=61` 与本地 `Dummy=61` 同号碰撞（且上游 Sub2API=59/NewAPI=60 与本地对调，`constant/channel.go` 整段不可覆盖）；egress 透传在 jsplugin 宿主中无对应；本地任务计费收据语义在插件结算路径中无对应；`web/src` 插件市场前端与本地双前端路径差异（default/classic 均需重做）。

### 0ed497f06 feat(relay): hosted-tool conversion fidelity, reasoning normalization, billing usage integrity（149 文件）

- 功能说明：四合一——① relaykit 内新增协议中立 hosted-tool DTO + `toolconv` 编解码层（decode/encode/response/response_artifacts/hosted_values，约 4000 行）及 loss 策略；② 推理归一（`relaykit/relayconvert/reasoning/intent.go` 609 行 + claude/gemini 意图映射 + 后缀解析 Host 边界化）；③ BillingUsage sidecar 跨 relay 跳数透传与单调合并；④ Responses↔Claude↔Gemini 直连转换器 + Claude count_tokens 端点。另动 `service/billing_usage.go`、`service/quota.go`、`setting/model_setting/global.go`。
- 本地对照：四处命中本地权威语义——① `toolconv/internal/*` 落在本地 intentional 删除区（06 §4.4 第 2 条：只取直接路由/点状修复，不拷 internal 全量）；② 推理归一 vs 本地 `5243e6a04`（reasoning effort 全链路统一）+ Responses penalty 收口，语义可能打架；③ BillingUsage sidecar/merge vs 本地 BillingSession durable truth + `service/billing_usage.go`（本地吸收过 f11641428 的 InputTokensDetails 合并计费，语义本地权威）；④ 直连转换器 vs 本地 `gemini_to_chat.go`（LOCAL-ONLY）+ `chat_via_responses.go` 大改（+660）。整批覆盖 = 高危。
- 分类：**C（整批暂缓）**，其中子项 `bbd97446c` 的计费修复另行 B 评估（见下）。
- 建议动作：拆粒吸收——hosted-tool 保真能力若有业务需求，手工移植到 `service/relayconvert` 注册表（走本地 converter_ids 体系，不引入 toolconv 目录）；reasoning intent 与本地 effort 语义先做语义 diff 再定；billing sidecar 部分必须经计费域评审（01 报告域）后才动。
- 风险：relaykit 兼容层冻结（`dto.Usage`/RelayInfo 快照 + 回归测试）可能被上游 DTO 改动打破；`service/billing_usage.go` 是本地计费主战场，BillingSession 租约/差额对账语义不可被 sidecar 合并覆盖。

### 7c044d7c5 feat(relay): explicit @ model modifiers and canonical billing identity（46 文件）

- 功能说明：模型名后处理重建为显式 `@key:value` 修饰语法（thinking/effort/temperature/topp），覆盖请求字段、穿透模型映射、落 consume 日志诊断；计费身份经 `ModelPriceHelper` 阶梯解析（请求名 → canonical billing 名 → base）；裸别名（`-thinking` 等）仅正匹配家族；新增 `relay/helper/model_modifier.go`（278 行）、`reasoning_suffix.go` 重写；`setting/ratio_setting/model_ratio.go` 大改（397 行）；含对 OpenRouter 的 breaking change（删 host-invented `-thinking` 别名）。
- 本地对照：本地无 modifier/suffix 文件（新增文件本身冲突小），但三处深水——① `setting/ratio_setting/model_ratio.go` 是本地 billingexpr/tiered 计费区；② 计费身份阶梯 vs 本地 compact 后缀体系（`WithCompactModelSuffix`）与按路由定价（Advanced Custom 模型路由），`@` 语法与 `re:` 正则/compact 后缀可能互斥或歧义；③ `relay/helper/price.go` 是本地饱和换算调用点。
- 分类：**C（暂缓）**——计费身份是本地权威语义，不可整批跟随；且 OpenRouter breaking change 在本地无对应包袱。
- 建议动作：若有用户要 `@effort:` 类能力，单独立项（需同时回答与 compact 后缀/AdvancedCustom 路由/tiered 表达式的优先级）；`model_modifier.go` 作为新文件可单独研读，但不合入直到计费方案确定。
- 风险：modifier 解析若先于本地 `UpstreamModelName` 映射/路由匹配介入，会改变 Advanced Custom 路由与定价结果；`temperature/topp never priced` 与本地条件倍率展示（`423a892d8`）需对齐口径。

### 6b659fd61 fix(relay): preserve reasoning effort without implicit remapping

- 功能说明：`7c044d7c5` + `0ed497f06` 推理栈上的跟进修复——effort 不再被隐式重映射（deepseek/volcengine/xai/openai adaptor + `model_modifier.go` + reasoning intent/suffix 联动）。
- 本地对照：依赖上两者的语义地基，本地均未吸收；本地 effort 语义由 `5243e6a04` 全链路统一。
- 分类：**C（联动暂缓）**——随 `7c044d7c5`/`0ed497f06` 决策联动，单独 cherry-pick 无意义。
- 建议动作：暂存；若未来吸收推理归一，则此修复必须同批带入。
- 风险：低（独立小 diff），风险在"漏带"而非"误合"。

### 49ec46966 fix(relay): apply model-specific OpenAI chat capabilities（#7211）

- 功能说明：`IsOpenAIGPT5Model` 从字面前缀 `gpt-5` 改为"主版本 >= 5"匹配，使 `gpt-6-astra` 及后续世代走 `max_completion_tokens` 规则（temperature/top_p/logprobs 同理）；`buildTestRequest` 直接发 `max_completion_tokens`；另拆分 OpenAI chat 模型兼容规则（`relaykit/dto/openai_request.go` +75）。有 Azure `gpt-6-astra` 真机验证（旧逻辑 400 vs 新逻辑 200）。
- 本地对照：本地 `relay/channel/openai/adaptor.go`（MaxTokens→MaxCompletionTokens 迁移链）与 `chat_via_responses.go` 深度改写；`relaykit/dto/openai_request.go` 属兼容层冻结区（不可整文件覆盖）。但"新世代模型被 400 拒" 是用户可见故障，且与本地语义无冲突（纯能力表扩展）。
- 分类：**B（适配后吸收）**。
- 建议动作：手工移植"主版本>=5"判定 + `buildTestRequest` 改动到本地 openai adaptor；`relaykit/dto` 部分只取语义、用本地 `dto/` 形态重写；补一条 `gpt-6-astra` 回归用例（仿上游 `channel_test_request_test.go` 236 行，精简即可）。
- 风险：relaykit dto 冻结——只抄语义不抄文件；`IsOpenAI*Model` 系列 helper 本地若有分叉，需统一入口（上游已收敛到单一 helper，可借鉴）。

### bbd97446c fix(relay): follow-up billing integrity and conversion completions（#7170）

- 功能说明：① Gemini modality 键归一化（大小写/空白不再丢独立 audio/image 计价，stream merge 与 settlement 双路径求和）；② Claude legacy flat cache-creation 字段与 CacheCreation 子对象同步（含 zeroing），堵 1h-cache 级联超收；③ Chat→Claude/Chat→Gemini 流转换状态从 `gin.Context` 搬到 `RelayInfo`（重试可重置）；④ Claude 渠道 serving Gemini 格式客户端（经 Chat 枢轴）；⑤ toolconv 识别 legacy 伪工具名；⑥ Gemini usage sidecar 挂中间流块；⑦ 负 Total-Prompt 派生钳制 + Estimated 跨方言 OR + canonical prompt details 回填。有 live E2E billing 测试背书。
- 本地对照：①②⑦ 是计费完整性修复，与本地 BillingSession/饱和体系**同向不同路**——可能正是本地也缺的补丁；③ 触本地大改文件（`relay-claude.go` +1100、`relay-gemini.go` +1616，流状态管理本地有自己的形态）；④ 触本地 `converter_registry.go` + `gemini_to_chat.go` 体系。
- 分类：**B（适配后吸收，计费子项优先）**，其中 ③④ 按 C 处理（等转换层决策）。
- 建议动作：①②⑦ 由计费域（01 报告）评审后手工移植（尤其 modality 求和 vs 本地 usage 合并、`Estimated` 语义 vs 本地 durable truth）；③ 的"重试重置流状态"思想可借鉴，但用本地 RelayInfo 形态实现；④ 暂缓（本地 Gemini→Chat 转换器已覆盖部分方向）。
- 风险：`service/billing_usage.go`、`relaykit/dto/billing_usage.go|usage_merge.go` 与本地 InputTokensDetails 合并计费语义叠加，需防双算；`RelayInfo` 字段增减触兼容层快照。

### 9df450fe5 feat(task): give polling hooks a real query context, host HTTP classification, bounded poll failures

- 功能说明：插件轮询钩子契约升级——`TaskQueryContext`（从持久化 Task 行重建：taskId/model/upstreamModel/baseUrl/apiKey/auth/data/state）替代空心 context；`parseTaskResult/parseBatchResult` 新增 `{status, headers}` 第三参数；`UNKNOWN` 状态显式化（禁止用 IN_PROGRESS 掩盖未知 body）；宿主做 HTTP 分类 + 有界 poll 失败（ ранее 404/ revoked key 会占着预扣费挂 24h）。36 文件，含 `service/task_polling.go` +273、`relay/channel/task/jsplugin/adaptor.go` +225。
- 本地对照：完全建在插件栈上（`pkg/jsplugin` + jsplugin 宿主 + `plugins/tasks/*.js` 全员改动），本地无对应地基；但"未知 body 无限 IN_PROGRESS 占预扣费"是本地任务链路同样可能存在的缺陷类（本地 `sweepTimedOutTasks` 兜底超时任务，见 02 §1）。
- 分类：**C（随插件范式决策）**，思想 B（可借鉴）。
- 建议动作：不吸收代码；本地侧单独立项自查一次 Go 任务轮询的"未知响应体"处理（是否同样回 IN_PROGRESS 死等），有则按本地形态修。
- 风险：`service/task_polling.go` 是本地 fail-closed 退款链，整段覆盖必毁本地语义；`model/task.go` +46 亦不可覆盖。

### 32c261923 fix(task): explain 503 when a plugin-claimed model has no channel

- 功能说明：插件声明模型无可用渠道时，distributor 经 `noAvailableChannelMessage` 返回点名插件的 503（指引禁用/覆盖），非插件请求保持通用文案。仅 4 文件（`middleware/distributor.go` +19、三语 i18n 各 1 行）。
- 本地对照：本地 `middleware/distributor.go` 深度改写（egress 选路接入、Advanced Custom 路由）；本地无插件声明模型概念。
- 分类：**E（不适用，无插件栈则无此分支）**。
- 建议动作：不吸收；若未来迁移插件体系时同批带入（文案需补本地-egress 语境）。
- 风险：无（小 diff，但语义无宿主）。

### 6c22550ea feat(task): resolve channel-mapped aliases and case variants for plugin models

- 功能说明：channel `model_mapping` 键成为任务插件模型的一等别名——`model/task_model_alias.go`（新建 212 行，链式跟随+环检测+60s TTL）、`PinTaskPluginEndpoint` 先解别名再 pin、`ModelMappedHelper` 前移到 submit hook 之前、计费身份保持原名。23 文件 968 行。
- 本地对照：正中本地两处权威语义——Task Ali"映射后重跑转换/按最终模型计价"（02 §12）与 Ali"UpstreamModelName 协议判断"（02 §11）；但实现完全基于插件路由（`middleware/task_plugin*.go`、`pkg/jsplugin/routing.go`），本地无对应文件。
- 分类：**C（随插件决策）**，语义已在本地覆盖（D 侧少许）。
- 建议动作：不吸收；本地 Go 链路的"别名→最终模型计费/协议"语义已有（Ali 双阶段校验），可对照自查 kling/hailuo/sora 是否同等完备即可。
- 风险：`model/pricing.go` +15 与本地 tiered/条件倍率叠加需评审——但不吸收则无风险。

### 210734bb7 refactor(task): remove the custom-plugin layer switch

- 功能说明：删除 `TaskPluginOverrideEnabled` 三层开关中的自定义层（无 UI 的死开关，且关闭时会误标全部第三方插件"平台不可用"）。纯删除 236 行。
- 本地对照：本地无插件开关体系（`constant/task.go`、`model/option.go` 均无对应符号）。
- 分类：**E（不适用）**。
- 建议动作：无；仅记录"上游插件开关收敛为两级"，供未来迁移参考。
- 风险：无。

### 92bc7ff73 fix(plugins): make sunoapi alias-safe and lock alias echo across built-ins

- 功能说明：sunoapi 解码改读 `ctx.upstreamModel || ctx.model`、回显 `ctx.model`、修 lyrics/music 分支误读 `ctx.requestBody.model`、去空 Accept/Content-Type；sunoapi 升 1.0.2；全内置插件别名回显表测。
- 本地对照：本地 suno 为 Go 适配器（`relay/channel/task/suno/adaptor.go` + models.go），无 plugin.js；但"别名回显用原始名、解码用映射后名"正是本地 Ali 双阶段校验的同构思想。
- 分类：**B（语义移植到本地 suno Go 适配器）**，自查级小活。
- 建议动作：检查本地 suno 适配器在 model_mapping 别名下的解码/回显/计费身份是否一致，不一致则按"解码用映射后、回显用原始"修；空请求头问题顺手查一次。
- 风险：极低（本地文件，未触共享层）。

### 6298b0f32 fix(plugin): suppress factory layer when disabling an overridden task plugin

- 功能说明：禁用"工厂内置+覆盖行"并存的插件时，key 同步进入 disabled-factory 集，列表报 `disabled` 而非 `disabled_fallback`；修同名上传路由冲突（如 minimax-h3 vs MiniMax-H3 大小写）。
- 本地对照：本地无工厂/覆盖双层模型。
- 分类：**E（不适用）**。
- 建议动作：无；大小写冲突思想（MiniMax-H3）可记入 `6c22550ea` 的自查项。
- 风险：无。

### 984330920 feat(web): improve plugin management and marketplace（43 文件）

- 功能说明：`web/src` 插件市场前端大改（安装对话框、插件卡片/详情、图标文件/图片、meta 预览、website 字段等）。
- 本地对照：本地无插件前端；且路径为上游单前端 `web/src`，本地是 `web/default` + `web/classic` 双前端（06 §2 结构性证据：本地 `web/src` 是被掏空的旧树残留）。
- 分类：**E（不适用；随插件范式决策联动）**。
- 建议动作：不吸收；未来若迁移插件体系，前端需按 default（React19/Rsbuild/BaseUI）重做，classic 按受控同步处理。
- 风险：`web/src` 路径提交合入本地会污染旧树残留目录，禁止直接 cherry-pick。

### 99974a814 feat(plugins): extend plugin metadata and icon support

- 功能说明：插件元数据扩展（website/icon 文件等，`docs/plugin-api` schema/d.ts 同步）+ `pkg/jsplugin/icon.go`（新建 126 行）+ registry 元数据链 + `model/task_plugin.go`/`model/pricing.go`。
- 本地对照：地基全缺（`pkg/jsplugin`、`model/task_plugin.go`、`plugins/embed.go` 均不存在于本地）。
- 分类：**E（不适用，随插件决策）**。
- 建议动作：不吸收；协议设计（schema 可选字段向后兼容思路）可供未来参考。
- 风险：`model/pricing.go` +7 与本地 tiered 计费叠加——不吸收则无风险。

### eb76b136b feat(channels): improve plugin channel setup and icons

- 功能说明：`web/src` 渠道抽屉的插件渠道配置（Task Plugin base-url helper、渠道类型徽章、combobox 改进），12 文件纯前端。
- 本地对照：本地渠道抽屉是高频定制区（sticky/敏感检查/egress/cooldown/单 key 限流，05-27 报告点名保留），且双前端。
- 分类：**E（不适用；思想可参考）**。
- 建议动作：不吸收；"插件渠道 base-url 派生显示"思想可在本地渠道抽屉（default）按本地形态实现，若迁移插件体系时再做。
- 风险：渠道抽屉是高冲突区，任何上游抽屉 diff 只取行为不取布局（06 §4.4 第 5 条）。

### 73afad588 fix(plugin): account for MiniMax-H3 input media usage（#7171）

- 功能说明：hailuo 插件 H3 分支计入输入媒体用量（首尾帧/参考图/音视频不计费会少扣），`plugins/tasks/hailuo/plugin.js` +77，测试 +81。
- 本地对照：本地 hailuo 为 Go 适配器（adaptor/constants/models.go）；H3 `/v2` 契约在本地是否存在需核查（本地 hailuo 是否已有 H3 模型）。
- 分类：**B（核查后移植）**。
- 建议动作：先查本地 hailuo 适配器有无 H3 /v1 vs /v2 分支；若有，补输入媒体用量；若无，与 `aece11d2f` 合并评估（见下）。
- 风险：低；用量口径需与本地 task 预扣/结算对账一致（01 报告域）。

### aece11d2f feat(plugin): add MiniMax-H3 /v2 video generation to the hailuo task（#7168）

- 功能说明：hailuo 插件按上游模型分支 H3 `/v2/video_generation`（多模态 content 数组、ratio/768P/2K、duration 4-15、帧图≤2/参考 9/3/3 上限、callback/aigc_watermark 透传、CDN 产物无 credential 代理），`/v2/query/...` 信封解析 + /v1 形状回退。
- 本地对照：纯新模型能力，本地 hailuo Go 适配器大概率无 H3 /v2 分支（待核查）；这是"新增能力 vs 重构既有语义"中的前者——价值高、冲突小。
- 分类：**B（手工移植到本地 hailuo Go 适配器）**。
- 建议动作：把 H3 /v2 提交/查询/用量三段语义按本地 Go 形态实现（含请求 bounds 400 拒绝，复用 `MaxTaskDurationSeconds`/饱和换算不变量）；与 `73afad588` 同批（用量口径一次做对）。
- 风险：用量结算（`output_video_duration`/SR 数值，见 `3b4652269` 同类坑）必须走本地 task 结算链实测；egress 代理透传要补（CDN 无 credential 代理分支别绕过 egress）。

### dc4732cfe feat(web): factory task plugins update only with the system

- 功能说明：工厂内置插件的卡片显示"随系统更新"徽标，屏蔽会产生永久 override 的市场安装/升级动作；override 落后提示。
- 本地对照：无插件体系；但"出厂内置 vs 用户覆盖"的治理思想本地有映射（relaykit 兼容层冻结、zh-TW 删除 intentional 清单）。
- 分类：**E（不适用，治理思想记录）**。
- 建议动作：无代码动作；未来插件迁移时直接采用该治理规则。
- 风险：无。

### 3b4652269 feat(ali): support wan3.0 all-in-one video models

- 功能说明：alibaba 插件新增 wan3.0-video / prime（DashScope media/分辨率/时长/计费比；smart duration `-1`→auto_duration 标记→上游 -1→预扣 30s；用量块优先读 `usage.output_video_duration`+数值 SR；分辨率默认键改用 client 模型名；未知 size 拒绝；t2v 图像-only 守卫恢复；i2v/wan3.0 才允图像-only；passthrough 补 ratio/audio）。含 review 深度修复（qiuliw 联合）。
- 本地对照：本地 Task Ali（+516，Wan2.7/双阶段/钳制）无 wan3.0（待核查确认）；且本提交的 review 修复清单（`-1` 宿主前置拒绝、用量字段错位、别名默认分辨率错位）正是移植时要避的坑。
- 分类：**B（手工移植到本地 task/ali Go 适配器，高优先级）**。
- 建议动作：按本地形态实现 wan3.0 分支（含 `-1` 语义、用量优先读 usage 块、bounds 400、饱和换算）；必须与 `a20574136` 同批（它是本提交的后续修正，一次到位）。
- 风险：预扣 30s 与本地 fail-closed/收据链对接；egress 透传补齐；`seconds` 钳制与本地 `:893` 钳制统一。

### a20574136 fix(alibaba): correct Wan model protocols and usage accounting

- 功能说明：`3b4652269` 的后续修正——Wan 模型协议与用量核算纠正（`plugin.js` +412/-128，重写幅度大，测试 +371）。
- 本地对照：同上，本地 Go ali 适配器。
- 分类：**B（与 3b4652269 同批移植）**。
- 建议动作：移植 wan3.0 时以修正后语义为准（勿以 3b4652269 初版为准）；测试用例可翻译为本地 `adaptor_test.go` 风格（本地已有 409 行测试传统）。
- 风险：同 3b4652269；另注意本地 `isWanModel/isOldWanModel` 映射表要新增 wan3.0 家族分支，并走 `UpstreamModelName` 判断（02 §11 既定规则）。

### 9bf328d97 fix: preserve provider fields in Sora video queries

- 功能说明：Sora 插件查询时保留 provider 字段（`plugins/tasks/sora/plugin.js` 3 行 + 宿主 `relay/channel/task/jsplugin/adaptor.go` 查询语义 +32，测试重写 138 行，`docs/plugin-api` 契约同步）。
- 本地对照：本地 sora 为 Go 适配器（adaptor/adaptor_test/constants.go），有 `FetchTask` 查询路径。
- 分类：**B（语义移植，小）**。
- 建议动作：核查本地 sora 查询/轮询是否丢 provider 透传字段，有则补；测试补一条查询字段保留用例。
- 风险：极低。

### 0bee5d441 fix(ali): honor image response format（#5513/#7048）

- 功能说明：`relay/channel/ali/image.go` 5 行——图片响应尊重请求 format；测试 +87。
- 本地对照：本地 Ali 图片协议判断映射（`UpstreamModelName`，02 §11）正是同一文件族；属"上游点状修复叠本地适配"的标准形态。
- 分类：**B（适配后吸收，小）**。
- 建议动作：对照本地 `image.go`/`adaptor.go` 同位置手工合入，确认判断键用映射后模型名；测试并入本地 `adaptor_test.go`。
- 风险：低；勿整文件覆盖（本地差分大）。

### 6e10f9bc9 fix(relay): preserve Kimi K3 dynamic tool loading messages

- 功能说明：`dto.Message` 新增 `Tools`（RawMessage 透传）；tool-loading 消息（nil content + tools）省略 `content` 键（Kimi 拒 tools 与 content 并存）；token 估计计入消息级 tools；系统提示注入跳过此类消息；moonshot 名单加 kimi-k3。
- 本地对照：本地 `dto/` 经 relaykit 反向合并（`relaykit/dto → dto`），`dto.Message` 是本地形态；本地 moonshot 名单待核查 kimi-k3；本地系统提示注入（compatible handler）与 token 估计链均有本地差分。
- 分类：**B（适配后吸收，小而值）**——真实 400 故障修复（`tool_choice=required` 缺 tools）。
- 建议动作：手工移植（Message.Tools 字段、content 省略规则、token 计数、注入跳过、moonshot 名单）；以本地 handler 形态落地，不抄上游 `chat_completions_via_responses.go` 整段。
- 风险：`content: null` 省略规则是 Kimi 特化行为，务必限死在 tool-loading 消息判定内，防扩散到通用 marshal。

### ba2e9287b feat(ollama): passthrough Claude Messages and OpenAI Responses（#7051）

- 功能说明：`relay/channel/ollama/adaptor.go` 77 行——Ollama 渠道透传 Claude Messages 与 OpenAI Responses 协议。
- 本地对照：本地 ollama 有 `adaptor.go/constants.go/dto.go/relay-ollama.go/stream.go`，02 未列专项改写（改写密度低于 ali/claude/gemini）；属新增协议能力。
- 分类：**B（适配后吸收）**。
- 建议动作：对照本地 ollama adaptor 手工合入透传分支；确认 `streamSupportedChannels` 与本地 egress 透传（02 §6：ollama 在出站代理透传名单内）不受影响。
- 风险：低-中；Ollama 上游版本差异大，透传失败需 fail-closed（本地错误 sanitizer/classifier 可承接）。

### cae3676ec feat: glm chanel /v1/responses（#7050）

- 功能说明：`relay/channel/zhipu_4v/adaptor.go` 5 行——GLM 渠道接 `/v1/responses`。
- 本地对照：本地 zhipu_4v 有 adaptor/dto/image/relay 文件；小改动。
- 分类：**B（核查后吸收）**。
- 建议动作：核查本地 zhipu 渠道请求 URL 形态后合入（5 行级）；确认 Responses 计费走本地结算链。
- 风险：低。

### 8f6961c67 feat: vllm thinking_token_budget（#7027）

- 功能说明：`relaykit/dto/openai_request.go` 18 行——vLLM `thinking_token_budget` 字段。
- 本地对照：`relaykit/dto` 属兼容层冻结区；本地 vllm 渠道待核查该字段。
- 分类：**B（经本地 dto 落地，不碰 relaykit 冻结文件）**。
- 建议动作：在本地 `dto/` 对应请求结构加字段（omitempty 指针语义，AGENTS.md Rule 5：显式零值必须保留），转换层按本地注册表透传。
- 风险：Rule 5 陷阱——`0` 预算若用非指针会被 `omitempty` 吞掉，必须指针类型。

### 876903a8e fix: 修正火山方舟渠道获取模型列表的端点路径（#7203）

- 功能说明：`controller/channel_upstream_update.go` 4 行——VolcEngine 取模型列表由 `{base}/v1/models` 改 `{base}/api/v3/models`（火山方舟 OpenAI 兼容根为 /api/v3，无 /v1/models，固定 404）。
- 本地对照：本地 `relay/channel/volcengine/adaptor.go` 已全线 `/api/v3/...`（现场验证），`controller/channel_upstream_update.go` 本地有 Codex/AdvancedCustom 分支（02 §9），合入点明确。
- 分类：**A（立即吸收）**。
- 建议动作：cherry-pick 或手工合入（4 行）；注意 `ChannelSpecialBases` 分支保持不动。
- 风险：几乎为零。

### 5c7cca015 fix(perf): return hourly success-rate series for model health bar

- 功能说明：perf 汇总 API `recent_success_rates`（仅最近 3 非空桶）改为 `recent_success_series`（按小时对齐、有请求才有点的 timestamped 序列），模型卡 24 格状态条按客户端当前小时锚定、无数据留灰。`pkg/perf_metrics` +67，`web/src` 模型卡 +151。
- 本地对照：本地有 `pkg/perf_metrics/`（flush/metrics/types）；属 relay/统计边缘。后端可合；前端在 `web/src`（本地旧树残留区），不可直接合。
- 分类：**B（后端吸收，前端按 default 重做/暂缓）**。
- 建议动作：后端 `metrics.go`/`types.go` 手工合入；前端待 default 定价/模型卡有排期时再做（classic 不同步）。
- 风险：API 字段更名（rates→series）是 breaking——本地若有消费端（default 模型卡/监控页）需同步改，否则保持双字段过渡。

### b7017c251 fix(model): do not treat no-op system task state writes as lock loss（#7135）

- 功能说明：`model/system_task.go` 18 行——无实质变更的状态写不再误判为锁丢失；测试 +31。
- 本地对照：本地有 System Task Runner 同步适配（01 报告）；`model/system_task.go` 本地有链路改写，属同一文件小合。
- 分类：**B（适配后吸收，小）**。
- 建议动作：对照本地 `system_task.go` 锁语义手工合入（CAS/状态机差异点），跑本地 runner 相关测试。
- 风险：低；锁语义文件需逐行对，不覆盖。

---

## 高优先级吸收建议 TOP3

1. **876903a8e 火山方舟模型列表端点（A）**——4 行、零风险、修复固定 404，直接 cherry-pick。
2. **49ec46966 OpenAI 新世代能力表（B）**——`gpt-6-astra` 及后续模型否则固定 400（含 channel-test 误报），用户可见；手工移植到本地 openai adaptor，relaykit dto 只抄语义。
3. **wan3.0（3b4652269 + a20574136）与 MiniMax-H3（aece11d2f + 73afad588）新模型能力（B，同批手工移植到本地 Go 适配器）**——纯新增能力、冲突小，但代表"插件栈新模型不再有 Go 实现"的趋势；移植时把本系列 review 修 founded 的坑（用量字段错位/`-1` 语义/别名分辨率键）一次做对，并补 egress 透传与 task 结算链实测。

**战略待决策（非 TOP3，须先定再动）**：是否迁移 `eb48396d5` JS 插件体系。建议：在 TOP3 落地后，以 ali 为试点做一次迁移成本核算（本地 Wan2.7/egress/退款收据/fail-closed 四项的插件协议缺口），再决定整迁 vs 长期"语义移植"双轨。若长期不迁，需建立规则——上游一切 `plugins/tasks/*.js` 新能力默认走 B（手工移植），一切 `pkg/jsplugin`/`middleware/task_plugin` 重构默认 E。
