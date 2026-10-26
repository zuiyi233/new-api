# 23 - 上游 rc.46/rc.47 吸收与 vllm-sr 决策渠道 审查报告

日期：2026-10-26。分支：`rebuild/20261004-rc41`。任务：`.trellis/tasks/10-26-upstream-rc47-absorption-vllmsr/`。

## 1. 范围

| 提交 | 内容 | 独立审查 |
|---|---|---|
| `4845f421d` | feat(吸收): rc.45→rc.46 批A（CVE Go 1.26.10/relaykit/limiter/kling/阿里向量化，9 移植+5 已覆盖） | ✅ 结论「可提交」，0 高危 |
| `754579060` | feat(吸收): rc.45→rc.47 批C 前端语义移植（web/default 18 文件 + 6 语言 i18n） | ✅ 结论「可提交」，0 高危 |
| `418090029` | feat(吸收): 批B task 域 + rc.47 后端（16 吸收+1 跳过+S1 dashboard 后端，108 文件） | ✅ 结论「可提交」，0 高危 |
| `6d4cfd907` | fix(吸收): 批B 审查修复 M1——图片加量补扣强制余额检查（补齐 55e2ae54d hunk） | 审查建议项，主控移植 |
| `df1c0d41e` | fix(吸收): 补提交批B遗漏的新文件 middleware/logger_test.go（30748c655 回归测试） | 批B 审查已覆盖内容，仅补入库 |
| `305f8683a` | feat(渠道): vllm-sr 决策渠道 adaptor（骨架吸收自上游 PR #7785/#7809，17 文件 +606） | ✅ 结论「可提交」，0 高 0 中阻塞 |
| `2d0165085` | fix(计费): 补回重建分支遗漏的 durable 计费表 AutoMigrate（fresh-install 阻塞） | 冒烟暴露的存量 bug，证据链见 §4 |
| `a1d701e37` | fix(渠道): vllm-sr 响应体补 usage 映射（v1m 模板漏设） | 冒烟暴露，测试补齐 |

上游范围：rc.45→rc.47 共 42 提交。移植 35 项（含 S1），已提前覆盖 4 项（25372e30b/55bb6b903/058c8231b/32e587406），按政策跳过 9 项（上游 `web/` 目录改动：vitest/axios/i18next/react-i18next/input-otp/react-resizable-panels/Bun 升级/locale 键排序，及 7fb6e57a5 纯 web/ 语义）。

## 2. 审查发现与处置

### 批A（rc.45→rc.46 非 task 域）

| 级别 | 发现 | 处置 |
|---|---|---|
| 中 | `.graphflow-cache/`、`graphflow-out/` 未被 gitignore，`git add -A` 会误提交缓存 | 已修（.gitignore 补两条，随批A提交） |
| 中 | batch-a-notes 台账三处失实（计数/漏 4d36f2c52 行/Dockerfile LOCAL-ADAPT 描述） | 已修 |
| 低 | Dockerfile 不带 digest（本地既有供应链约定） | 接受 |
| 低 | 已覆盖项与上游仅余本地日志/错误风格差异 | 接受（既有 LOCAL-ADAPT） |

### 批B（task 域 + rc.47 后端）

| 级别 | 发现 | 处置 |
|---|---|---|
| 中 | **M1**：上游 55e2ae54d 在 reserve() 强制 `requireAvailableQuota \|= imageRequest \|\| ImageRequestCount>0`，本地因 reserve() 结构分叉遗漏该 hunk → trusted 会话图片加量补扣绕过余额检查（批前既有行为） | **已修**（`6d4cfd907`，LOCAL-ADAPT 手工移植；service 包全绿） |
| 中 | **M2**：ReserveBeforeSubmit 非 APIError 一律映射 403 InsufficientUserQuota（DB/冲突类错误误报额度不足） | 登记跟进（与上游逐字一致；本地 P1-A 先例建议改 errors.Is 分流，非本批阻塞） |
| 低 | **M3**：NormalizeCacheCreationSplit 当 5m+1h>total 不回缩（畸形上游拆分理论超报） | 接受（上游同款，Anthropic 拆分自洽） |
| 低 | **M4**：ratio_sync expressionPriority 判定面变宽（上游 eb169e74d 意图，有测试） | 接受（与上游一致） |
| 低 | **M5**：quota_data 两新列仅 SQLite 实证，MySQL/PG 矩阵未实跑（同批A gating，无 DSN） | 记录缺口；发布前置：31-verify 真库 AutoMigrate 升级验证 |
| 低 | **M6**：reserve 时 token 回滚失败仅 SysLog（双故障极小概率失联扣减） | 登记跟进（批前既有） |
| 低 | **M7**：model/log.go cache token 类型断言脆弱（当前两处 SetPublic 均 int） | 接受（记录） |

关键核验：55e2ae54d 守卫与本地 P1-A fail-closed 契约自洽（生产路径 `*BillingSession` 必带 funding，仅测试占位走回退分支）；e9d4d6353 billingexpr cc12h=2× 短写价全分支验算 + 9 场景测试；94cc3ff09 余量归 5m、未定价并入上下文；S1 聚合 4 处 Select 全补 sum、无 5m/1h 双计。

### 批C（前端语义）

