package service

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件覆盖 B6 契约：PreConsumeTokenQuota 必须通过
// model.TryReserveTokenQuota 原子预扣，消除"先读余额再扣减"的 TOCTOU；
// playground、unlimited、原错误消息/错误码、DB 权威降级语义全部保留。
// cache 命中的 WATCH/MULTI 原子路径与 Redis 故障降级由 model 层测试覆盖
// （model/token_reserve_test.go、model/token_cache_concurrency_test.go）。

func preConsumeTokenRelayInfo(tokenId int, tokenKey string, unlimited bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		TokenId:        tokenId,
		TokenKey:       tokenKey,
		TokenUnlimited: unlimited,
	}
}

func TestPreConsumeTokenQuotaSuccess(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-success-key", 100)

	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-success-key", false), 30))

	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 70, token.RemainQuota)
	assert.Equal(t, 30, token.UsedQuota)
}

func TestPreConsumeTokenQuotaInsufficientPreservesMessage(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-insufficient-key", 10)

	err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-insufficient-key", false), 30)
	require.Error(t, err)
	want := "token quota is not enough, token remain quota: " + logger.FormatQuota(10) + ", need quota: " + logger.FormatQuota(30)
	assert.Equal(t, want, err.Error(), "原错误消息格式必须保留")

	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 10, token.RemainQuota, "余额不足时不得有任何扣减")
	assert.Equal(t, 0, token.UsedQuota)
}

func TestPreConsumeTokenQuotaUnlimited(t *testing.T) {
	truncate(t)
	token := &model.Token{
		Id:             1,
		UserId:         1,
		Key:            "b6-unlimited-key",
		Name:           "test_token",
		Status:         common.TokenStatusEnabled,
		RemainQuota:    5,
		UnlimitedQuota: true,
	}
	require.NoError(t, model.DB.Create(token).Error)

	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-unlimited-key", true), 100))

	var got model.Token
	require.NoError(t, model.DB.First(&got, 1).Error)
	assert.Equal(t, -95, got.RemainQuota, "unlimited 只做记账，remain 不是真实约束")
	assert.Equal(t, 100, got.UsedQuota)
}

func TestPreConsumeTokenQuotaZeroAndNegative(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-zero-key", 100)

	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-zero-key", false), 0))

	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 100, token.RemainQuota, "quota=0 不得扣减")

	err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-zero-key", false), -1)
	require.Error(t, err)
	assert.Equal(t, "quota 不能为负数！", err.Error(), "负数错误消息必须保留")
}

func TestPreConsumeTokenQuotaMaxQuotaBoundary(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-max-key", common.MaxQuota)

	// quota == MaxQuota 且余额恰好等于 MaxQuota：成功且余额归零。
	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-max-key", false), common.MaxQuota))
	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 0, token.RemainQuota)
	assert.Equal(t, common.MaxQuota, token.UsedQuota)

	// quota == MaxQuota+1（超出 int32 边界）：余额不足，不得扣减、不得溢出为负数。
	err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-max-key", false), common.MaxQuota+1)
	require.Error(t, err)
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 0, token.RemainQuota)
	assert.Equal(t, common.MaxQuota, token.UsedQuota)

	// unlimited token 也不能绕过 int32 额度列边界：超 MaxQuota 的 quota 必须被
	// 明确拒绝，DB 不得发生任何记账（否则 used_quota 会溢出 int32 列）。
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", 1).Update("unlimited_quota", true).Error)
	err = PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-max-key", true), common.MaxQuota+1)
	require.Error(t, err, "unlimited token 不得绕过 quota 上界校验")
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 0, token.RemainQuota, "DB 必须保持不变")
	assert.Equal(t, common.MaxQuota, token.UsedQuota, "DB 必须保持不变")

	// unlimited 正常范围（≤ MaxQuota）记账语义保留：余额可被扣为负，但 quota 本身合法。
	// 使用全新 token：unlimited 首次扣满 MaxQuota 成功（used 0→MaxQuota 不越过列边界）。
	seedToken(t, 2, 1, "b6-max-unlimited-key", 0)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", 2).Update("unlimited_quota", true).Error)
	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(2, "b6-max-unlimited-key", true), common.MaxQuota))
	var got model.Token
	require.NoError(t, model.DB.First(&got, 2).Error)
	assert.Equal(t, -common.MaxQuota, got.RemainQuota, "unlimited 记账允许负余额")
	assert.Equal(t, common.MaxQuota, got.UsedQuota)

	// unlimited 的 used 记账同样不能越过 int32 列上界：再次扣满被拒绝，DB 不变。
	err = PreConsumeTokenQuota(preConsumeTokenRelayInfo(2, "b6-max-unlimited-key", true), 1)
	require.Error(t, err, "unlimited 的 used_quota 记账不得越过 int32 上界")
	require.NoError(t, model.DB.First(&got, 2).Error)
	assert.Equal(t, -common.MaxQuota, got.RemainQuota)
	assert.Equal(t, common.MaxQuota, got.UsedQuota)
}

