# options 表主键迁移 —— 生产施工程序（P0-2）

> 依据：model/option_primary_key_migration.go（LOCAL-ADAPT: upstream 4fc9d1f1f）
> 预演日期：2026-09-11（备库 + 坏库副本双验证）
> 本周发版窗口执行。

## 背景

长寿部署的 options 表可能沿袭旧"无主键"结构，`mutateModelPricingOptions` 的
`ON CONFLICT DO NOTHING` 会插入重复默认行，读取时覆盖真实定价 → **定价"改了存不住"**
（静默资损）。新代码在启动时自动执行 `migrateOptionPrimaryKey`（幂等、非阻塞、失败记日志）。

## 预演结论（2026-09-11，已实测）

| 场景 | 结果 |
|---|---|
| 产线库 one-api.db（新结构） | 主键列=1、重复 key=0（启动即幂等空跑，无风险） |
| 坏库副本（无主键 + 1 组重复 key） | 启动触发迁移：`rebuilt options table with primary key from 52 rows into 51 keys; previous rows kept in options_legacy_1789072168959627600`；修复后主键列=1、重复=0、51 行，legacy 表 52 行完整 |

结论：迁移逻辑在三库路径（SQLite 已实测）下正确，重复 key 按 last-wins 收敛，旧数据不丢。

## 生产施工程序（发版窗口执行）

1. **备库先验**（发版前 1 天）：
   - 对产线库做文件级备份（SQLite 拷贝或 mysqldump/pg_dump）
   - 在备份副本上按本手册"预演"步骤跑一遍（启动新版二进制指向副本），确认日志出现
     `rebuilt options table`（仅在老结构时）或静默跳过（新结构）
2. **单点执行**：发版启动时由 master 节点触发（`migrateDB` 的 master-only 门控），
   多节点部署时确认只有 master 执行迁移，其余节点等 master 完成后再起
3. **验证唯一性**（迁移后）：
   - SQLite：`SELECT count(*) FROM (SELECT key FROM options GROUP BY key HAVING count(*)>1)` 应 = 0
   - 确认 options 表有主键：`PRAGMA table_info('options')`（SQLite）/ `SHOW KEYS FROM options WHERE Key_name='PRIMARY'`（MySQL）/ `\d options`（PG）
   - 抽查关键定价 key 存在且值正确：`SELECT key, value FROM options WHERE key LIKE '%pricing%' OR key LIKE '%ratio%'`
4. **legacy 表保留**：`options_legacy_<ts>` 至少保留一个发布周期（供回滚比对），
   确认新表主键与行数无误后由运营手工 `DROP TABLE options_legacy_<ts>`
5. **回滚预案**：若迁移后定价异常，可用 legacy 表数据人工比对恢复（不自动回滚，
   迁移为非阻塞幂等，重启不重复执行）

## 注意事项

- MySQL >= 5.7.8（GET_LOCK + RENAME TABLE 原子 swap）、PostgreSQL >= 9.6（advisory 事务锁）
  路径已实现但**未经本机实测**（本机主力 SQLite），发版前如有 MySQL/PG 部署请按第 1 步备库先验
- 迁移失败不阻塞启动（SysError 记日志），但会遗留重复 key → 发版后巡检日志中的
  `failed to migrate options primary key` 字样
