package invite

const (
	AffiliateRebateSourceRedemption    = "redemption"
	AffiliateRebateSourceTopUp         = "topup"
	AffiliateRebateSourceAdminAddQuota = "admin_add_quota"
)

const (
	CursorTopUpCompleteTime      = "topup_complete_time"
	CursorTopUpLastID            = "topup_last_id"
	CursorRedemptionRedeemedTime = "redemption_redeemed_time"
	CursorRedemptionLastID       = "redemption_last_id"
	CursorConsumeLastLogID       = "consume_last_log_id"
)

type AffiliateRebateLedger struct {
	Id            int     `json:"id"`
	InviterId     int     `json:"inviter_id" gorm:"index"`
	InviteeId     int     `json:"invitee_id" gorm:"index"`
	SourceType    string  `json:"source_type" gorm:"type:varchar(32);uniqueIndex:idx_affiliate_rebate_source"`
	SourceId      string  `json:"source_id" gorm:"type:varchar(128);uniqueIndex:idx_affiliate_rebate_source"`
	SourceQuota   int     `json:"source_quota"`
	RewardQuota   int     `json:"reward_quota"`
	RatioSnapshot float64 `json:"ratio_snapshot"`
	CreatedAt     int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (AffiliateRebateLedger) TableName() string {
	return "affiliate_rebate_ledgers"
}

type AffiliateRebatePendingTopup struct {
	Id                      int     `json:"id"`
	InviterId               int     `json:"inviter_id" gorm:"index"`
	InviteeId               int     `json:"invitee_id" gorm:"index"`
	SourceType              string  `json:"source_type" gorm:"type:varchar(32);uniqueIndex:idx_affiliate_rebate_pending_source"`
	SourceId                string  `json:"source_id" gorm:"type:varchar(128);uniqueIndex:idx_affiliate_rebate_pending_source"`
	SourceQuota             int     `json:"source_quota"`
	ConsumedQuota           int     `json:"consumed_quota" gorm:"default:0"`
	RequiredConsumeQuota    int     `json:"required_consume_quota"`
	RewardQuota             int     `json:"reward_quota"`
	RatioSnapshot           float64 `json:"ratio_snapshot"`
	RequiredConsumeSnapshot float64 `json:"required_consume_snapshot"`
	Settled                 bool    `json:"settled" gorm:"index;default:false"`
	CreatedAt               int64   `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	SettledAt               int64   `json:"settled_at" gorm:"default:0"`
}

func (AffiliateRebatePendingTopup) TableName() string {
	return "affiliate_rebate_pending_topups"
}

// AffiliateRebateConsumeReceipt records the durable idempotency boundary for
// wallet consumption. The event is created in the same transaction as the
// pending advancement and affiliate settlement.
type AffiliateRebateConsumeReceipt struct {
	Id           int    `json:"id"`
	EventId      string `json:"event_id" gorm:"type:varchar(191);uniqueIndex"`
	InviteeId    int    `json:"invitee_id" gorm:"index"`
	ConsumeQuota int    `json:"consume_quota"`
	CreatedAt    int64  `json:"created_at" gorm:"autoCreateTime;column:created_at"`
}

func (AffiliateRebateConsumeReceipt) TableName() string {
	return "affiliate_rebate_consume_receipts"
}

type InviteCursor struct {
	Name      string `json:"name" gorm:"type:varchar(64);primaryKey"`
	Value     int64  `json:"value" gorm:"type:bigint;default:0"`
	UpdatedAt int64  `json:"updated_at" gorm:"type:bigint;default:0"`
}

func (InviteCursor) TableName() string {
	return "ext_invite_cursors"
}
