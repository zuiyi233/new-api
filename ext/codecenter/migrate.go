package codecenter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func moduleModels() []any {
	return []any{
		&RegistrationCode{},
		&RegistrationCodeUsage{},
		&SubscriptionCode{},
		&SubscriptionCodeUsage{},
		&OrderClaim{},
		&CodePublication{},
		&CodeDelivery{},
		&CodeDeliveryOperationLog{},
		&CodeOperationLog{},
		&ExtRedemption{},
		&ExtSubscriptionPlan{},
		&SubscriptionGiftLedger{},
		&ExtCursor{},
	}
}

func Migrate(ctx context.Context, tx *gorm.DB) error {
	if tx == nil {
		return errors.New("codecenter migrate: database is not initialized")
	}
	if ctx != nil {
		tx = tx.WithContext(ctx)
	}
	if err := tx.AutoMigrate(moduleModels()...); err != nil {
		return fmt.Errorf("codecenter migrate: %w", err)
	}
	if err := backfillLegacyRedemptionExt(tx); err != nil {
		return err
	}
	return backfillLegacySubscriptionPlanExt(tx)
}

func backfillLegacyRedemptionExt(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("redemptions") {
		return nil
	}
	hasBenefitType := tx.Migrator().HasColumn("redemptions", "benefit_type")
	hasConcurrencyMode := tx.Migrator().HasColumn("redemptions", "concurrency_mode")
	hasConcurrencyValue := tx.Migrator().HasColumn("redemptions", "concurrency_value")
	hasBenefitExpiresAt := tx.Migrator().HasColumn("redemptions", "benefit_expires_at")
	if !hasBenefitType && !hasConcurrencyMode && !hasConcurrencyValue && !hasBenefitExpiresAt {
		return nil
	}
	parts := []string{"id"}
	parts = appendLegacyColumn(parts, hasBenefitType, "benefit_type", "''")
	parts = appendLegacyColumn(parts, hasConcurrencyMode, "concurrency_mode", "''")
	parts = appendLegacyColumn(parts, hasConcurrencyValue, "concurrency_value", "0")
	parts = appendLegacyColumn(parts, hasBenefitExpiresAt, "benefit_expires_at", "0")
	var rows []struct {
		Id               int
		BenefitType      string
		ConcurrencyMode  string
		ConcurrencyValue int
		BenefitExpiresAt int64
	}
	if err := tx.Table("redemptions").Select(strings.Join(parts, ", ")).Find(&rows).Error; err != nil {
		return fmt.Errorf("codecenter migrate read legacy redemptions: %w", err)
	}
	now := common.GetTimestamp()
	for _, row := range rows {
		if row.Id <= 0 {
			continue
		}
		benefitType := normalizeRedemptionBenefitType(row.BenefitType)
		mode := row.ConcurrencyMode
		if redemptionIncludesConcurrencyBenefit(benefitType) {
			mode = normalizeRedemptionConcurrencyMode(benefitType, mode)
		}
		ext := ExtRedemption{
			RedemptionId:     row.Id,
			BenefitType:      benefitType,
			ConcurrencyMode:  mode,
			ConcurrencyValue: row.ConcurrencyValue,
			BenefitExpiresAt: row.BenefitExpiresAt,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "redemption_id"}},
			DoNothing: true,
		}).Create(&ext).Error; err != nil {
			return fmt.Errorf("codecenter migrate redemption %d ext: %w", row.Id, err)
		}
	}
	return nil
}

func appendLegacyColumn(parts []string, exists bool, column string, fallback string) []string {
	if exists {
		return append(parts, column)
	}
	return append(parts, fallback+" AS "+column)
}

func backfillLegacySubscriptionPlanExt(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("subscription_plans") ||
		!tx.Migrator().HasColumn("subscription_plans", "gift_quota_amount") {
		return nil
	}
	var rows []struct {
		Id              int
		GiftQuotaAmount float64
	}
	if err := tx.Table("subscription_plans").
		Select("id, gift_quota_amount").
		Where("gift_quota_amount IS NOT NULL AND gift_quota_amount <> 0").
		Find(&rows).Error; err != nil {
		return fmt.Errorf("codecenter migrate read legacy subscription plans: %w", err)
	}
	now := common.GetTimestamp()
	for _, row := range rows {
		if row.Id <= 0 || math.IsNaN(row.GiftQuotaAmount) || math.IsInf(row.GiftQuotaAmount, 0) {
			continue
		}
		ext := ExtSubscriptionPlan{
			PlanId:          row.Id,
			GiftQuotaAmount: row.GiftQuotaAmount,
			UpdatedAt:       now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "plan_id"}},
			DoNothing: true,
		}).Create(&ext).Error; err != nil {
			return fmt.Errorf("codecenter migrate plan %d ext: %w", row.Id, err)
		}
	}
	return nil
}
