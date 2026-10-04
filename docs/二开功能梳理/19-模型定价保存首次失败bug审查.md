# 19. 模型定价保存"首次点击几乎都失败、未实际保存、须多次保存才成功"根因审查

> 审查日期：2026-09-11
> 审查分支：`codex/upstream-sync-20260530-20260530-002022`（工作区干净，只读审查）
> 用户反馈：该 bug 为历史遗留，由早期多次二开修改引入，不是最近收尾批次引入；常见于"保存模型定价"，且"修改任意内容"首次点击几乎都失败。
> 对照上游：`4fc9d1f1f fix(options): rebuild options table primary key and stop pricing writes resetting rows`

---

## 0. 结论速览（TL;DR）

1. **上游 B 部分（`model/model_pricing_config.go` 读路径加固：FOR UPDATE 先读、仅补缺失 key、重复检测记日志）本地未落地，且本地不存在等价函数。** 本地定价写入不经过上游那套 `mutateModelPricingOptions`（`ON CONFLICT DO NOTHING` 批量补默认行）逻辑，而是走 `model.UpdateOption`（`FirstOrCreate` + `Save`），因此**上游那套"插入重复默认行覆盖真实定价"的机制在本代码路径上不存在**；但 B 部分的**并发加固语义（写事务内 FOR UPDATE 读改写、防 60s 定时同步竞态）同样没有等价物**。
2. 上游 A/C 部分（`migrateOptionPrimaryKey` 迁移 + 启动期重复 key 日志）**已落地**：`model/option_primary_key_migration.go`、`model/main.go:568/798` 双入口、`model/option.go:255-266` 启动/同步期重复告警均已吸收，生产库 `one-api.db` 已实测为"有主键、无重复 key"（见 `12-options主键迁移施工程序.md`）。
3. **"首次点击失败、二次点击成功"最可能是前端保存链路问题**，后端 `PUT /api/option/` 的写入-回读-60s 同步链路经本机实测是自洽的（见 §3 实证）。前端存在多处"静默空转"（不报错、不发请求、或提交到旧基线）的路径，首次点击极易命中；二次点击时状态已收敛，因此成功。
4. 60s `SyncOptions → loadOptionsFromDatabase` 与保存写入之间确实存在**非事务化的快照→回写竞态**（模型层 `UpdateOption` 先写库再改内存 map，定时同步可能用旧快照覆盖新内存值），实测窗口约数毫秒/每 60s，单独无法解释"几乎都失败"，属于**次要叠加因子**（在无主键/重复行旧库上会被显著放大）。

---

## 1. 症状与代码级复现路径

### 1.1 前端保存入口（web/default）

**页面容器**：`web/default/src/features/system-settings/billing/index.tsx`（`BillingSettings`）→ `web/default/src/features/system-settings/components/settings-page.tsx` → `getSectionContent` 渲染 `RatioSettingsCard`（`web/default/src/features/system-settings/billing/section-registry.tsx:124`）。

**Model Pricing 表单**：`web/default/src/features/system-settings/models/ratio-settings-card.tsx`
- `modelForm`：`useForm<ModelFormValues>({ resolver: zodResolver(modelSchema), mode: 'onChange' })`（:221-239）
- `saveModelRatios`（:304-345）：对每个变更字段**逐个** `await updateOption.mutateAsync({ key, value })` 串行 PUT；
- **"无变更即空转"检查（:325-334）**：
  ```tsx
  const updates = Object.keys(normalized).filter(
    (key) => normalized[key] !== modelNormalizedDefaults.current[key]
  )
  if (updates.length === 0) { toast.info(t('No model price changes to save')); return }
  ```
- **关键副作用**：`useEffect`（:257-276）在 `modelDefaults` 每次变化时无条件执行 `modelForm.reset({...modelDefaults,...})` 并重置 `modelNormalizedDefaults.current`，且 `normalizeModelDefaults` 每次都返回**新对象**（`initialModelNormalizedDefaults` 引用恒变 → effect 在父级每次重渲染都会触发）。

**视觉编辑器保存链**：`web/default/src/features/system-settings/models/model-ratio-form.tsx:208-215` `handleSave`：
```tsx
const handleSave = useCallback(async () => {
  if (editMode === 'visual') {
    const committed = await visualEditorRef.current?.commitOpenEditor()
    if (committed === false) return          // ← 静默返回，不保存、不报错
  }
  await form.handleSubmit(onSave)()
}, [editMode, form, onSave])
```
- `commitOpenEditor`：`model-ratio-visual-editor.tsx:643-656` → 面板 `commitDraft`（`model-pricing-sheet.tsx:485-502`）：
  ```tsx
  commitDraft: async () => {
    const amounts = formElementRef.current?.querySelectorAll('input[data-pricing-amount]')
    if (amounts && [...amounts].some((input) => !input.reportValidity())) return null // ← 静默失败点①
    const isValid = await form.trigger()
    if (!isValid || !validatePricingValues()) return null                            // ← 静默失败点②
    return buildSubmitData(form.getValues())
  }
  ```
