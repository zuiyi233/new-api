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
	CompensationStatusPending   = "pending"
	CompensationStatusConfirmed = "confirmed"
	CompensationStatusExecuted  = "executed"
	CompensationStatusDismissed = "dismissed"
	CompensationStatusFailed    = "failed"

	BillingCompensationTaskTableName   = "ext_billing_compensation_tasks"
	compensationReasonUnsettledFailure = "upstream request failed without settlement or refund log"
	defaultListPageSize                = 20
	maxListPageSize                    = 100
)

var compensationStatuses = []string{
	CompensationStatusPending,
	CompensationStatusConfirmed,
	CompensationStatusExecuted,
	CompensationStatusDismissed,
	CompensationStatusFailed,
}

// BillingCompensationTask records one candidate request that failed upstream
// without a settlement or refund log. Amount starts at zero and must be set by
// an administrator before compensation can be executed.
type BillingCompensationTask struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	RequestId  string `json:"request_id" gorm:"type:varchar(128);not null;uniqueIndex"`
	UserId     int    `json:"user_id" gorm:"index;not null;default:0"`
	TokenId    int    `json:"token_id" gorm:"not null;default:0"`
	ErrorLogId int    `json:"error_log_id" gorm:"not null;default:0"`
	Status     string `json:"status" gorm:"type:varchar(16);index;not null;default:'pending'"`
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
		Where("id = ? AND status IN ?", taskID, []string{CompensationStatusPending, CompensationStatusConfirmed}).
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
		Where("id = ? AND status IN ?", taskID, []string{CompensationStatusPending, CompensationStatusConfirmed}).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("compensation task not found or cannot be modified in its current status")
	}
	return nil
}

func ExecuteCompensationTask(taskID int, operatorID int, notes string) error {
	if taskID <= 0 {
		return errors.New("invalid compensation task id")
	}
	db, err := requireMainDB()
	if err != nil {
		return err
	}
	var task BillingCompensationTask
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id = ?", taskID).Take(&task).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("compensation task not found")
			}
			return err
		}
		if err := validateCompensationAmount(task.Amount); err != nil {
			return err
		}
		if task.Status != CompensationStatusPending && task.Status != CompensationStatusConfirmed {
			return fmt.Errorf("compensation task cannot be executed in status %q", task.Status)
		}
		now := common.GetTimestamp()
		updates := map[string]any{
			"status":      CompensationStatusExecuted,
			"executed_at": now,
			"executed_by": operatorID,
			"updated_at":  now,
		}
		if trimmed := strings.TrimSpace(notes); trimmed != "" {
			updates["notes"] = trimmed
		}
		result := tx.Model(&BillingCompensationTask{}).
			Where("id = ? AND status IN ? AND amount > 0", taskID, []string{CompensationStatusPending, CompensationStatusConfirmed}).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("compensation task is no longer executable")
		}
		quotaResult := tx.Model(&model.User{}).
			Where("id = ? AND quota <= ?", task.UserId, common.MaxWalletQuota-task.Amount).
			Update("quota", gorm.Expr("quota + ?", task.Amount))
		if quotaResult.Error != nil {
			return quotaResult.Error
		}
		if quotaResult.RowsAffected == 0 {
			return errors.New("compensation user not found or wallet quota limit exceeded")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if common.RedisEnabled && common.RDB != nil && task.UserId > 0 {
		if err := common.RedisDelKey(fmt.Sprintf("user:%d", task.UserId)); err != nil {
			common.SysLog(common.LogText("billing guard: invalidate user cache failed (userId=%d): %s", task.UserId, err.Error()))
		}
	}
	if model.LOG_DB != nil {
		model.RecordLog(task.UserId, model.LogTypeSystem, common.NewMessage(
			"Billing compensation applied: {{amount}} (request {{request_id}}, task #{{task_id}})",
			map[string]any{
				"amount":     logger.FormatQuota(task.Amount),
				"request_id": task.RequestId,
				"task_id":    task.Id,
			},
		))
	}
	return nil
}
