package billingguard

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

const (
	CompensationStatusUnverifiedCandidate = "unverified_candidate"
	CompensationStatusConfirmed           = "confirmed"
	CompensationStatusExecuting           = "executing"
	CompensationStatusExecuted            = "executed"
	CompensationStatusDismissed           = "dismissed"
	CompensationStatusFailed              = "failed"
	CompensationStatusUnknown             = "unknown"

	legacyCompensationStatusPending = "pending"

	BillingCompensationTaskTableName   = "ext_billing_compensation_tasks"
	compensationReasonUnsettledFailure = "upstream request failed without settlement or refund log"
	defaultListPageSize                = 20
	maxListPageSize                    = 100
	maxLastErrorRunes                  = 1000
)

// ErrCompensationSettlementUnknown marks a wallet credit whose database COMMIT
// outcome is unknown. The task stays non-executable until an operator checks
// the wallet balance manually; it must never be retried automatically.
var ErrCompensationSettlementUnknown = errors.New("compensation settlement commit outcome unknown")

var settleWalletQuota = model.SettleWalletQuota

var compensationStatuses = []string{
	CompensationStatusUnverifiedCandidate,
	CompensationStatusConfirmed,
	CompensationStatusExecuting,
	CompensationStatusExecuted,
	CompensationStatusDismissed,
	CompensationStatusFailed,
	CompensationStatusUnknown,
}

// BillingCompensationTask records one unverified candidate request that failed
// upstream without a settlement or refund log. Amount starts at zero and must
// be entered by an administrator after reviewing the evidence.
type BillingCompensationTask struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	RequestId  string `json:"request_id" gorm:"type:varchar(128);not null;uniqueIndex"`
	UserId     int    `json:"user_id" gorm:"index;not null;default:0"`
	TokenId    int    `json:"token_id" gorm:"not null;default:0"`
	ErrorLogId int    `json:"error_log_id" gorm:"not null;default:0"`
	Status     string `json:"status" gorm:"type:varchar(32);index;not null;default:'unverified_candidate'"`
	Amount     int    `json:"amount" gorm:"not null;default:0"`
	Reason     string `json:"reason" gorm:"type:text"`
	Evidence   string `json:"evidence" gorm:"type:text"`
	Notes      string `json:"notes" gorm:"type:text"`
	CreatedAt  int64  `json:"created_at" gorm:"type:bigint;not null;default:0"`
	UpdatedAt  int64  `json:"updated_at" gorm:"type:bigint;not null;default:0"`
	ExecutedAt int64  `json:"executed_at" gorm:"type:bigint;not null;default:0"`
	ExecutedBy int    `json:"executed_by" gorm:"not null;default:0"`
	LastError  string `json:"last_error" gorm:"type:text"`
}

func (BillingCompensationTask) TableName() string {
	return BillingCompensationTaskTableName
}

