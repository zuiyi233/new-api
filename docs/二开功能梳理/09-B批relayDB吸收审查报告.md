# 09-B批 relay/模型能力/协议透传/数据库 吸收审查报告

- 分支：`codex/upstream-absorb-20260910`
- 上游基线：`upstream/main = bdef11750`
- 审查方式：只读审查，未修改任何源码；`git show <sha>` 逐提交对照；独立重跑 build / vet / test / gofmt。
- 范围：`git status --short` 中除 `docs/二开功能梳理/` 外的 30 修改 + 6 新增。

## 1. 验证结果

| 项目 | 结果 |
|---|---|
| `go build ./...` | 通过（exit 0） |
| `go vet ./relay/... ./model/ ./dto/ ./pkg/perf_metrics/ ./controller/` | 通过（exit 0） |
| `go test ./relay/... ./model/ ./dto/ ./pkg/perf_metrics/` | 通过（exit 0，全包 ok / 无测试文件，无失败） |
| 重点包 `-count=1` 强制实测（dto、model、openai、task/ali、task/hailuo、ollama、task/sora） | 全部通过 |
| `pkg/perf_metrics` | 本地与上游一致：无测试文件（缺口，非本批引入） |
| gofmt | 2 个文件仅结构体对齐偏差（见 L1、L2），纯格式问题 |

## 2. 逐提交审查结果

### 2.1 模型能力

**49ec46966（gpt-6 能力表）—— 1 中**
- 能力表本体（`dto/openai_request.go:316,332,373`）、`IsOpenAIGPT5Model` 收紧、快照日期解析、采样例外（仅 gpt-5.1/5.2/5.4 且 effort 为空/none）、`buildTestRequest` 双分支（`controller/channel-test.go`）均与上游一致，测试覆盖充分。通过。
- **M1（中）`relay/channel/openai/adaptor.go:331,350,357`**：能力表在推理力度后缀剥离之前计算，且使用剥离前的 `info.ReasoningEffort`。上游将能力表放在后缀解析/`SetReasoningEffort`之后。后果：带力度后缀的日期快照（如 `gpt-6-astra-2026-09-03-<suffix>` 若存在此类命名）快照匹配失败，被当未知模型放行 temperature/top_p/logprobs，且 developer 角色判定同样用错；gpt-5.1/5.2/5.4 的采样例外读到的是旧 effort。修复方向：把后缀解析 + `SetReasoningEffort` 前移到能力表计算之前（与上游顺序对齐），或剥离后重算一次。

**3b4652269 + a20574136（wan3.0）—— 通过**
- `relay/channel/task/ali/adaptor.go` 全部分支走映射后的 `UpstreamModelName`（`aliUpstreamModel`，`:856`）；resolution/ratio 协议、未知 size 拒绝、-1 智能时长透传 + 预扣 30s（`:1030-1035`，以 `MaxTaskDurationSeconds=3600` 钳制）、`validateAliDuration` 入口/元数据双阶段校验（`:872,977,984`）、`ProcessAliOtherRatios` 计费比 1/2/4、无裸 `int()` 换算。egress（`DoTaskApiRequest` + `FetchTask` proxy）未动。通过。

**aece11d2f + 73afad588（MiniMax-H3 /v2）—— 1 高 1 中**
- 提交/查询/用量三段、duration 4–15、768P/2K、ratio 白名单、CDN 无 credential 分支（`adaptor.go:493-507`）、egress 透传（`FetchTask` 经 `GetHttpClientWithProxy(proxy)`）语义正确。
- **H1（高）`relay/channel/task/hailuo/adaptor.go:153-167`**：H3 查询走 `/v2/query/video_generation/{task_id}` 的前提是 body 含 `upstream_model`/`model` = MiniMax-H3，但两个真实调用方 `service/task_polling.go:519-522` 与 `relay/relay_task.go:554-557` 的 body 只有 `task_id` + `action`，从不传模型键。上游 aece11d2f 明确把持久化任务模型属性注入查询上下文并以 origin 回退，本地未移植该集成。后果：生产轮询 H3 任务永远命中旧 `/v1` 查询地址，H3 任务无法完成；`h3ArtifactURL` 期望的 `{"task": {...}}` 信封也永远写不进 `task.Data`，CDN 分支同步死亡（单元测试因直传 model 键而全绿，属假阳性）。修复方向：在两处 `FetchTask` 调用点把持久化任务的模型（`Properties`/`UpstreamModelName`，回退 origin）写入 body，或在 hailuo `FetchTask` 内按 task_id 回查；补一个“调用方同款 body（无模型键）→ 仍路由 v2”的回归测试。
- **M2（中）`relay/channel/task/hailuo/adaptor.go:388-399`**：帧图上限检查发生在 `LastFrameImage` 追加之前，`FirstFrameImage` + 2 张 `Images` 已满 2 张时仍可再追加 `LastFrameImage` 变成 3 张且出现双 `last_frame`。修复方向：把 `LastFrameImage` 并入 `frames` 后再统一截断/拒绝。
- L3（低）：`task_id` 拼 path 未转义（上游测试含 `task%2F1`），建议 `PathEscape`；`:75` H3 也先构建 v1 body 再丢弃（浪费一次元数据解析，建议 H3 直接短路）；`:327` `h3TrimmedURL` 无人调用，建议删除。