- `persistPricingData(data)`（`model-ratio-visual-editor.tsx:472-604`）把编辑器草稿写回外表单 10 个字段（`onChange`→`form.setValue(...,{shouldDirty,shouldValidate})`），再 `form.handleSubmit(onSave)()` 提交。

**保存 HTTP 封装**：`use-update-option.ts:49-84` → `updateSystemOption`（`api.ts:59`）→ `PUT /api/option/`；`onSuccess` 触发 `invalidateQueries(['system-options'])`（:63）。

### 1.2 后端保存入口

- `controller/option.go:876` `UpdateOption`（POST 绑定 → 类型归一 → `isKnownUpdateOptionKey` :911 → 各 key 专项校验 → `model.UpdateOption` :1440 → `recordManageAudit` :1461 → 200 返回）。
- `model/option.go:283-312` `UpdateOption`：
  ```go
  option := Option{Key: key}
  DB.FirstOrCreate(&option, Option{Key: key})   // SELECT→(不存在时)INSERT
  option.Value = value
  DB.Save(&option)                               // 带主键 → UPDATE ... WHERE key=?
  return updateOptionMap(key, value)             // 更新 OptionMap + 运行时变量
  ```
- `model/option.go:321-355` `UpdateOptionsBulk`（事务版，仅 `service/waffo_pancake.go:407` 调用）。
- 运行时读源：`common.OptionMap`（`InitOptionMap` 启动填充 :31；`updateOptionMap` :418 每次保存后更新；`GetOptions` `controller/option.go:778-851` 从 OptionMap 组装回显，其中 billing 两 key 走合成追加 :831-841）。

### 1.3 定时同步

- `main.go:105` `go model.SyncOptions(common.SyncFrequency)`，`common/init.go:105` `SyncFrequency` 默认 **60s**（可 `SYNC_FREQUENCY` 覆盖）。
- `model/option.go:275-281` `SyncOptions` → 每 60s `loadOptionsFromDatabase()`（:251-273）：`AllOption()` **不带 ORDER BY** 全表读取 → 逐行 `updateOptionMap` 覆盖 OptionMap/运行时（last-wins，重复 key 只记日志）。
- 运行日志实证：`logs/oneapi-20260911040640.log` 每 60s 一条 `syncing options from database`（04:07:40、04:08:40 …）。

---

## 2. 根因链

### 2.1 根因链 A（后端·历史/存量库侧）：options 表无主键 + 重复 key 行 → 保存"看似成功、读回旧值"

与上游 `4fc9d1f1f` 提交说明的机理**症状完全一致**：*"model pricing updates appear to succeed without persisting"*。

- 上游机理：`mutateModelPricingOptions` 用 `ON CONFLICT DO NOTHING` 补默认行，**无主键表上 ON CONFLICT 永不生效** → 每次写入都会新增重复默认行；读路径遍历该 key 全部行、last-wins → 默认行排在真实行后面时覆盖真实定价 → 前端读到的仍是旧值 → "改了存不住（静默资损）"。
- 本地证据：`12-options主键迁移施工程序.md` 预演记录坏库副本状态为 **"无主键 + 1 组重复 key"**（迁移前 52 行去重为 51 key），说明本部署历史确实存在过无主键/重复行状态；`docs/二开功能梳理/07-上游新功能吸收评估-2026-09-10.md:42` 明确定性为"长寿库定价改了存不住=静默资损"。
- **本地差异（关键）**：本地写路径不是 `ON CONFLICT DO NOTHING` 补默认行，而是 `FirstOrCreate`（SELECT 命中即不插）+ `Save`（`UPDATE ... WHERE key=?`，会把该 key **所有**重复行一次性统一为新值），因此**本代码不会新增重复行，且一次保存即可收敛重复行**。即：根因链 A 的"持续产生重复行"机制在本代码上不存在；但**迁移执行前的存量重复行**，在第一次保存前仍可能让 60s 同步的 last-wins 读回旧值（见 2.3）。
- 现状：上游 A/C 迁移已落地且生产库已实测"主键=1、重复=0"，链 A 的**存量根因已被收敛**；但若存在未重启/未跑迁移的其它部署节点（Docker/MySQL/PG 未按 `12-options主键迁移施工程序.md` 执行），链 A 仍在活跃状态。

