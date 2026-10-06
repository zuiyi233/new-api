package model

// TaskBillingLogReceipt records the durable idempotency key for a task billing
// log. It is kept separate from Log so historical logs with empty or repeated
// request_id values do not prevent this constraint from being introduced.
type TaskBillingLogReceipt struct {
	Id        int    `json:"id" gorm:"primaryKey"`
	ReceiptId string `json:"receipt_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	LogType   int    `json:"log_type" gorm:"not null"`
	CreatedAt int64  `json:"created_at" gorm:"bigint;not null"`
}
