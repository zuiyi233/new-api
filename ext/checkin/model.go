package checkin

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	CheckinRecoveryPending     = "pending"
	CheckinRecoveryCredited    = "credited"
	CheckinRecoveryCompensated = "compensated"

	CheckinDailyBudgetTableName = "ext_checkin_daily_budgets"

	legacyCheckinBackfillBatchSize = 500
)

type CheckinState struct {
	Id                int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId            int    `json:"user_id" gorm:"not null;uniqueIndex"`
	LastCheckinDate   string `json:"last_checkin_date" gorm:"type:varchar(10);not null;default:''"`
	CurrentStreakDays int    `json:"current_streak_days" gorm:"not null;default:0"`
	MaxStreakDays     int    `json:"max_streak_days" gorm:"not null;default:0"`
	PityMissCount     int    `json:"pity_miss_count" gorm:"not null;default:0"`
	WheelUnlocked     bool   `json:"wheel_unlocked" gorm:"not null;default:false"`
	WheelUnlockedAt   int64  `json:"wheel_unlocked_at" gorm:"bigint;not null;default:0"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt         int64  `json:"updated_at" gorm:"bigint"`
}

func (CheckinState) TableName() string {
	return "checkin_states"
}

type CheckinMilestoneRewardRecord struct {
	Id              int     `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int     `json:"user_id" gorm:"not null;index;uniqueIndex:idx_user_milestone_period"`
	MilestoneDays   int     `json:"milestone_days" gorm:"not null;uniqueIndex:idx_user_milestone_period"`
	PeriodStartDate string  `json:"period_start_date" gorm:"type:varchar(10);not null"`
	PeriodEndDate   string  `json:"period_end_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_user_milestone_period"`
	ConsumedQuota   int     `json:"consumed_quota" gorm:"not null;default:0"`
	RewardRatio     float64 `json:"reward_ratio" gorm:"not null;default:0"`
	RewardQuota     int     `json:"reward_quota" gorm:"not null;default:0"`
	CreatedAt       int64   `json:"created_at" gorm:"bigint"`
}

func (CheckinMilestoneRewardRecord) TableName() string {
	return "checkin_milestone_rewards"
}

type CheckinMakeupCardLedger struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId    int    `json:"user_id" gorm:"not null;index"`
	Delta     int    `json:"delta" gorm:"not null"`
	Reason    string `json:"reason" gorm:"type:varchar(64);not null"`
	Date      string `json:"date" gorm:"type:varchar(10);not null;default:''"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;not null;default:0"`
}

func (CheckinMakeupCardLedger) TableName() string {
	return "checkin_makeup_card_ledgers"
}

// CheckinExt stores the local extension columns of the upstream checkins table.
type CheckinExt struct {
	CheckinId               int    `json:"checkin_id" gorm:"column:checkin_id;primaryKey;autoIncrement:false"`
	UserId                  int    `json:"user_id" gorm:"not null;uniqueIndex:idx_ext_checkin_user_date"`
	CheckinDate             string `json:"checkin_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_ext_checkin_user_date"`
	CheckinTier             string `json:"checkin_tier" gorm:"type:varchar(32);not null"`
	TodayConsumedQuota      int    `json:"today_consumed_quota" gorm:"not null"`
	IsMakeup                bool   `json:"is_makeup" gorm:"not null"`
	SoftPityHit             bool   `json:"soft_pity_hit" gorm:"not null"`
	SoftPityMissCountBefore int    `json:"soft_pity_miss_count_before" gorm:"not null"`
	SoftPityProbabilityBps  int    `json:"soft_pity_probability_bps" gorm:"not null"`
	RecoveryState           string `json:"-" gorm:"type:varchar(16);not null"`
	MilestoneID             int    `json:"-" gorm:"not null"`
	MakeupLedgerIDs         string `json:"-" gorm:"type:text;not null"`
	CompensationPending     bool   `json:"compensation_pending" gorm:"not null"`
	CompensationAmount      int    `json:"-" gorm:"not null"`
	CleanupPending          bool   `json:"-" gorm:"not null"`
	CreatedAt               int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt               int64  `json:"updated_at" gorm:"bigint"`
}

func (CheckinExt) TableName() string {
	return "ext_checkin_ext"
}

// CheckinDailyBudget is the per-day coordination row used to serialize daily
// reward budget checks across nodes. Awarded quota is recomputed from checkins
// while the row is locked; the row itself only carries the day and timestamps.
type CheckinDailyBudget struct {
	BudgetDate string `json:"budget_date" gorm:"type:varchar(10);not null;primaryKey"`
	CreatedAt  int64  `json:"created_at" gorm:"bigint;not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"bigint;not null;default:0"`
}

