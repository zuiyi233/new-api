package model

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupOptionDurableTest 构造 UpdateOption / UpdateOptionsBulk 的持久化回归
// 环境：真实 SQLite 内存库（glebarez/sqlite）提供 Option 表并接管 model.DB
// 全局；复用 setupInviteQuotaOptionMapTest 保存/恢复 OptionMap 与邀请奖励
// 运行时变量；额外保存/恢复 PreConsumedQuota 与 DB 相关全局。测试结束后
// 全部恢复。
func setupOptionDurableTest(t *testing.T) *gorm.DB {
	t.Helper()
	setupInviteQuotaOptionMapTest(t)

	originalPreConsumed := common.PreConsumedQuota
	t.Cleanup(func() { common.PreConsumedQuota = originalPreConsumed })

	origDB := DB
	origLogDB := LOG_DB
	origUsingSQLite := common.UsingSQLite
	origUsingMySQL := common.UsingMySQL
	origUsingPostgreSQL := common.UsingPostgreSQL

	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err, "failed to open sqlite db")
	require.NoError(t, db.AutoMigrate(&Option{}), "failed to migrate options table")

	DB = db
	LOG_DB = db

	t.Cleanup(func() {
		DB = origDB
		LOG_DB = origLogDB
		common.UsingSQLite = origUsingSQLite
		common.UsingMySQL = origUsingMySQL
		common.UsingPostgreSQL = origUsingPostgreSQL
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	return db
}

// loadOptionValueFromDB 读取 Option 表中指定 key 的当前值（durable truth）。
func loadOptionValueFromDB(t *testing.T, db *gorm.DB, key string) string {
	t.Helper()
	var option Option
	err := db.Where("key = ?", key).First(&option).Error
	require.NoError(t, err, "option %q must exist in DB", key)
	return option.Value
}

// countOptionRows 统计 Option 表中指定 key 的行数（0 表示从未落库）。
func countOptionRows(t *testing.T, db *gorm.DB, key string) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&Option{}).Where("key = ?", key).Count(&count).Error)
	return count
}

// TestUpdateOptionRejectsInvalidInviteValuesWithoutDurableOrRuntimeWrite 是
// UpdateOption 的持久化回归核心：先写入合法旧值，再对三个邀请 key 逐一注入
// 非法值（负数/空串/空白/小数/科学计数/混入字符/int32 溢出/MaxQuota+1/多
// 余 int64 溢出），断言非法值既不落库（DB 保持旧值），也不进运行时
// （QuotaForInviter 与 OptionMap 保持旧值），且返回错误。
func TestUpdateOptionRejectsInvalidInviteValuesWithoutDurableOrRuntimeWrite(t *testing.T) {
	db := setupOptionDurableTest(t)

	require.NoError(t, UpdateOption("QuotaForInviter", "100"))
	require.NoError(t, UpdateOption("QuotaForInvitee", "70"))
	require.NoError(t, UpdateOption("QuotaForInviterMaxCount", "3"))

	invalidValues := []string{
		"-1",                                // 负数
		"",                                  // 空串
		"   ",                               // 全空白
		"2.5",                               // 小数
		"1e2",                               // 科学计数法
		"12 x",                              // 混入字符
		"2147483648",                        // MaxInt32 + 1
		strconv.Itoa(common.MaxQuota) + "0", // 超过 common.MaxQuota
		"99999999999999999999",              // int64 溢出
	}
	for _, key := range []string{"QuotaForInviter", "QuotaForInvitee", "QuotaForInviterMaxCount"} {
		for _, invalid := range invalidValues {
			t.Run(key+"_"+invalid, func(t *testing.T) {
				previousDB := loadOptionValueFromDB(t, db, key)
				previousRuntime := inviteQuotaRuntimeValue(key)

				err := UpdateOption(key, invalid)

				require.Error(t, err, "非法值必须被 UpdateOption 拒绝")
				assert.Equal(t, previousDB, loadOptionValueFromDB(t, db, key),
					"非法值不得写入数据库（durable truth 保持上一次合法值）")
				assert.Equal(t, previousRuntime, inviteQuotaRuntimeValue(key),
					"非法值不得写入全局运行时变量")
				assert.Equal(t, previousDB, common.OptionMap[key],
					"非法值不得进入 OptionMap（运行时状态）")
			})
		}
	}
}