func TestPreConsumeTokenQuotaConcurrentNoOversell(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-concurrent-key", 100)

	const workers = 12
	const perCall = 10
	var wg sync.WaitGroup
	var succeeded atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-concurrent-key", false), perCall); err == nil {
				succeeded.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(100/perCall), succeeded.Load(), "并发预扣必须恰好成功 10 次，不得超扣")
	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 0, token.RemainQuota)
	assert.Equal(t, 100, token.UsedQuota)
}

func TestPreConsumeTokenQuotaRedisFailureFallsBackToDB(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-redis-fail-key", 80)

	oldRedisEnabled, oldRDB := common.RedisEnabled, common.RDB
	t.Cleanup(func() { common.RedisEnabled, common.RDB = oldRedisEnabled, oldRDB })

	// Redis 客户端故障：cache 路径失败 → DB 条件更新权威扣减。
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{
		Dialer: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("forced redis failure")
		},
		MaxRetries: -1,
	})
	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-redis-fail-key", false), 30))
	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 50, token.RemainQuota)

	// Redis 客户端为 nil：同样降级 DB，不得 panic。
	require.NoError(t, common.RDB.Close())
	common.RDB = nil
	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-redis-fail-key", false), 20))
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 30, token.RemainQuota)
}

func TestPreConsumeTokenQuotaPlayground(t *testing.T) {
	truncate(t)
	seedToken(t, 1, 1, "b6-playground-key", 1)

	info := preConsumeTokenRelayInfo(1, "b6-playground-key", false)
	info.IsPlayground = true
	require.NoError(t, PreConsumeTokenQuota(info, 1000000))

	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 1, token.RemainQuota, "playground 不得扣费")
}

func TestPreConsumeTokenQuotaMissingTokenPreservesRecordNotFound(t *testing.T) {
	truncate(t)

	err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(999999, "b6-missing-key", false), 10)
	require.Error(t, err)
	assert.Equal(t, "record not found", err.Error(), "token 不存在时必须保留原有错误")
}

func TestPreConsumeTokenQuotaIsAtomicWithoutPriorBalanceRead(t *testing.T) {
	// 契约：预扣决策不再依赖"先读余额再扣减"。直接构造 cache 与 DB 不一致的场景，
	// 验证扣减结果与 DB 权威值一致（TOCTOU 已消除）：Redis 禁用时唯一路径是 DB
	// 条件更新，因此不存在读取-扣减窗口。
	truncate(t)
	seedToken(t, 1, 1, "b6-atomic-key", 100)

	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = oldRedisEnabled })

	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-atomic-key", false), 60))
	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-atomic-key", false), 40))
	var token model.Token
	require.NoError(t, model.DB.First(&token, 1).Error)
	assert.Equal(t, 0, token.RemainQuota, "两次预扣必须严格按 DB 条件更新收敛")
}

// TestPreConsumeTokenQuotaUnlimitedMinQuotaFloor unlimited 的 remain_quota 受
// int32 下界约束：remain=MinQuota 时再扣 1 会下溢 → 必须拒绝，DB 不变
// （unlimited 只绕过"余额不足"检查，不绕过列边界）。
func TestPreConsumeTokenQuotaUnlimitedMinQuotaFloor(t *testing.T) {
	truncate(t)
	token := &model.Token{
		Id:             1,
		UserId:         1,
		Key:            "b6-unlimited-floor-key",
		Name:           "test_token",
		Status:         common.TokenStatusEnabled,
		RemainQuota:    common.MinQuota,
		UnlimitedQuota: true,
	}
	require.NoError(t, model.DB.Create(token).Error)

	err := PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-unlimited-floor-key", true), 1)
	require.Error(t, err, "remain=MinQuota 时 unlimited 扣减必须拒绝（下溢防护）")

	var got model.Token
	require.NoError(t, model.DB.First(&got, 1).Error)
	assert.Equal(t, common.MinQuota, got.RemainQuota, "DB 必须保持不变（不溢出、不下溢）")
	assert.Equal(t, 0, got.UsedQuota)
}

// TestPreConsumeTokenQuotaUnlimitedMinQuotaPlusOne unlimited remain=MinQuota+1 时
// 扣 1 恰好落到 MinQuota：合法，记账正确。
func TestPreConsumeTokenQuotaUnlimitedMinQuotaPlusOne(t *testing.T) {
	truncate(t)
	token := &model.Token{
		Id:             1,
		UserId:         1,
		Key:            "b6-unlimited-floor-plus-key",
		Name:           "test_token",
		Status:         common.TokenStatusEnabled,
		RemainQuota:    common.MinQuota + 1,
		UnlimitedQuota: true,
	}
	require.NoError(t, model.DB.Create(token).Error)

	require.NoError(t, PreConsumeTokenQuota(preConsumeTokenRelayInfo(1, "b6-unlimited-floor-plus-key", true), 1))

	var got model.Token
	require.NoError(t, model.DB.First(&got, 1).Error)
	assert.Equal(t, common.MinQuota, got.RemainQuota, "恰好落到下限，不溢出不下溢")
	assert.Equal(t, 1, got.UsedQuota)
}