type CompensationTaskList struct {
	Items    []BillingCompensationTask `json:"items"`
	Total    int64                     `json:"total"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
}

func requireMainDB() (*gorm.DB, error) {
	if model.DB == nil {
		return nil, errors.New("billing guard: database is not initialized")
	}
	return model.DB, nil
}

func isValidCompensationStatus(status string) bool {
	return slices.Contains(compensationStatuses, status)
}

func validateCompensationAmount(amount int) error {
	if amount <= 0 {
		return errors.New("compensation amount must be positive")
	}
	if amount > common.MaxWalletQuota {
		return fmt.Errorf("compensation amount exceeds wallet quota limit %d", common.MaxWalletQuota)
	}
	return common.ValidateWalletQuota(amount)
}

func truncateErrorText(err error) string {
	if err == nil {
		return ""
	}
	runes := []rune(err.Error())
	if len(runes) <= maxLastErrorRunes {
		return string(runes)
	}
	return string(runes[:maxLastErrorRunes]) + "..."
}

func GetCompensationTask(taskID int) (*BillingCompensationTask, error) {
	if taskID <= 0 {
		return nil, errors.New("invalid compensation task id")
	}
	db, err := requireMainDB()
	if err != nil {
		return nil, err
	}
	var task BillingCompensationTask
	if err := db.Where("id = ?", taskID).Take(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("compensation task not found")
		}
		return nil, err
	}
	return &task, nil
}

func ListCompensationTasks(status string, page, pageSize int) (*CompensationTaskList, error) {
	db, err := requireMainDB()
	if err != nil {
		return nil, err
	}
	status = strings.TrimSpace(status)
	if status != "" && !isValidCompensationStatus(status) {
		return nil, errors.New("invalid compensation status")
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultListPageSize
	}
	if pageSize > maxListPageSize {
		pageSize = maxListPageSize
	}
	countQuery := db.Model(&BillingCompensationTask{})
	if status != "" {
		countQuery = countQuery.Where("status = ?", status)
	}
	var total int64
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, err
	}
	listQuery := db.Model(&BillingCompensationTask{})
	if status != "" {
		listQuery = listQuery.Where("status = ?", status)
	}
	tasks := make([]BillingCompensationTask, 0)
	if err := listQuery.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return &CompensationTaskList{Items: tasks, Total: total, Page: page, PageSize: pageSize}, nil
}

func ConfirmCompensationTask(taskID int, amount int, notes string) error {
	if taskID <= 0 {
		return errors.New("invalid compensation task id")
	}
	if err := validateCompensationAmount(amount); err != nil {
		return err
	}
	db, err := requireMainDB()
	if err != nil {
		return err
	}
	result := db.Model(&BillingCompensationTask{}).
		Where("id = ? AND status IN ?", taskID, []string{
			CompensationStatusUnverifiedCandidate,
			CompensationStatusConfirmed,
			CompensationStatusFailed,
		}).
		Updates(map[string]any{
			"status":     CompensationStatusConfirmed,
			"amount":     amount,
			"notes":      strings.TrimSpace(notes),
			"updated_at": common.GetTimestamp(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("compensation task not found or cannot be modified in its current status")
	}
	return nil
}

func DismissCompensationTask(taskID int, notes string) error {
	if taskID <= 0 {
		return errors.New("invalid compensation task id")
	}
	db, err := requireMainDB()
	if err != nil {
		return err
	}
	updates := map[string]any{
		"status":     CompensationStatusDismissed,
		"updated_at": common.GetTimestamp(),
	}
	if trimmed := strings.TrimSpace(notes); trimmed != "" {
		updates["notes"] = trimmed
	}
	result := db.Model(&BillingCompensationTask{}).
		Where("id = ? AND status IN ?", taskID, []string{
			CompensationStatusUnverifiedCandidate,
			CompensationStatusConfirmed,
			CompensationStatusFailed,
		}).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("compensation task not found or cannot be modified in its current status")
	}
	return nil
}

func updateCompensationTaskStatus(db *gorm.DB, taskID int, fromStatus, toStatus string, updates map[string]any) error {
	updates["status"] = toStatus
	updates["updated_at"] = common.GetTimestamp()
	result := db.Model(&BillingCompensationTask{}).
		Where("id = ? AND status = ?", taskID, fromStatus).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("compensation task status changed concurrently")
	}
	return nil
}

// ExecuteCompensationTask atomically claims a confirmed task (confirmed ->
// executing), then credits the user's wallet through SettleWalletQuota outside
// the task transaction. The task is only marked executed after the wallet
// credit returns without error.
func ExecuteCompensationTask(taskID int, operatorID int, notes string) error {
	if taskID <= 0 {
		return errors.New("invalid compensation task id")
	}
	if common.BatchUpdateEnabled {
		return errors.New("compensation execution requires BATCH_UPDATE_ENABLED=false")
	}
	db, err := requireMainDB()
	if err != nil {
		return err
	}
	task, err := GetCompensationTask(taskID)
	if err != nil {
		return err
	}
	if err := validateCompensationAmount(task.Amount); err != nil {
		return err
	}
	if task.UserId <= 0 {
		return errors.New("compensation user is invalid")
	}
	if task.Status != CompensationStatusConfirmed {
		return fmt.Errorf("compensation task cannot be executed in status %q", task.Status)
	}
	claim := db.Model(&BillingCompensationTask{}).
		Where("id = ? AND status = ? AND amount = ?", taskID, CompensationStatusConfirmed, task.Amount).
		Updates(map[string]any{
			"status":     CompensationStatusExecuting,
			"last_error": "",
			"updated_at": common.GetTimestamp(),
		})
	if claim.Error != nil {
		return claim.Error
	}
	if claim.RowsAffected == 0 {
		return errors.New("compensation task is no longer executable")
	}

	settleErr := settleWalletQuota(task.UserId, -task.Amount, nil)
	if settleErr != nil {
		lastError := fmt.Sprintf("operator #%d: %s", operatorID, truncateErrorText(settleErr))
		if errors.Is(settleErr, model.ErrSettlementCommitUnknown) {
			if updateErr := updateCompensationTaskStatus(db, taskID, CompensationStatusExecuting, CompensationStatusUnknown, map[string]any{
				"last_error": lastError,
			}); updateErr != nil {
				return fmt.Errorf("%w; additionally failed to mark task unknown: %v", ErrCompensationSettlementUnknown, updateErr)
			}
			return fmt.Errorf("%w: %v", ErrCompensationSettlementUnknown, settleErr)
		}
		if updateErr := updateCompensationTaskStatus(db, taskID, CompensationStatusExecuting, CompensationStatusFailed, map[string]any{
			"last_error": lastError,
		}); updateErr != nil {
			return fmt.Errorf("compensation settlement failed: %v; additionally failed to mark task failed: %v", settleErr, updateErr)
		}
		return fmt.Errorf("compensation settlement failed: %w", settleErr)
	}

	now := common.GetTimestamp()
	successUpdates := map[string]any{
		"executed_at": now,
		"executed_by": operatorID,
		"last_error":  "",
	}
	if trimmed := strings.TrimSpace(notes); trimmed != "" {
		successUpdates["notes"] = trimmed
	}
	if err := updateCompensationTaskStatus(db, taskID, CompensationStatusExecuting, CompensationStatusExecuted, successUpdates); err != nil {
		return fmt.Errorf("wallet compensation was applied but marking task #%d executed failed; verify the wallet and task manually before any further action: %w", taskID, err)
	}
	if model.LOG_DB != nil {
		model.RecordLog(task.UserId, model.LogTypeSystem, common.NewMessage(
			"Billing compensation applied: {{amount}} wallet quota credited to user #{{user_id}} (request {{request_id}}, task #{{task_id}}, operator #{{operator_id}}). Only wallet quota was compensated; verify subscription and token usage separately.",
			map[string]any{
				"amount":      logger.FormatQuota(task.Amount),
				"user_id":     task.UserId,
				"request_id":  task.RequestId,
				"task_id":     task.Id,
				"operator_id": operatorID,
			},
		))
	}
	return nil
}