func (CheckinDailyBudget) TableName() string {
	return CheckinDailyBudgetTableName
}

type CheckinRecord struct {
	CheckinDate             string `json:"checkin_date"`
	QuotaAwarded            int    `json:"quota_awarded"`
	CheckinTier             string `json:"checkin_tier"`
	TodayConsumedQuota      int    `json:"today_consumed_quota"`
	IsMakeup                bool   `json:"is_makeup"`
	SoftPityHit             bool   `json:"soft_pity_hit"`
	SoftPityMissCountBefore int    `json:"soft_pity_miss_count_before"`
	SoftPityProbabilityBps  int    `json:"soft_pity_probability_bps"`
}

type CheckinOutcome struct {
	Checkin                 *model.Checkin                 `json:"checkin"`
	Ext                     *CheckinExt                    `json:"-"`
	MilestoneReward         *CheckinMilestoneRewardSummary `json:"milestone_reward,omitempty"`
	CurrentStreakDays       int                            `json:"current_streak_days"`
	WheelUnlocked           bool                           `json:"wheel_unlocked"`
	WheelUnlockedJustNow    bool                           `json:"wheel_unlocked_just_now"`
	SoftPityMissCount       int                            `json:"soft_pity_miss_count"`
	SoftPityNextProbability float64                        `json:"soft_pity_next_probability"`
}

var legacyCheckinOptionalColumns = []string{
	"checkin_tier",
	"today_consumed_quota",
	"is_makeup",
	"soft_pity_hit",
	"soft_pity_miss_count_before",
	"soft_pity_probability_bps",
	"recovery_state",
	"milestone_id",
	"makeup_ledger_ids",
	"compensation_pending",
	"compensation_amount",
	"cleanup_pending",
}

type legacyCheckinRow struct {
	CheckinID               int     `gorm:"column:checkin_id"`
	UserID                  int     `gorm:"column:user_id"`
	CheckinDate             string  `gorm:"column:checkin_date"`
	CreatedAt               int64   `gorm:"column:created_at"`
	CheckinTier             *string `gorm:"column:checkin_tier"`
	TodayConsumedQuota      *int    `gorm:"column:today_consumed_quota"`
	IsMakeup                *bool   `gorm:"column:is_makeup"`
	SoftPityHit             *bool   `gorm:"column:soft_pity_hit"`
	SoftPityMissCountBefore *int    `gorm:"column:soft_pity_miss_count_before"`
	SoftPityProbabilityBps  *int    `gorm:"column:soft_pity_probability_bps"`
	RecoveryState           *string `gorm:"column:recovery_state"`
	MilestoneID             *int    `gorm:"column:milestone_id"`
	MakeupLedgerIDs         *string `gorm:"column:makeup_ledger_ids"`
	CompensationPending     *bool   `gorm:"column:compensation_pending"`
	CompensationAmount      *int    `gorm:"column:compensation_amount"`
	CleanupPending          *bool   `gorm:"column:cleanup_pending"`
}

func valueOr[T any](value *T, fallback T) T {
	if value == nil {
		return fallback
	}
	return *value
}

func migrateCheckin(ctx context.Context, tx *gorm.DB) error {
	db := tx
	if db == nil {
		db = model.DB
	}
	if db == nil {
		return errors.New("checkin migrate: database is not initialized")
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	if !db.Migrator().HasTable(&model.Checkin{}) || !db.Migrator().HasTable(&CheckinExt{}) {
		return nil
	}
	selectList, existingColumns := legacyBackfillSelect(db)
	if len(existingColumns) == 0 {
		return nil
	}
	lastID := 0
	for {
		var rows []legacyCheckinRow
		if err := db.Table("checkins").Select(selectList).
			Where("id > ?", lastID).Order("id ASC").Limit(legacyCheckinBackfillBatchSize).
			Scan(&rows).Error; err != nil {
			return fmt.Errorf("checkin migrate: read legacy checkins: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		if err := backfillCheckinExtRows(db, rows); err != nil {
			return err
		}
		lastID = rows[len(rows)-1].CheckinID
		if len(rows) < legacyCheckinBackfillBatchSize {
			return nil
		}
	}
}

func legacyBackfillSelect(db *gorm.DB) (string, []string) {
	columns := []string{"id AS checkin_id", "user_id", "checkin_date", "created_at"}
	existing := make([]string, 0, len(legacyCheckinOptionalColumns))
	for _, column := range legacyCheckinOptionalColumns {
		if db.Migrator().HasColumn(&model.Checkin{}, column) {
			columns = append(columns, column)
			existing = append(existing, column)
		} else {
			columns = append(columns, "NULL AS "+column)
		}
	}
	return strings.Join(columns, ", "), existing
}

func backfillCheckinExtRows(db *gorm.DB, rows []legacyCheckinRow) error {
	ids := make([]int, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].CheckinID)
	}
	var existingIDs []int
	if err := db.Model(&CheckinExt{}).Where("checkin_id IN ?", ids).Pluck("checkin_id", &existingIDs).Error; err != nil {
		return fmt.Errorf("checkin migrate: query existing ext rows: %w", err)
	}
	existing := make(map[int]struct{}, len(existingIDs))
	for _, id := range existingIDs {
		existing[id] = struct{}{}
	}
	now := common.GetTimestamp()
	toInsert := make([]CheckinExt, 0, len(rows))
	for i := range rows {
		if _, ok := existing[rows[i].CheckinID]; ok {
			continue
		}
		toInsert = append(toInsert, legacyRowToCheckinExt(rows[i], now))
	}
	if len(toInsert) == 0 {
		return nil
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&toInsert).Error; err != nil {
		return fmt.Errorf("checkin migrate: backfill ext_checkin_ext: %w", err)
	}
	return nil
}