**0bee5d441（ali image format）—— 通过**
- `relay/channel/ali/image.go` 改从 `info.Request.(*dto.ImageRequest).ResponseFormat` 取格式，与上游一致；全仓仅 minimax 设置过 `response_format` context 键，ali 旧读法实际恒为空，新读法更正确。通过。

**6e10f9bc9（Kimi K3 tools）—— 通过**
- `Message.Tools`（`dto/openai_request.go:461`，RawMessage 透传）、`IsToolLoadingMessage`（`:469`，`len(Tools)>0 && Content==nil`）、`MarshalJSON` 仅工具装载消息省 content 键、token 计数、system-prompt 跳过（`relay/chat_completions_via_responses.go` + `relay/compatible_handler.go` 复用 `applySystemPromptIfNeeded`）、`kimi-k3` 名单，与上游提交体逐点一致。通过。

**9bf328d97（sora provider）—— 通过（范围说明）**
- 上游改的是 `relay/channel/task/jsplugin/`（本地无此目录，无 jsplugin 框架），本地改为在既有 sora 适配器上加回归测试（`sjson.SetBytes(data,"id",task.TaskID)` 保留 provider 扩展字段）。适配方式合理，无遗漏。

**b7017c251（system_task no-op 锁）—— 通过**
- `model/system_task.go:327-346` 与上游一致：先判 `RowsAffected>0`，0 时用同一 `now` 复查租约，避免 MySQL“changed-rows”语义误报失锁。表名硬编码 `system_task_locks/system_tasks` 与 GORM 默认复数蛇形一致（本文件无 `TableName`）。测试仅覆盖 SQLite（语义上本来就过），MySQL 路径靠代码推理，属可接受缺口。

### 2.2 协议透传

**ba2e9287b（ollama Claude/Responses）—— 通过**
- 与上游同文件同规模改动：Claude 原生委托 `claude.Adaptor`（URL/头/`anthropic-version` 默认/响应），Responses 委托 `openai.Adaptor`，`GetRequestURL` 按 `RelayFormat`/`RelayMode` 分流。`streamSupportedChannels` 已含 Ollama（`relay/common/relay_info.go:367`），无需加名单。行为变更（Claude 不再经 OpenAI 中转、不再强制 `StreamOptions.IncludeUsage`；completions 改按 `RelayMode` 而非 URL 子串路由）与上游一致。egress 未动。通过。

**cae3676ec（glm /v1/responses）—— 通过**
- 仅 `relay/channel/zhipu_4v/adaptor.go` 5 行：Responses URL 分支 + 透传 `ConvertOpenAIResponsesRequest`。`DoResponse` 本就委托 openai，计费结算链完整。通过。

**8f6961c67（vllm thinking_token_budget）—— L4（低）**
- 上游在 `relaykit/dto/openai_request.go` 加的是 `json.RawMessage` 透传；本地按冻结要求落在 `dto/openai_request.go:112`，但类型改为 `*int`。Rule 5（指针 + omitempty，0 值保留）满足；差异仅在于非整数 payload 上游能透传、本地会 unmarshal 失败，且本地无任何消费/单测覆盖该字段。修复方向：改为 `json.RawMessage` 与上游对齐，或保留 `*int` 并补 0 值往返测试 + 注释说明偏离。

**92bc7ff73（suno alias-safe）—— 通过（范围说明）**
- 上游主体是插件框架的 alias 解码/回显 + 空头；本地无插件框架、无 suno 模型分支（`relay/channel/task/suno/adaptor.go` 无模型键处理，批量轮询走 `UpdateSunoTasks`），仅移植“非空才透传 Content-Type/Accept”部分。范围正确，无遗漏。

**5c7cca015（perf hourly series）—— 通过（范围说明）**
- `pkg/perf_metrics/metrics.go:256` + `types.go` 与上游一致，且保留旧 `RecentSuccessRates` 做双字段过渡，兼容。上游同批的前端 badge/TS 类型/单测不在 B 批范围内（`web/` 零改动），前端健康条仍只读旧 3 桶字段，特此说明。

### 2.3 数据库