// TestUpdateOptionsBulkRejectsBatchWhenAnyInviteValueInvalid 验证批量写入的
// 预校验语义：values 中混入一个合法键（PreConsumedQuota）与一个非法邀请值
// 时，整批被拒绝、零写入——合法键不得落库、邀请键保持旧值、运行时不变。
func TestUpdateOptionsBulkRejectsBatchWhenAnyInviteValueInvalid(t *testing.T) {
	db := setupOptionDurableTest(t)

	require.NoError(t, UpdateOption("QuotaForInviter", "100"))
	originalPreConsumedRuntime := common.PreConsumedQuota

	err := UpdateOptionsBulk(map[string]string{
		"PreConsumedQuota": "500",
		"QuotaForInviter":  "-1",
	})
	require.Error(t, err, "任一项非法必须整批拒绝")

	assert.Equal(t, int64(0), countOptionRows(t, db, "PreConsumedQuota"),
		"整批拒绝时合法键也不得落库（零写入）")
	assert.Equal(t, "100", loadOptionValueFromDB(t, db, "QuotaForInviter"),
		"邀请键必须保持旧值")
	assert.Equal(t, originalPreConsumedRuntime, common.PreConsumedQuota,
		"运行时 PreConsumedQuota 不得被部分更新")
	_, exists := common.OptionMap["PreConsumedQuota"]
	assert.False(t, exists, "OptionMap 不得出现被拒绝批次的任何键")
	assert.Equal(t, "100", common.OptionMap["QuotaForInviter"], "OptionMap 邀请键保持旧值")
}

// TestUpdateOptionsBulkPersistsValidValues 验证全合法批量正常落库并更新运行时。
// 白名单契约：bulk 只能更新已播种/已建行的 key，写入前先经 UpdateOption 播种。
func TestUpdateOptionsBulkPersistsValidValues(t *testing.T) {
	db := setupOptionDurableTest(t)

	require.NoError(t, UpdateOption("QuotaForInvitee", "0"))
	require.NoError(t, UpdateOption("PreConsumedQuota", "0"))

	err := UpdateOptionsBulk(map[string]string{
		"QuotaForInvitee":  "77",
		"PreConsumedQuota": "500",
	})
	require.NoError(t, err)

	assert.Equal(t, "77", loadOptionValueFromDB(t, db, "QuotaForInvitee"))
	assert.Equal(t, "500", loadOptionValueFromDB(t, db, "PreConsumedQuota"))
	assert.Equal(t, 77, common.QuotaForInvitee)
	assert.Equal(t, 500, common.PreConsumedQuota)
	assert.Equal(t, "77", common.OptionMap["QuotaForInvitee"])
	assert.Equal(t, "500", common.OptionMap["PreConsumedQuota"])
}

// TestUpdateOptionsBulkRejectsBatchWhenAnyKeyUnknown 验证批量写入的白名单
// 预校验：values 中混入未知 key（不在 OptionMap 中）时，整批拒绝、零写入，
// 已知 key 不被覆盖、未知 key 不落库、运行时不变。
func TestUpdateOptionsBulkRejectsBatchWhenAnyKeyUnknown(t *testing.T) {
	db := setupOptionDurableTest(t)

	require.NoError(t, UpdateOption("PreConsumedQuota", "100"))
	originalPreConsumedRuntime := common.PreConsumedQuota

	err := UpdateOptionsBulk(map[string]string{
		"PreConsumedQuota": "500",
		"NotASeededKey":    "whatever",
	})
	require.Error(t, err, "任一未知 key 必须整批拒绝")

	assert.Equal(t, "100", loadOptionValueFromDB(t, db, "PreConsumedQuota"),
		"未知 key 的批次不得覆盖已知键的旧值")
	assert.Equal(t, int64(0), countOptionRows(t, db, "NotASeededKey"),
		"未知 key 不得落库")
	assert.Equal(t, originalPreConsumedRuntime, common.PreConsumedQuota,
		"运行时不得被部分更新")
	assert.Equal(t, "100", common.OptionMap["PreConsumedQuota"], "OptionMap 保持旧值")
	_, exists := common.OptionMap["NotASeededKey"]
	assert.False(t, exists, "OptionMap 不得出现被拒绝批次的未知键")
}

