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
	hasBatchNo := tx.Migrator().HasColumn("redemptions", "batch_no")
	hasCampaignName := tx.Migrator().HasColumn("redemptions", "campaign_name")
	hasChannel := tx.Migrator().HasColumn("redemptions", "channel")
	hasSourcePlatform := tx.Migrator().HasColumn("redemptions", "source_platform")
	hasExternalOrderNo := tx.Migrator().HasColumn("redemptions", "external_order_no")
	hasNotes := tx.Migrator().HasColumn("redemptions", "notes")
	if !hasBenefitType && !hasConcurrencyMode && !hasConcurrencyValue && !hasBenefitExpiresAt &&
		!hasBatchNo && !hasCampaignName && !hasChannel && !hasSourcePlatform && !hasExternalOrderNo && !hasNotes {
		return nil
	}
	parts := []string{"id"}
	parts = appendLegacyColumn(parts, hasBenefitType, "benefit_type", "''")
	parts = appendLegacyColumn(parts, hasConcurrencyMode, "concurrency_mode", "''")
	parts = appendLegacyColumn(parts, hasConcurrencyValue, "concurrency_value", "0")
	parts = appendLegacyColumn(parts, hasBenefitExpiresAt, "benefit_expires_at", "0")
	parts = appendLegacyColumn(parts, hasBatchNo, "batch_no", "''")
	parts = appendLegacyColumn(parts, hasCampaignName, "campaign_name", "''")
	parts = appendLegacyColumn(parts, hasChannel, "channel", "''")
	parts = appendLegacyColumn(parts, hasSourcePlatform, "source_platform", "''")
	parts = appendLegacyColumn(parts, hasExternalOrderNo, "external_order_no", "''")
	parts = appendLegacyColumn(parts, hasNotes, "notes", "''")
	var rows []struct {
		Id               int
		BenefitType      string
		ConcurrencyMode  string
		ConcurrencyValue int
		BenefitExpiresAt int64
		BatchNo          string
		CampaignName     string
		Channel          string
		SourcePlatform   string
		ExternalOrderNo  string
		Notes            string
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
			BatchNo:          strings.TrimSpace(row.BatchNo),
			CampaignName:     strings.TrimSpace(row.CampaignName),
			Channel:          strings.TrimSpace(row.Channel),
			SourcePlatform:   strings.TrimSpace(row.SourcePlatform),
			ExternalOrderNo:  strings.TrimSpace(row.ExternalOrderNo),
			Notes:            strings.TrimSpace(row.Notes),
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "redemption_id"}},
			DoNothing: true,
		}).Create(&ext).Error; err != nil {
			return fmt.Errorf("codecenter migrate redemption %d ext: %w", row.Id, err)
		}
		metadata := []struct {
			column string
			value  string
		}{
			{"batch_no", ext.BatchNo},
			{"campaign_name", ext.CampaignName},
			{"channel", ext.Channel},
			{"source_platform", ext.SourcePlatform},
			{"external_order_no", ext.ExternalOrderNo},
			{"notes", ext.Notes},
		}
		for _, item := range metadata {
			if item.value == "" {
				continue
			}
			if err := tx.Model(&ExtRedemption{}).
				Where("redemption_id = ? AND ("+item.column+" IS NULL OR "+item.column+" = '')", row.Id).
				Update(item.column, item.value).Error; err != nil {
				return fmt.Errorf("codecenter migrate redemption %d ext %s: %w", row.Id, item.column, err)
			}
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