### 2.2 根因链 B（前端·首击空转/静默失败）：视觉编辑器 commit→submit 手递手存在"首次点击不落库"

这是最符合"**首次点击几乎都失败、须多次保存才成功**"的活跃链。整条链上存在多个**静默空转点**（不报错、不发请求）：

1. **静默失败点①**：`commitDraft` 的 `reportValidity` 检查（`model-pricing-sheet.tsx:490-494`）。`PricingAmountInput`（`pricing-amount-input.tsx:93-106`）把 `invalid` 态通过 `setCustomValidity(error)` 打到输入框上；`invalid = !Number.isFinite(amount) || amount<0 || ...`（:61-66）。编辑器任意 `data-pricing-amount` 输入处于非法/瞬态（如小数点为 `'.'`、0 值在汇率换算下的瞬态 NaN）时 `reportValidity()=false` → `commitDraft` 返回 `null` → `commitOpenEditor` 返回 `false` → `handleSave` **直接 return**，无任何提示。
2. **静默失败点②**：`form.trigger()` / `validatePricingValues()`（`model-pricing-sheet.tsx:496-497`）。`validatePricingValues`（:432-458）在 **per-token 模式且 `promptPrice` 为空、但有已启用 lane 带价**时 `setError('ratio')` 并返回 false —— 例如仅配了 `completionRatio/cacheRatio` 而未配 `modelRatio` 的存量模型，编辑后首次点击即命中；`form.trigger()` 首次验证若命中 zod（如 name 为空）同样 `null` → 静默。
3. **静默失败点③**：外表单"无差异"空转（`ratio-settings-card.tsx:331-334`）。编辑器草稿住在编辑器本地 state，只有 `persistPricingData` 把 10 个字段写回外表单、`form.handleSubmit(onSave)()` 才会带上变更；**一旦 ①② 任一命中，外表单保持基线** → `saveModelRatios` 算出的 `updates` 为空 → `toast.info('No model price changes to save')` → 什么都不保存。
4. **加剧因子**：`ratio-settings-card.tsx:257-276` 的 `useEffect` 在 `modelDefaults` 引用每次变化时无条件 `modelForm.reset(...)`。父级 `SettingsPage` 每次重渲染（含保存后 `invalidateQueries(['system-options'])` 触发 refetch 后 `data?.data` 换引用 → `settings` 重算 → 重新 `getModelDefaults(settings)` 产生**新对象**）都会触发一次 reset；若 reset 落在"用户已输入/已 commit 草稿、尚未提交"的窗口内，会把外表单回滚到服务器旧值 → 提交时自然"无差异"。

> 上述链条中"首次点击空转、二次点击成功"的自洽解释：首次点击时编辑器/表单验证与状态尚未收敛（或外表单被 reset 回基线），提交拿到的是基线值或直接短路；用户无感知地"点了一下没反应"，随后状态稳定，第二次点击拿到正确草稿成功提交。（本环境无浏览器自动化能力，此链为**结构化代码证据**支持，**未经真实浏览器逐帧复现**，标"待确认"。）

### 2.3 根因链 C（后端·60s 定时同步竞态，次要叠加因子）

`loadOptionsFromDatabase` 是**非事务化"DB 快照 → 全量回写 OptionMap/运行时"**：

- 时序窗口：同步线程 `AllOption()` 取到快照 S（旧值）→ 期间用户保存（写库+`updateOptionMap` 新值）→ 同步线程随后用 S 逐行覆盖 OptionMap → **保存后的新值被旧快照回写覆盖，最长持续到下一轮 60s 同步**。
- 影响：前端 `GetOptions` 读 OptionMap → 保存后回显/刷新仍显示旧值，与"保存了但没生效"体感一致。
- 实测（本机，SQLite + 健康主键表）：`GET /api/option/` 在同步期间的响应延迟峰值仅 ~12ms（`loadOptionsFromDatabase` 持写锁约毫秒级），连续 2 轮同步内对同一 key 反复保存+回读**未观察到回退**。窗口约为"数毫秒/每 60s"，**单独不足以解释"几乎都失败"**；但在无主键/重复行存量库（链 A 状态）上，last-wins 语义与多行重复叠加后会被放大。

### 2.4 三库兼容性（写路径语义）