// TestUpdateOptionMapRestoresPreviousValueOnSwitchError 验证 updateOptionMap
// 的失败回滚：switch 内 err 分支（如 Chats 非法 JSON）返回错误时，OptionMap
// 必须恢复进入前的旧值，避免运行时与库不一致；返回错误使加载路径记录日志。
func TestUpdateOptionMapRestoresPreviousValueOnSwitchError(t *testing.T) {
	setupInviteQuotaOptionMapTest(t)

	prev := `[{"Lobe Chat":"https://chat.example.com"}]`
	require.NoError(t, updateOptionMap("Chats", prev))

	err := updateOptionMap("Chats", "not-json")
	require.Error(t, err, "非法 Chats JSON 必须返回错误")
	assert.Equal(t, prev, common.OptionMap["Chats"],
		"失败必须回滚 OptionMap 到进入前值（不回滚会留下幽灵值）")

	// prev 不存在的 key：失败后不得新增键。
	err = updateOptionMap("AutoGroups", `["unclosed`)
	require.Error(t, err, "非法 AutoGroups JSON 必须返回错误")
	_, exists := common.OptionMap["AutoGroups"]
	assert.False(t, exists, "进入前不存在的 key 失败后不得残留")
}

// TestUpdateOptionValidValuePersistsAndReloadRecoversFromDB 验证合法值完整
// 闭环：UpdateOption 成功后库与运行时一致；随后人为篡改运行时模拟状态漂移，
// loadOptionsFromDatabase（启动/定时重载路径）必须以库为准恢复运行时
// ——库是 durable truth。
func TestUpdateOptionValidValuePersistsAndReloadRecoversFromDB(t *testing.T) {
	db := setupOptionDurableTest(t)

	require.NoError(t, UpdateOption("QuotaForInvitee", "66"))
	assert.Equal(t, "66", loadOptionValueFromDB(t, db, "QuotaForInvitee"))
	assert.Equal(t, 66, common.QuotaForInvitee)
	assert.Equal(t, "66", common.OptionMap["QuotaForInvitee"])

	// 模拟运行时漂移（掉了配置或并发脏读），重载必须以库为准收敛。
	common.QuotaForInvitee = 1
	common.OptionMap["QuotaForInvitee"] = "1"
	loadOptionsFromDatabase()

	assert.Equal(t, 66, common.QuotaForInvitee, "重载后运行时必须以 durable truth（DB）为准")
	assert.Equal(t, "66", common.OptionMap["QuotaForInvitee"], "重载后 OptionMap 以库为准")
}

// TestUpdateOptionDBFailureReturnsErrorWithoutRuntimeChange 验证写库失败的
// 错误路径：任何 FirstOrCreate / Save 失败都必须返回错误，且运行时与
// OptionMap 保持不变（fail-closed，绝不把调用方值写进运行时）。
//   - FirstOrCreate 分支：关闭底层 sql.DB 使所有查询失败；
//   - Save 分支：在 gorm update 回调前注入错误，FirstOrCreate 成功但
//     Save 失败，同时断言库中旧值未被覆盖。
func TestUpdateOptionDBFailureReturnsErrorWithoutRuntimeChange(t *testing.T) {
	t.Run("FirstOrCreate failure", func(t *testing.T) {
		db := setupOptionDurableTest(t)
		require.NoError(t, UpdateOption("QuotaForInviter", "100"))

		beforeInviteeRuntime := common.QuotaForInvitee
		beforeInviteeMap := common.OptionMap["QuotaForInvitee"]

		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close(), "setup: 关闭底层连接模拟 FirstOrCreate 失败")

		err = UpdateOption("QuotaForInvitee", "50")
		require.Error(t, err, "FirstOrCreate 失败必须返回错误")
		assert.Equal(t, beforeInviteeRuntime, common.QuotaForInvitee,
			"FirstOrCreate 失败不得更新运行时变量")
		assert.Equal(t, beforeInviteeMap, common.OptionMap["QuotaForInvitee"],
			"FirstOrCreate 失败不得更新 OptionMap")
	})

	t.Run("Save failure", func(t *testing.T) {
		db := setupOptionDurableTest(t)
		require.NoError(t, UpdateOption("QuotaForInviter", "100"))

		// 仅拦截 UPDATE（gorm:update 回调前），FirstOrCreate 的 SELECT 不受影响。
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register(
			"option_durable_test_fail_save",
			func(tx *gorm.DB) {
				tx.AddError(errors.New("simulated save failure"))
			},
		))
		t.Cleanup(func() { _ = db.Callback().Update().Remove("option_durable_test_fail_save") })

		err := UpdateOption("QuotaForInviter", "200")
		require.Error(t, err, "Save 失败必须返回错误")
		assert.Equal(t, 100, common.QuotaForInviter, "Save 失败不得更新运行时变量")
		assert.Equal(t, "100", common.OptionMap["QuotaForInviter"], "Save 失败不得更新 OptionMap")
		assert.Equal(t, "100", loadOptionValueFromDB(t, db, "QuotaForInviter"),
			"Save 失败时库中既有行保持旧值")
	})
}

