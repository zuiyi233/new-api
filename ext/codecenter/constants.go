package codecenter

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	RegistrationCodeStatusEnabled  = 1
	RegistrationCodeStatusDisabled = 2

	SubscriptionCodeStatusEnabled  = 1
	SubscriptionCodeStatusDisabled = 2
	SubscriptionCodeStatusUsed     = 3

	OrderClaimStatusPendingReview = "pending_review"
	OrderClaimStatusApproved      = "approved"
	OrderClaimStatusRejected      = "rejected"

	OrderClaimActionApprove = "approve"
	OrderClaimActionReject  = "reject"

	OrderClaimGrantTypeSubscription       = "subscription"
	OrderClaimGrantTypeSubscriptionCode   = "subscription_code"
	OrderClaimGrantTypeRegistrationCode   = "registration_code"
	OrderClaimGrantTypeRedemption         = "redemption"
	OrderClaimGrantTypeProductEntitlement = "product_entitlement"

	CodePublicationStatusPendingDelivery = "pending_delivery"
	CodePublicationStatusPublished       = "published"
	CodePublicationStatusDelivered       = "delivered"
	CodePublicationStatusClaimed         = "claimed"
	CodePublicationStatusUsed            = "used"
	CodePublicationStatusRevoked         = "revoked"

	CodePublicationChannelOrderClaim = "order_claim"

	CodeTypeRedemption       = "redemption"
	CodeTypeRegistrationCode = "registration_code"
	CodeTypeSubscriptionCode = "subscription_code"

	CodeOperationCreate        = "create"
	CodeOperationUpdate        = "update"
	CodeOperationDelete        = "delete"
	CodeOperationBatchStatus   = "batch_status"
	CodeOperationBatchDelete   = "batch_delete"
	CodeOperationImport        = "import"
	CodeOperationExport        = "export"
	CodeOperationImportPreview = "import_preview"

	RedemptionBenefitTypeQuota               = "quota"
	RedemptionBenefitTypeConcurrencyStack    = "concurrency_stack"
	RedemptionBenefitTypeConcurrencyOverride = "concurrency_override"
	RedemptionBenefitTypeMixed               = "mixed"
	RedemptionBenefitTypeMakeupCard          = "makeup_card"
	RedemptionBenefitTypeProductEntitlement  = "product_entitlement"

	GiftLedgerStatusPending = "pending"
	GiftLedgerStatusApplied = "applied"
	GiftLedgerStatusFailed  = "failed"

	CursorSubscriptionGiftLastID = "subscription_gift_last_id"

	GiftQuotaTaskType = "ext_codecenter_gift_quota"
)

var (
	ErrIPAlreadyUsedRegistrationCode = errors.New("This IP address has already used a registration code")
	ErrRegistrationCodeIPRequired    = errors.New("Unable to identify client IP, registration code cannot be used")
)

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `!`, `!!`)
	s = strings.ReplaceAll(s, `%`, `!%`)
	s = strings.ReplaceAll(s, `_`, `!_`)
	return s
}

func likeContains(value string) string {
	return "%" + escapeLike(value) + "%"
}

func keyColumn() string {
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return `"key"`
	}
	return "`key`"
}

func lockForUpdate(tx *gorm.DB) *gorm.DB {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx
	}
	return tx.Clauses(clause.Locking{Strength: "UPDATE"})
}

func requireDB() (*gorm.DB, error) {
	if model.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	return model.DB, nil
}

func modelDB() *gorm.DB {
	return model.DB
}

func invalidateUserCache(userId int) {
	if !common.RedisEnabled || common.RDB == nil || userId <= 0 {
		return
	}
	if err := common.RedisDelKey(fmt.Sprintf("user:%d", userId)); err != nil {
		common.SysLog(common.LogText("codecenter: invalidate user cache failed (userId=%d): %s", userId, err.Error()))
	}
}