- 本地 options 写路径**全部经 GORM 抽象**（`FirstOrCreate`/`Save`/`UpdateOptionsBulk`），SQLite/MySQL/PostgreSQL 下均无 `ON CONFLICT`/`DUPLICATE KEY`/`INSERT IGNORE` 语义差异 → 三库行为一致，不构成三库分支根因。
- `model/option_primary_key_migration.go:96` `withOptionPrimaryKeyLock` 为每方言实现加锁（MySQL `GET_LOCK` / PG advisory 事务锁 / SQLite 事务锁），`model/option.go:19-22` `Option.Key` 为 `gorm:"primaryKey"`；迁移与去重（`repairOptionPrimaryKey` :132）三库兼容，但 MySQL/PG 路径**未在本机实测**（见 `12-options主键迁移施工程序.md` 注意事项）。

---

## 3. 实证记录（本机复现/验证）

| 项目 | 结果 | 方法 |
|---|---|---|
| 生产/开发库 options 结构 | 有主键、重复 key=0、50-51 行 | `one-api.db` 直查：`PRAGMA table_info` + `GROUP BY key HAVING count(*)>1` |
| 迁移预演（坏库副本） | `rebuilt options table with primary key from 52 rows into 51 keys` | `logs/oneapi-20260911042928.log`（2026-09-11 04:29:28） |
| 后端保存-回读 | PUT1/PUT2 均 success，回读即时反映新值 | 本机构建后端 + 临时库 + curl：`PUT /api/option/ {ModelRatio}` → `GET /api/option/` |
| 60s 同步竞态 | 连续 70s（跨 2 轮同步）反复保存+轮询回读，值无回退；GET 峰值延迟 ~12ms | hammer/计时脚本（见 §2.3） |
| 同步周期实证 | 每 60s 一条 `syncing options from database` | `logs/oneapi-20260911040640.log` |
| 上游 B 部分文件 | 本地无 `model/model_pricing_config.go`，无 `mutateModelPricingOptions/readModelPricingMaps` 等价物 | 全仓 grep + `git diff upstream/main..HEAD` |
| `isKnownUpdateOptionKey` 对 billing key | `billing_setting.billing_mode/billing_expr` 经 `config.GlobalConfig.ExportAllConfigs` 注册于 OptionMap，可正常保存 | `setting/billing_setting/tiered_billing.go:32`、`setting/config/config.go:286` |

---

## 4. 上游对照（B 部分本地落地与否）

**B 部分未落地，且无等价函数。** 逐项对照：

| 上游 B 部分加固项 | 上游实现位置 | 本地状态 |
|---|---|---|
| 写事务内先 `FOR UPDATE` 读定价行 | `model/model_pricing_config.go` `mutateModelPricingOptions`（`readModelPricingMaps(lockForUpdate(tx))`） | ❌ 不存在；本地写路径 `model/option.go:283-312` 无事务、无 `FOR UPDATE`，`FirstOrCreate`（SELECT）与 `Save`（UPDATE）分离执行 |
| 仅补缺失 key（不再全量重置默认行） | 同上（`if existing[key] { continue }`） | ⚠️ 部分覆盖：本地无"补默认行"逻辑（用 `FirstOrCreate` 仅缺则建），无重置行为；但"仅补缺失"本身也不存在 |
| 发现重复 key 记日志 | 同上（`common.SysError(...)`） | ✅ 有等价实现但**只在读路径**：`model/option.go:255-266`（`loadOptionsFromDatabase` 启动/同步期重复 key 告警）；写路径事务内无此检测 |
| 事务原子性（默认行+用户值同一事务） | 同上（`DB.Transaction`） | ❌ 本地 `UpdateOption` 单 key 无事务（`UpdateOptionsBulk` 有，仅 waffo 用） |

**结论**：本地对 `4fc9d1f1f` 的吸收 = A（`model/main.go` 迁移入口）+ C（`option_primary_key_migration.go` + `loadOptionsFromDatabase` 重复日志），**B 读路径并发加固整体缺位**。因本地定价写路径不触发上游的"默认行重置"机制，缺 B 不直接复现上游重复行问题；但 B 的"事务内 FOR UPDATE 读改写 + 重复检测"恰是防御 2.3 竞态/存量重复行的关键加固，缺失意味着本地对旧库/并发场景无兜底。

---

## 5. 影响面

- **功能面**：模型定价（ModelRatio/ModelPrice/各 Ratio map/billing_expr）保存体感失败，需多次点击；运维反复"保存了但没生效"→ 可能重复操作导致部分 key 已落库、部分未落库的**半保存状态**（`saveModelRatios` 串行逐个 PUT，中途失败即中断）。
- **数据面**：DB 最终一致（保存本身写库成功）；风险主要是"运行时 OptionMap/回显与 DB 短暂不一致（≤60s）"与"前端未发请求导致确实没保存"两类，前者非持久损、后者是功能失败。
- **部署面**：未执行 `12-options主键迁移施工程序.md` 的节点（含 MySQL/PG）仍处链 A 风险；多节点场景下每节点 60s 各自同步，竞态叠加。
- **验证缺口**：本审查无真实浏览器/MySQL/PG 证据，前端链 B 与 MySQL/PG 迁移路径为"待确认"级别。