// TestUpdateOptionConcurrentSameKeyNoDuplicateRows 并发回归：两个 goroutine 同时
// 对同一 key 走 UpdateOption（事务 + FOR UPDATE 锁读的 FirstOrCreate+Save），
// 断言不产生重复行、库与运行时收敛一致（last-wins）。SQLite 内存库按连接隔离，
// 先限定单连接使并发操作在驱动层串行化，测试确定可复现；事务路径（含
// clause.Locking）本身在两个 goroutine 上被真实并发调用。
func TestUpdateOptionConcurrentSameKeyNoDuplicateRows(t *testing.T) {
	db := setupOptionDurableTest(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// 单连接串行化 SQLite 内存库，避免并发 goroutine 命中各自独立的
	// 内存连接而互不可见（:memory: 按连接隔离）。
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	start := make(chan struct{})
	const writers = 2
	values := []string{"first", "second"}
	errs := make([]error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = UpdateOption("DupKey", values[i])
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		require.NoErrorf(t, err, "concurrent UpdateOption #%d 必须成功", i)
	}
	assert.Equal(t, int64(1), countOptionRows(t, db, "DupKey"),
		"并发 FirstOrCreate+Save 不得产生重复行")
	dbValue := loadOptionValueFromDB(t, db, "DupKey")
	assert.Equal(t, dbValue, common.OptionMap["DupKey"],
		"库（durable truth）与运行时 OptionMap 必须收敛一致")
	assert.Contains(t, values, dbValue, "收敛值必须是两个并发写值之一（last-wins）")
}

// TestLoadOptionsFromDatabaseDeterministicLastWins 确定性回归：重建无主键旧表
// （legacy 形状，允许重复 key 行）后直接 SQL 注入含重复 key 的 fixture，
// 断言 loadOptionsFromDatabase 按 key 排序、重复行 last-wins 收敛到确定值，
// 且重复重载幂等（不因迭代顺序抖动而翻转）。
func TestLoadOptionsFromDatabaseDeterministicLastWins(t *testing.T) {
	db := setupOptionDurableTest(t)
	// 模拟长寿无 PK 实例：重建 options 表（无主键约束），允许注入重复 key 行。
	// fixture 使用无运行时变量副作用的自定义 key（仅写 OptionMap）。
	require.NoError(t, db.Migrator().DropTable(&Option{}))
	require.NoError(t, db.Exec("CREATE TABLE options (key TEXT, value TEXT)").Error)
	require.NoError(t, db.Exec("INSERT INTO options (key, value) VALUES (?, ?)", "Notice", "v1").Error)
	require.NoError(t, db.Exec("INSERT INTO options (key, value) VALUES (?, ?)", "About", "a1").Error)
	require.NoError(t, db.Exec("INSERT INTO options (key, value) VALUES (?, ?)", "Notice", "v2").Error)

	loadOptionsFromDatabase()
	assert.Equal(t, "a1", common.OptionMap["About"], "单值 key 正常加载")
	assert.Equal(t, "v2", common.OptionMap["Notice"], "重复 key 按确定性顺序 last-wins 收敛到最后读取值")

	// 幂等收敛：重复加载不得因迭代顺序抖动而翻转 last-wins 结果。
	loadOptionsFromDatabase()
	assert.Equal(t, "a1", common.OptionMap["About"])
	assert.Equal(t, "v2", common.OptionMap["Notice"])
}