**66031a09d + 6eb6f35ed + 74158715c（PG/JSON/驱动）—— L5（低）**
- `model/main.go:184-187` PG 走 `postgresMigrationDialector` + `newGormConfig(false)`；ClickHouse 分支（`:165-174`）独立、自带 `PrepareStmt:false`，未被 wrapper 污染；四处 JSON `Value()` 改 string（`model/channel.go`、`model/task.go`×2、`model/prefill_group.go`）+ `jsonScanBytes`（`model/main.go:33`，`Properties`/`TaskPrivateData` 回读兼容 string/[]byte；`ChannelInfo.Scan`/`JSONValue.Scan` 本就双兼容）；驱动版本与上游基线一致（sqlite v1.11.0、gorm v1.25.12、mysql v1.5.7、pg v1.5.9）。通过。
- **L5（低）`go.mod`**：版本升级本身正确且无 casbin 行，但 `go mod tidy` 把 eventstream/go-sqlite/mysql/pgx 等 indirect 改为 direct 并删掉一批 indirect 条目，与上游基线存在分类噪音（内容等价但 diff 膨胀；eventstream 本地 v1.7.5 vs 上游 v1.7.8 属“未跟到最新”而非回退）。修复方向：清理到最小 diff（仅保留 sqlite/gorm/mysql/pg/clickhouse 相关行）。
- **L6（低）上游测试未跟全**：66031a09d 的 `gorm_logger_test.go` 新增 08P01/42P05 断言本地缺失（本地该文件仅 sanitize 旧用例）；9a8674425 的 `user_session_migration_test.go` 索引类 mutation 扩展（`CREATE INDEX/CREATE UNIQUE INDEX/DROP INDEX`）与 `AGENTS.md` 2 行说明未吸收。修复方向：补齐三处。

**9a8674425（migration_dialector）—— 通过**
- `model/migration_dialector.go:19,56` 两个 wrapper 仅归一 decimal 默认与 bpchar→char（保留长度/真实变更仍迁移），注释明确 ClickHouse 不经过；`migrateOptionPrimaryKey`（主库 `model/main.go:560`）与 `MigrateAuditLogs`（日志库 `:806`）分属不同 DB 句柄，无冲突。通过。

## 3. 本地语义红区核查表

| 红区 | 结论 |
|---|---|
| 渠道编号（NewAPI=59/Sub2API=60，TaskPlugin=61 vs Dummy=61）|`constant/channel.go` 零改动（diff 无此文件）。通过（注：`model/channel.go` 的改动是渠道信息 JSON 列，与编号无关） |
| relaykit 冻结 | `relaykit/` 零改动；vllm 字段正确落在合并后的 `dto/openai_request.go`。通过 |
| 计费饱和换算 | wan3.0 全链路钳制、无裸 `int()`；H3 请求期 bounds 拒绝非法时长；hailuo 无 EstimateBilling（沿用扁平计费，与上游插件“usage facts + tiered expression”对齐，本地 tiered 侧按既有模型价走）。通过 |
| Rule 5 | `ThinkingTokenBudget *int + omitempty`；`Message.Tools` 为 RawMessage 透传。 Technique 通过（类型偏离见 L4） |
| 三库兼容 | Valuer→string + `jsonScanBytes`；migration 不绕 ClickHouse。`postgresMigrationDialector` 断言 `postgres.Migrator`、`mysqlMigrationDialector` 断言 `mysql.Migrator`，驱动升级后编译通过即类型成立。通过 |
| egress 透传 | hailuo/ali/sora/suno 的 `DoRequest`/`FetchTask` proxy 链均未动。通过 |
| Task Ali 双阶段 | 映射后模型判定 + 转换后重校验 + 时长钳制俱全（抽查，未逐行比对本地 +516 行全文，见限制）。通过 |
| Rule 1 / go.mod | 新增代码走 `common.Marshal/Unmarshal`；`dto`/`model` 中 `encoding/json` 引用为 `RawMessage` 类型或既有 helper，非本批新增直调；go.mod 无 casbin。基本通过（分类噪音见 L5） |

## 4. 测试结果

- `go build ./...`、`go vet`（relay/model/dto/perf_metrics/controller）均 exit 0。
- `go test ./relay/... ./model/ ./dto/ ./pkg/perf_metrics/` exit 0，无失败；重点包 `-count=1` 复测全绿。
- 本批新增/扩展测试 6 个文件均有效；H3 的 FetchTask 路由测试因直传模型键而无法暴露 H1（见上）。
- 未验证项：真实 PG/MySQL/ClickHouse 联调、H3 真实上游端到端、Task Ali 本地 +516 行权威语义逐行比对（仅抽查关键分支）。

## 5. 结论：需修复后提交

- 问题总数 8：高 1（H1）、中 2（M1、M2）、低 5（L1 gofmt 对齐×2 文件、L3 H3 path 转义/死码、L4 vllm 类型偏离、L5 go.mod 分类噪音、L6 上游测试未跟全；L1/L3 计为 2 个低）。
- 是否可提交：否。H1 阻塞——H3 在生产轮询路径不可达，合并后 MiniMax-H3 任务实质不可用，须先修复并补回归测试；M1/M2 建议同批修复；低项可后续清理。