| 级别 | 发现 | 处置 |
|---|---|---|
| 中 | model-mutate-drawer 的 `!open` 分支未清 promptPrice/completionPrice 等状态（仅展示性，提交被必填校验拦下） | 登记跟进 |
| 中 | 上游 33c61a242 自带 3 套抽屉回归测试未移植（vitest 无 jsdom 环境，组件测试当前无法运行） | 登记跟进（先修 jsdom 环境再补） |
| 低 | details-dialog.tsx 两处 prettier 噪音、wrap-anywhere 无 CSS、notes 计数小误 | 接受 |

### vllm-sr adaptor

| 级别 | 发现 | 处置 |
|---|---|---|
| 中 | **M1**：新增 DTO 字段（questions/images/videos）会随普通 OpenAI 渠道整包透传上游；OpenAI 官方对未知顶层参数可能 400 | 接受（仅客户端主动携带时发生、失败显式、无隐私泄露；与 pass-through 语义一致；如需隔离另立改动） |
| 中 | **M2**：usage 畸形/缺失时静默按零结算（预扣全退、请求免费） | **已修**（`305f8683a` 内：先解析 usage 再写客户端响应，畸形即显式报错）+ 冒烟复验 |
| 低 | L1 state 拼接空内容无防护；L2 answers 再序列化按键排序（设计只要求 questions 保序）；L3 GetModelList/Name 仅间接覆盖；L4 上游 #7785 若将来以 64 号位合入 v1m 与本 fork 槽位冲突；L5 显式 endpoint_type 测试路径无 questions（非 vllm-sr 用例） | 记录（L4 入吸收台账） |

重点确认：Dummy 64→65 无持久化风险（HEAD 无 type=64 正规创建路径）；400+SkipRetry 链路（newConvertRequestFailedError 深层传递保留 status/errorCode/skipRetry）；DeepCopy 对 RawMessage 有 bytes.Clone converter；chat→responses 豁免仅作用于 ChannelTypeVLLMSR（6 case 回归）；注册链 4 处 + init() 两段遍历启动实证无 panic。

## 3. 冒烟证据（本地全新 SQLite + 真实上游 decision.vllm-sr.ai）

最终运行 **8/8 PASS**（服务器同库二启，兼证 AutoMigrate 幂等）：

```
PASS create channel type64 | id=2 type=64
PASS channel test | {"success":true,"time":1.624}
PASS chat with questions -> 200 | http=200 0.7s
PASS answers JSON (choice+score) | {"severity":{...legend:{"0":"none",...},"score":0.00679...},"verdict":{"choice":"positive",...}}
PASS usage input>0 / output==0 | prompt=169 completion=0
PASS chat without questions -> 400 | body={"error":{"message":"vllm-sr is a decision channel: the chat completions request body must include a \"questions\" object ..."}}
PASS usage log billed by input | log prompt=169 completion=0 quota=169 (resp usage=169)
```

## 4. 冒烟暴露的存量 bug（fresh-install 阻塞）

重建分支（2026-10-04 起）`migrateDB` 的 AutoMigrate 列表遗漏四张 LOCAL-ONLY durable 表：`RelayBillingSettlement`、`RelayBillingReservationExtension`、`WalletRefundRecord`、`WalletQuotaAdjustmentReceipt`。旧分支 `735c1dd6c model/main.go:599/600/625/626` 在列，重建时丢失；生产库沿用旧基线已建表故未暴露。全新库首装首次预扣即 `no such table: relay_billing_settlements`。

修复 `2d0165085`：恢复旧分支迁移行为（存量库 AutoMigrate 幂等）。**发布提示**：生产四节点表已存在，本次发版无迁移风险；今后任何全新部署依赖此修复。

## 5. 验证矩阵

| 项 | 结果 |
|---|---|
| `go test ./...`（全量） | 仅 `relay/channel/advancedcustom TestAdaptorMasksDialedHostsInDialFailure` 既有基线失败（端口环境依赖，批前固定失败），其余全过 |
| `cd relaykit && GOWORK=off go build ./... && go test ./...` | 全过（含 783735607/e9d4d6353 的 relaykit 改动） |
| `gofmt -l` 触达文件 / `go vet` 触达包 | 干净 |
| `web/default npx tsc -b` | exit 0 |
| `web/default prettier --check`（批C 18 文件） | 全过 |
| `web/default vitest run` | 20 failed / 22 passed，与既定基线完全一致（无新增失败）；`bun test` channels 49/49 |
| 启动实证 | 全新库 + 同库二启均无 panic/迁移错误 |

## 6. 遗留与跟进

1. **M2/M6（批B）**：ReserveBeforeSubmit 错误码分流、reserve token 回滚 receipt 化——下次计费域改动收口。
2. **批C 两个中项**：model 抽屉价格域残留状态；抽屉回归测试待 jsdom 环境。
3. **DB 矩阵**：quota_data 新列（批B S1）需在 MySQL/PG 实库补 AutoMigrate 升级验证（31-verify 发布验证覆盖）。
4. **上游槽位冲突**：#7785 (v1m) 若以 64 号位合入上游，与本 fork `ChannelTypeVLLMSR=64` 冲突；吸收时需重编号（Dummy 顺延惯例已建立）。
5. **PR #7797（OpenAI Decisions 原生路由）**：评估结论 defer——协议形态与 vllm-sr 不同源、不可复用，登记为上游吸收候选。
6. **未部署生产**（本任务边界）：五节点发布另行执行；发版时注意 §4 发布提示。