func legacyRowToCheckinExt(row legacyCheckinRow, now int64) CheckinExt {
	tier := strings.TrimSpace(valueOr(row.CheckinTier, ""))
	if tier == "" {
		tier = CheckinTierBasic
	}
	createdAt := row.CreatedAt
	if createdAt == 0 {
		createdAt = now
	}
	return CheckinExt{
		CheckinId:               row.CheckinID,
		UserId:                  row.UserID,
		CheckinDate:             row.CheckinDate,
		CheckinTier:             tier,
		TodayConsumedQuota:      valueOr(row.TodayConsumedQuota, 0),
		IsMakeup:                valueOr(row.IsMakeup, false),
		SoftPityHit:             valueOr(row.SoftPityHit, false),
		SoftPityMissCountBefore: valueOr(row.SoftPityMissCountBefore, 0),
		SoftPityProbabilityBps:  valueOr(row.SoftPityProbabilityBps, 0),
		RecoveryState:           valueOr(row.RecoveryState, ""),
		MilestoneID:             valueOr(row.MilestoneID, 0),
		MakeupLedgerIDs:         valueOr(row.MakeupLedgerIDs, ""),
		CompensationPending:     valueOr(row.CompensationPending, false),
		CompensationAmount:      valueOr(row.CompensationAmount, 0),
		CleanupPending:          valueOr(row.CleanupPending, false),
		CreatedAt:               createdAt,
		UpdatedAt:               createdAt,
	}
}

func logQueryDB(db *gorm.DB) *gorm.DB {
	if model.LOG_DB == nil || model.LOG_DB == model.DB {
		if db != nil {
			return db
		}
		return model.DB
	}
	return model.LOG_DB
}

func sumUserNetConsumedQuota(db *gorm.DB, userId int, startTimestamp, endTimestamp int64) (int, error) {
	query := logQueryDB(db)
	if query == nil {
		return 0, errors.New("database is not initialized")
	}
	var quota int64
	tx := query.Table("logs").
		Select("COALESCE(SUM(CASE WHEN type = ? THEN quota WHEN type = ? THEN -quota ELSE 0 END), 0)",
			model.LogTypeConsume, model.LogTypeRefund).
		Where("user_id = ?", userId)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	if err := tx.Scan(&quota).Error; err != nil {
		common.SysError(common.LogText("checkin: failed to query user net consumed quota: %s", err.Error()))
		return 0, errors.New("failed to query user net consumed quota")
	}
	if quota < 0 {
		quota = 0
	}
	return int(quota), nil
}

func sumSiteNetConsumedQuota(db *gorm.DB, startTimestamp, endTimestamp int64) (int, error) {
	query := logQueryDB(db)
	if query == nil {
		return 0, errors.New("database is not initialized")
	}
	var quota int64
	tx := query.Table("logs").
		Select("COALESCE(SUM(CASE WHEN type = ? THEN quota WHEN type = ? THEN -quota ELSE 0 END), 0)",
			model.LogTypeConsume, model.LogTypeRefund)
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at < ?", endTimestamp)
	}
	if err := tx.Scan(&quota).Error; err != nil {
		common.SysError(common.LogText("checkin: failed to query site net consumed quota: %s", err.Error()))
		return 0, errors.New("failed to query site net consumed quota")
	}
	if quota < 0 {
		quota = 0
	}
	return int(quota), nil
}

func invalidateUserQuotaCacheBestEffort(userId int) {
	if !common.RedisEnabled || common.RDB == nil || userId <= 0 {
		return
	}
	if err := common.RedisDelKey(fmt.Sprintf("user:%d", userId)); err != nil {
		common.SysError(common.LogText("checkin: failed to invalidate user quota cache for user %d: %s", userId, err.Error()))
	}
}