---

## 6. 修复建议（落点 + 三库兼容 + 回归测试）

### 6.1 后端（优先级高）

1. **`UpdateOption` 加事务 + FOR UPDATE 读改写**（`model/option.go:283-312`）：
   - 仿上游 B 部分：`DB.Transaction(func(tx){ tx.Clauses(clause.Locking{Strength:"UPDATE"}).First(...) ; ... Save })`，写库+运行时更新原子化，消除 2.3 快照窗口与并发 FirstOrCreate 双插风险（三库通用 GORM 抽象，无方言 SQL）。
2. **`loadOptionsFromDatabase`（:251-273）加 ORDER BY 确定性**：
   - `AllOption()` 改为 `ORDER BY`（SQLite 用 rowid，三库需用 GORM 通用列，可用 `Key` 排序）；重复 key 时 last-wins 确定性收敛，避免无主键旧库的随机覆盖。注意 `model/option.go:24-29` `AllOption` 被多处复用，改动需评估。
3. **存量重复行兜底**：确认所有部署节点已执行迁移；对未迁移节点，在 `loadOptionsFromDatabase` 重复告警处追加"建议执行主键迁移"提示（当前已有 `model/option.go:263` SysError，可加操作指引）。
4. **三库验证**：补 MySQL/PG 实测（`12-options主键迁移施工程序.md` 第 1 步备库先验）；`UpdateOptionsBulk` 事务已具备，可作为多 key 保存的后端统一入口供前端"一次提交全部字段"使用，减少串行 PUT 的半保存窗口。

### 6.2 前端（优先级高）

5. **消除"静默空转"**（`model-ratio-form.tsx:208-215` / `model-pricing-sheet.tsx:485-502`）：
   - `commitOpenEditor`/`commitDraft` 返回 `null`/`false` 时改为返回具体原因并 `toast.error` 提示，不再静默 return；
   - `validatePricingValues`/`form.trigger()` 失败时在 UI 上可见地标记错误字段。
6. **修正 `ratio-settings-card.tsx:257-276` 的 reset 逻辑**：`useEffect` 仅应在"首载数据到达/内容真正变化"时 reset（仿 `use-settings-form.ts` 的序列化内容比对），禁止父级每次重渲染都 `modelForm.reset`，避免回滚用户输入。
7. **保存链去重**：`saveModelRatios`（:304-345）改为"先收集全部变更 key，单次提交"（或后端 `UpdateOptionsBulk`），避免串行 PUT 中途失败导致半保存。
8. **首击路径回归保护**：为 `commitDraft` 增加"编辑器草稿 vs 外表单已提交值"校验，确认 `persistPricingData` 生效后再提交（当前 commit→submit 是纯时序依赖）。

### 6.3 回归测试建议（遵循 Rule 9）

- 后端：`model/option.go` 增加 `UpdateOption` 并发+事务用例（两个 goroutine 同 key FirstOrCreate+Save，断言不产生重复行、值为 last-wins）；`loadOptionsFromDatabase` 带重复 key 行的确定性 last-wins 用例（注入含重复 key 的 fixture 表，断言收敛）；沿用 `testify/require` + `assert`，放 `model/option_durable_test.go`（已有）扩展。
- 前端：`ratio-settings-card` reset 逻辑单测（模拟父级重渲染，断言不重置用户输入）；`model-pricing-sheet` commitDraft 各静默失败分支返回值的单测（`web/default/src/features/system-settings/models/` 下已有 `__tests__`）。
- 三库：迁移 SQL 生成断言（现有 `model/option_primary_key_migration_test.go` 基础上补 MySQL/PG 方言分支）。

---

## 7. 限制与未决点

- 前端链 B（首次点击空转）为**结构化代码证据**，本环境无浏览器自动化，未逐帧复现；触发频度（"几乎都失败"）的精确占比待真实环境复验。
- 生产实际部署库（若为 Docker/MySQL/PG，非本仓 `one-api.db`）的 options 主键/重复行状态未知，需按 `12-options主键迁移施工程序.md` 巡检。
- 60s 同步竞态窗口（2.3）在本机健康库上实测未触发回退；其实际影响在无主键/重复行旧库上会放大，需部署侧确认迁移状态。
