// LOCAL-ONLY: desktopgrant 本地二开的桌面授权吊销清单数据模型 (2026-09-10)
package model

import "time"

// DesktopAIGrantRevocation is the durable deny-list for short-lived desktop
// grants and device sessions.  It contains no token material.
type DesktopAIGrantRevocation struct {
	Id        uint      `gorm:"primaryKey"`
	JTI       string    `gorm:"size:160;uniqueIndex:idx_desktop_ai_grant_jti"`
	DeviceID  string    `gorm:"size:160;index:idx_desktop_ai_grant_device"`
	ExpiresAt int64     `gorm:"index"`
	Reason    string    `gorm:"size:240"`
	CreatedAt time.Time `gorm:"index"`
	UpdatedAt time.Time
}

func (DesktopAIGrantRevocation) TableName() string {
	return "desktop_ai_grant_revocations"
}

// DesktopAICharge stores the idempotency receipt and authoritative quota
// reservation for one AI operation. Prompt/body data is intentionally absent.
type DesktopAICharge struct {
	Id             uint      `gorm:"primaryKey"`
	UserId         int       `gorm:"uniqueIndex:idx_desktop_ai_charge_user_operation,priority:1;index"`
	GrantJTI       string    `gorm:"size:160;index"`
	OperationID    string    `gorm:"size:160;uniqueIndex:idx_desktop_ai_charge_user_operation,priority:2;index"`
	DeviceID       string    `gorm:"size:160;index:idx_desktop_ai_charge_device"`
	InstallationID string    `gorm:"size:160;index:idx_desktop_ai_charge_installation"`
	ClientType     string    `gorm:"size:32;index"`
	Reserved       int64     `gorm:"not null"`
	Actual         int64     `gorm:"not null;default:0"`
	Status         string    `gorm:"size:24;index"` // reserved, settled, refunded
	CreatedAt      time.Time `gorm:"index"`
	UpdatedAt      time.Time
}

func (DesktopAICharge) TableName() string {
	return "desktop_ai_charges"
}
