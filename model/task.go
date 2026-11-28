package model

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"gorm.io/gorm"
)

type TaskStatus string

func (t TaskStatus) ToVideoStatus() string {
	var status string
	switch t {
	case TaskStatusNotStart, TaskStatusQueued, TaskStatusSubmitted:
		status = dto.VideoStatusQueued
	case TaskStatusInProgress:
		status = dto.VideoStatusInProgress
	case TaskStatusSuccess:
		status = dto.VideoStatusCompleted
	case TaskStatusFailure:
		status = dto.VideoStatusFailed
	default:
		status = dto.VideoStatusUnknown // Default fallback
	}
	return status
}

const (
	TaskStatusNotStart   TaskStatus = "NOT_START"
	TaskStatusSubmitted             = "SUBMITTED"
	TaskStatusQueued                = "QUEUED"
	TaskStatusInProgress            = "IN_PROGRESS"
	TaskStatusFailure               = "FAILURE"
	TaskStatusSuccess               = "SUCCESS"
	TaskStatusUnknown               = "UNKNOWN"
)

// TaskRefundLegacyCutoff separates tasks created before timeout refunds were
// introduced. Those legacy tasks are failed without an automatic refund.
const TaskRefundLegacyCutoff int64 = 1771718400 // 2026-02-22 00:00:00 UTC

// LOCAL-ADAPT: Billing settle compensation statuses for async task submit path
// (restored local-only model, required by service/task_billing_settle.go).
// Pre-consume already held funds/token; Settle applies delta = actual - preConsumed.
// Partial progress is recorded so retries never double-apply funding or token.
const (
	TaskBillingSettlePending     = "pending"      // need funding delta apply
	TaskBillingSettleFundingDone = "funding_done" // funding applied; need token delta
	TaskBillingSettleFinalizing  = "finalizing"   // receipts applied; need visible accounting
	TaskBillingSettleDone        = "done"
	TaskBillingSettleAbandoned   = "abandoned" // exceeded max attempts; needs ops
)

const (
	TaskBillingConsumeStatePending  = "pending"
	TaskBillingConsumeStateRecorded = "recorded"
	TaskBillingConsumeStateUnknown  = "unknown"
)

type Task struct {
	ID         int64                 `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt  int64                 `json:"created_at" gorm:"index"`
	UpdatedAt  int64                 `json:"updated_at"`
	TaskID     string                `json:"task_id" gorm:"type:varchar(191);index"` // 第三方id，不一定有/ song id\ Task id
	Platform   constant.TaskPlatform `json:"platform" gorm:"type:varchar(30);index"` // 平台
	UserId     int                   `json:"user_id" gorm:"index"`
	Group      string                `json:"group" gorm:"type:varchar(50)"` // 修正计费用
	ChannelId  int                   `json:"channel_id" gorm:"index"`
	Quota      int                   `json:"quota"`
	Action     string                `json:"action" gorm:"type:varchar(40);index"` // 任务类型, song, lyrics, description-mode
	Status     TaskStatus            `json:"status" gorm:"type:varchar(20);index"` // 任务状态
	FailReason string                `json:"fail_reason"`
	SubmitTime int64                 `json:"submit_time" gorm:"index"`
	StartTime  int64                 `json:"start_time" gorm:"index"`
	FinishTime int64                 `json:"finish_time" gorm:"index"`
	Progress   string                `json:"progress" gorm:"type:varchar(20);index"`
	Properties Properties            `json:"properties" gorm:"type:json"`
	Username   string                `json:"username,omitempty" gorm:"-"`
	// 禁止返回给用户，内部可能包含key等隐私信息
	PrivateData TaskPrivateData `json:"-" gorm:"column:private_data;type:json"`
	Data        json.RawMessage `json:"data" gorm:"type:json"`
	// LOCAL-ADAPT: Submit-time billing settle compensation (indexed columns;
	// source of truth for queries). Also mirrored into PrivateData for
	// dumps/backward compatibility.
	BillingSettleStatus   string `json:"billing_settle_status" gorm:"type:varchar(32);index;default:''"`
	BillingSettleNextAt   int64  `json:"billing_settle_next_at" gorm:"bigint;default:0;index"`
	BillingSettleAttempts int    `json:"billing_settle_attempts" gorm:"default:0"`
	BillingFundingApplied bool   `json:"billing_funding_applied" gorm:"default:false"`
	BillingSettleLastErr  string `json:"billing_settle_last_err" gorm:"type:text"`
	BillingPreConsumed    int    `json:"billing_pre_consumed" gorm:"default:0"`
	BillingSettleQuota    int    `json:"billing_settle_quota" gorm:"default:0"`
}

func (t *Task) SetData(data any) {
	b, _ := common.Marshal(data)
	t.Data = json.RawMessage(b)
}

func (t *Task) GetData(v any) error {
	return common.Unmarshal(t.Data, &v)
}

type Properties struct {
	Input             string `json:"input"`
	UpstreamModelName string `json:"upstream_model_name,omitempty"`
	OriginModelName   string `json:"origin_model_name,omitempty"`
}

func (m *Properties) Scan(val any) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		*m = Properties{}
		return nil
	}
	return common.Unmarshal(bytesValue, m)
}

func (m Properties) Value() (driver.Value, error) {
	if m == (Properties{}) {
		return nil, nil
	}
	// 必须返回 string 而非 []byte:PG simple protocol 下 []byte 按 bytea 编码,
	// 写 json 列会触发 SQLSTATE 22P02。
	b, err := common.Marshal(m)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

type TaskPrivateData struct {
	Key            string `json:"key,omitempty"`
	UpstreamTaskID string `json:"upstream_task_id,omitempty"` // 上游真实 task ID
	ResultURL      string `json:"result_url,omitempty"`       // 任务成功后的结果 URL（视频地址等）
	// Execution records safe, immutable request provenance. It lives next to
	// other private task state so public task DTOs cannot expose it by accident.
	Execution *TaskExecutionSnapshot `json:"execution,omitempty"`
	// 计费上下文：用于异步退款/差额结算（轮询阶段读取）
	BillingSource  string              `json:"billing_source,omitempty"`  // "wallet" 或 "subscription"
	SubscriptionId int                 `json:"subscription_id,omitempty"` // 订阅 ID，用于订阅退款
	TokenId        int                 `json:"token_id,omitempty"`        // 令牌 ID，用于令牌额度退款
	NodeName       string              `json:"node_name,omitempty"`       // 发起任务的节点名，轮询结算阶段据此归属日志而非最后查询节点
	BillingContext *TaskBillingContext `json:"billing_context,omitempty"` // 计费参数快照（用于轮询阶段重新计算）
	// ResponsesBackground records that the openai_responses create request
	// asked for background:true. Every task is durable and survives client
	// disconnect regardless; this only echoes the protocol-level request
	// attribute back on retrieval snapshots.
	ResponsesBackground bool `json:"responses_background,omitempty"`
	// PluginState is plugin-owned cross-round data. Unlike Task.Data it is
	// only replaced when a hook explicitly returns state.
	PluginState json.RawMessage `json:"plugin_state,omitempty"`
	// PollFailures counts consecutive unrecognized or transient poll outcomes.
	PollFailures int `json:"poll_failures,omitempty"`
	// ResultDiscarded marks an immediate result delivered inline by openai_image
	// or a route with retainResult: false. Retrieval treats the task as missing.
	ResultDiscarded bool `json:"result_discarded,omitempty"`
	// CredentialAccount is the account of the plugin credential that
	// submitted the task, which polls the task and fetches its content.
	CredentialAccount string `json:"credential_account,omitempty"`
	// RequestPlugins is set when a request plugin instance may report the
	// task: the task reports once, at its final state.
	RequestPlugins *TaskRequestPlugins `json:"request_plugins,omitempty"`
	// LOCAL-ADAPT: Submit-time settle compensation (when SettleBilling fails
	// after Insert). Mirrored with the indexed Task columns; writers set the
	// PrivateData side and Task.SyncBillingSettleFromPrivateData propagates it.
	BillingSettleStatus   string `json:"billing_settle_status,omitempty"`
	BillingPreConsumed    int    `json:"billing_pre_consumed,omitempty"`
	BillingSettleQuota    int    `json:"billing_settle_quota,omitempty"` // actual quota to settle to
	BillingSettleAttempts int    `json:"billing_settle_attempts,omitempty"`
	BillingSettleNextAt   int64  `json:"billing_settle_next_at,omitempty"`
	BillingSettleLastErr  string `json:"billing_settle_last_err,omitempty"`
	// BillingFundingApplied is true once the funding-side delta has been applied
	// (either by initial Settle or compensation). Survives abandoned status so
	// admin requeue does not double-apply funding.
	BillingFundingApplied bool `json:"billing_funding_applied,omitempty"`
	// Durable affiliate/token progress for submit-time compensation.
	BillingConsumeEventID string `json:"billing_consume_event_id,omitempty"`
	BillingConsumeState   string `json:"billing_consume_state,omitempty"`
	BillingTokenApplied   bool   `json:"billing_token_applied,omitempty"`
	// BillingLogRecorded and BillingUsageRecorded protect the observable
	// accounting phase from duplicate work after a crash or lease expiry.
	BillingLogRecorded   bool `json:"billing_log_recorded,omitempty"`
	BillingUsageRecorded bool `json:"billing_usage_recorded,omitempty"`
}

// TaskRequestPlugins is what the report of a task needs from its
// submission. The request id and path are in Execution; the model, group,
// user, channel and token are on the task.
type TaskRequestPlugins struct {
	// Instances are the ids of the report instances that matched.
	Instances   []string `json:"instances"`
	Format      string   `json:"format"`
	ChannelType int      `json:"channel_type,omitempty"`
	Attempt     int      `json:"attempt,omitempty"`
	Username    string   `json:"username,omitempty"`
	TokenName   string   `json:"token_name,omitempty"`
	// StartedAt is when the submission started, in Unix milliseconds.
	StartedAt int64 `json:"started_at"`
	// Request is the client body as a report shows it, inline media
	// replaced by references; null when it is not JSON or too large.
	Request json.RawMessage           `json:"request,omitempty"`
	Media   []jsplugin.TransformMedia `json:"media,omitempty"`
	// Record is the submission's public record.
	Record []commonRelay.RequestPluginRecord `json:"record,omitempty"`
}

type TaskExecutionSnapshot struct {
	RequestID   string              `json:"request_id,omitempty"`
	RequestPath string              `json:"request_path,omitempty"`
	TaskPlugin  *TaskPluginSnapshot `json:"task_plugin,omitempty"`
}

// TaskPluginSnapshot contains credential-free identity only. Plugin source,
// request/response payloads, and channel secrets must never be added here.
type TaskPluginSnapshot struct {
	Key        string                    `json:"key"`
	Name       string                    `json:"name"`
	Version    string                    `json:"version"`
	Author     *TaskPluginAuthorSnapshot `json:"author,omitempty"`
	APIVersion int                       `json:"api_version"`
	Generation uint64                    `json:"generation"`
}

type TaskPluginAuthorSnapshot struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

// TaskBillingContext 记录任务提交时的计费参数，以便轮询阶段可以重新计算额度。
type TaskBillingContext struct {
	ModelPrice      float64                      `json:"model_price,omitempty"`       // 模型单价
	GroupRatio      float64                      `json:"group_ratio,omitempty"`       // 分组倍率
	ModelRatio      float64                      `json:"model_ratio,omitempty"`       // 模型倍率
	OtherRatios     map[string]float64           `json:"other_ratios,omitempty"`      // 附加倍率（时长、分辨率等）
	OriginModelName string                       `json:"origin_model_name,omitempty"` // 模型名称，必须为OriginModelName
	PerCallBilling  bool                         `json:"per_call_billing,omitempty"`  // 按次计费：跳过轮询阶段的差额结算
	TieredSnapshot  *billingexpr.BillingSnapshot `json:"tiered_snapshot,omitempty"`
}

// ResultRetrievable reports whether retrieval surfaces (native query routes,
// protocol retrieve endpoints, artifact projection) may serve this task.
func (t *Task) ResultRetrievable() bool {
	return !t.PrivateData.ResultDiscarded
}

// GetUpstreamTaskID 获取上游真实 task ID（用于与 provider 通信）
// 旧数据没有 UpstreamTaskID 时，TaskID 本身就是上游 ID
func (t *Task) GetUpstreamTaskID() string {
	if t.PrivateData.UpstreamTaskID != "" {
		return t.PrivateData.UpstreamTaskID
	}
	return t.TaskID
}

// GetResultURL 获取任务结果 URL（视频地址等）
// 新数据存在 PrivateData.ResultURL 中；旧数据回退到 FailReason（历史兼容）
func (t *Task) GetResultURL() string {
	if t.PrivateData.ResultURL != "" {
		return t.PrivateData.ResultURL
	}
	return t.FailReason
}

// GenerateTaskID 生成对外暴露的 task_xxxx 格式 ID
func GenerateTaskID() string {
	key, _ := common.GenerateRandomCharsKey(32)
	return "task_" + key
}

func (p *TaskPrivateData) Scan(val any) error {
	bytesValue := jsonScanBytes(val)
	if len(bytesValue) == 0 {
		return nil
	}
	return common.Unmarshal(bytesValue, p)
}

func (p TaskPrivateData) Value() (driver.Value, error) {
	if p.ResultDiscarded {
		// A plugin can return the inline image itself as the result URL.
		// The submit presenter and report still have the in-memory result.
		p.ResultURL = ""
	}
	if p.Key == "" && p.UpstreamTaskID == "" && p.ResultURL == "" &&
		p.Execution == nil && p.BillingSource == "" && p.SubscriptionId == 0 &&
		p.TokenId == 0 && p.NodeName == "" && p.BillingContext == nil &&
		!p.ResponsesBackground && len(p.PluginState) == 0 && p.PollFailures == 0 &&
		!p.ResultDiscarded && p.RequestPlugins == nil &&
		// LOCAL-ADAPT: settle-subset-only mutations (e.g. MarkTaskBillingSettleOutcome
		// writing only the submit-time compensation fields) must still persist the
		// PrivateData JSON column; otherwise Value() short-circuits to nil and GORM
		// silently drops the write of those settler-only fields.
		p.BillingSettleStatus == "" && p.BillingPreConsumed == 0 &&
		p.BillingSettleQuota == 0 && p.BillingSettleAttempts == 0 &&
		p.BillingSettleNextAt == 0 && p.BillingSettleLastErr == "" &&
		!p.BillingFundingApplied && p.BillingConsumeEventID == "" &&
		p.BillingConsumeState == "" && !p.BillingTokenApplied &&
		!p.BillingLogRecorded && !p.BillingUsageRecorded {
		return nil, nil
	}
	// 同 Properties.Value:string 避免 PG simple protocol 的 bytea 编码。
	b, err := common.Marshal(p)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// SyncTaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type SyncTaskQueryParams struct {
	Platform       constant.TaskPlatform
	ChannelID      string
	TaskID         string
	UserID         string
	Action         string
	Status         string
	StartTimestamp int64
	EndTimestamp   int64
	UserIDs        []int
}

func InitTask(platform constant.TaskPlatform, relayInfo *commonRelay.RelayInfo) *Task {
	properties := Properties{}
	privateData := TaskPrivateData{}
	if relayInfo != nil && relayInfo.ChannelMeta != nil {
		// A New API channel may rotate between several gateway tokens, so the
		// task keeps the key that submitted it and polls with the same identity.
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeGemini ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeVertexAi ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeNewAPI {
			privateData.Key = relayInfo.ChannelMeta.ApiKey
		}
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeTaskPlugin {
			if credential, ok := jsplugin.ParseCredential(relayInfo.ChannelMeta.ApiKey); ok {
				privateData.CredentialAccount = credential.AccountID
			}
		}
		if relayInfo.UpstreamModelName != "" {
			properties.UpstreamModelName = relayInfo.UpstreamModelName
		}
		if relayInfo.OriginModelName != "" {
			properties.OriginModelName = relayInfo.OriginModelName
		}
	}

	// 使用预生成的公开 ID（如果有），否则新生成
	taskID := ""
	if relayInfo.TaskRelayInfo != nil && relayInfo.TaskRelayInfo.PublicTaskID != "" {
		taskID = relayInfo.TaskRelayInfo.PublicTaskID
	} else {
		taskID = GenerateTaskID()
	}

	t := &Task{
		TaskID:      taskID,
		UserId:      relayInfo.UserId,
		Group:       relayInfo.UsingGroup,
		SubmitTime:  time.Now().Unix(),
		Status:      TaskStatusNotStart,
		Progress:    "0%",
		ChannelId:   relayInfo.ChannelId,
		Platform:    platform,
		Properties:  properties,
		PrivateData: privateData,
	}
	return t
}

func TaskGetAllUserTask(userId int, startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB.Where("user_id = ?", userId)

	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	// Task lists never render the persisted upstream snapshot; the dashboard
	// loads media through the artifacts endpoint instead.
	err = query.Omit("channel_id", "data").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func TaskGetAllTasks(startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Omit("data").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetTimedOutUnfinishedTasks(cutoffUnix int64, limit int) []*Task {
	var tasks []*Task
	err := DB.Where("status NOT IN ?", []string{TaskStatusFailure, TaskStatusSuccess}).
		Where("submit_time < ?", cutoffUnix).
		Order("submit_time").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

func GetAllUnFinishSyncTasks(limit int) []*Task {
	var tasks []*Task
	var err error
	// Upstream progress can reach 100% before the task enters a terminal state.
	err = DB.Where("status != ?", TaskStatusFailure).Where("status != ?", TaskStatusSuccess).Limit(limit).Order("id").Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// HasUnfinishedSyncTasks reports whether at least one async (Suno/video) task is
// still in progress. It is a cheap existence check (LIMIT 1) used to decide
// whether the async_task_poll system task needs to run; when no task is pending
// the scheduler skips creating a row entirely.
func HasUnfinishedSyncTasks() bool {
	var id int64
	err := DB.Model(&Task{}).
		Where("status != ?", TaskStatusFailure).
		Where("status != ?", TaskStatusSuccess).
		Limit(1).
		Pluck("id", &id).Error
	return err == nil && id != 0
}

func GetByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

// GetUniqueByOnlyTaskId resolves a public task identifier only when exactly one
// row owns it. Historical task identifiers were not globally unique, so
// capability-based reads must fail closed instead of selecting an arbitrary
// tenant's row.
func GetUniqueByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var tasks []*Task
	if err := DB.Where("task_id = ?", taskId).Order("id").Limit(2).Find(&tasks).Error; err != nil {
		return nil, false, err
	}
	if len(tasks) != 1 {
		return nil, false, nil
	}
	return tasks[0], true, nil
}

func GetByTaskId(userId int, taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("user_id = ? and task_id = ?", userId, taskId).
		First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskIdsForPlatforms(userID int, platforms []constant.TaskPlatform, taskIDs []string) ([]*Task, error) {
	if len(platforms) == 0 || len(taskIDs) == 0 {
		return nil, nil
	}
	var tasks []*Task
	err := DB.
		Where("user_id = ? AND platform IN ? AND task_id IN ?", userID, platforms, taskIDs).
		Find(&tasks).Error
	if err != nil {
		return nil, err
	}
	return tasks, nil
}

// GetTaskForProtocolObservation reloads one public task through the ownership
// boundary used by long-lived plugin protocol observers. A missing task,
// foreign user, and wrong plugin platform are deliberately indistinguishable.
func GetTaskForProtocolObservation(ctx context.Context, userID int, platform constant.TaskPlatform, taskID string) (*Task, bool, error) {
	if taskID == "" {
		return nil, false, nil
	}
	var task Task
	err := DB.WithContext(ctx).
		Where("user_id = ? AND platform = ? AND task_id = ?", userID, platform, taskID).
		First(&task).Error
	exists, err := RecordExist(err)
	if err != nil || !exists {
		return nil, exists, err
	}
	return &task, true, nil
}

func (Task *Task) Insert() error {
	return Task.InsertWithContext(context.Background())
}

// InsertWithContext creates the row. omitColumns are left out of the INSERT
// (for example "data" when the submit route discards the upstream snapshot)
// while the in-memory task keeps its values for presentation.
func (Task *Task) InsertWithContext(ctx context.Context, omitColumns ...string) error {
	// LOCAL-ADAPT: keep indexed settle columns in sync when writers only set
	// the PrivateData mirror.
	Task.SyncBillingSettleFromPrivateData()
	tx := DB.WithContext(ctx)
	if len(omitColumns) > 0 {
		tx = tx.Omit(omitColumns...)
	}
	return tx.Create(Task).Error
}

type taskSnapshot struct {
	Status       TaskStatus
	Progress     string
	StartTime    int64
	FinishTime   int64
	FailReason   string
	ResultURL    string
	Data         json.RawMessage
	PluginState  json.RawMessage
	PollFailures int
}

func (s taskSnapshot) Equal(other taskSnapshot) bool {
	return s.Status == other.Status &&
		s.Progress == other.Progress &&
		s.StartTime == other.StartTime &&
		s.FinishTime == other.FinishTime &&
		s.FailReason == other.FailReason &&
		s.ResultURL == other.ResultURL &&
		bytes.Equal(s.Data, other.Data) &&
		bytes.Equal(s.PluginState, other.PluginState) &&
		s.PollFailures == other.PollFailures
}

func (t *Task) Snapshot() taskSnapshot {
	return taskSnapshot{
		Status:       t.Status,
		Progress:     t.Progress,
		StartTime:    t.StartTime,
		FinishTime:   t.FinishTime,
		FailReason:   t.FailReason,
		ResultURL:    t.PrivateData.ResultURL,
		Data:         t.Data,
		PluginState:  t.PrivateData.PluginState,
		PollFailures: t.PrivateData.PollFailures,
	}
}

func (Task *Task) Update() error {
	// LOCAL-ADAPT: keep indexed settle columns in sync when writers set the
	// PrivateData mirror.
	Task.SyncBillingSettleFromPrivateData()
	var err error
	err = DB.Save(Task).Error
	return err
}

// LOCAL-ADAPT: SyncBillingSettleFromPrivateData copies settle fields from
// PrivateData onto indexed columns so list/count/CAS use columns. Call before
// Save when writers set PrivateData only.
func (t *Task) SyncBillingSettleFromPrivateData() {
	if t == nil {
		return
	}
	pd := t.PrivateData
	// Prefer PrivateData when it carries a settle status (writers always set it there).
	if pd.BillingSettleStatus != "" || pd.BillingSettleAttempts > 0 || pd.BillingSettleQuota > 0 ||
		pd.BillingPreConsumed > 0 || pd.BillingFundingApplied || pd.BillingSettleLastErr != "" ||
		pd.BillingSettleNextAt > 0 || pd.BillingLogRecorded || pd.BillingUsageRecorded {
		t.BillingSettleStatus = pd.BillingSettleStatus
		t.BillingSettleNextAt = pd.BillingSettleNextAt
		t.BillingSettleAttempts = pd.BillingSettleAttempts
		t.BillingFundingApplied = pd.BillingFundingApplied
		t.BillingSettleLastErr = pd.BillingSettleLastErr
		t.BillingPreConsumed = pd.BillingPreConsumed
		t.BillingSettleQuota = pd.BillingSettleQuota
	}
	// Keep PrivateData mirror in sync with columns (column may be set directly).
	t.PrivateData.BillingSettleStatus = t.BillingSettleStatus
	t.PrivateData.BillingSettleNextAt = t.BillingSettleNextAt
	t.PrivateData.BillingSettleAttempts = t.BillingSettleAttempts
	t.PrivateData.BillingFundingApplied = t.BillingFundingApplied
	t.PrivateData.BillingSettleLastErr = t.BillingSettleLastErr
	t.PrivateData.BillingPreConsumed = t.BillingPreConsumed
	t.PrivateData.BillingSettleQuota = t.BillingSettleQuota
}

// LOCAL-ADAPT: EffectiveBillingSettleStatus prefers indexed column, falls back
// to PrivateData (legacy rows).
func (t *Task) EffectiveBillingSettleStatus() string {
	if t == nil {
		return ""
	}
	if t.BillingSettleStatus != "" {
		return t.BillingSettleStatus
	}
	return t.PrivateData.BillingSettleStatus
}

// LOCAL-ADAPT: EffectiveBillingFundingApplied prefers column, then PrivateData.
func (t *Task) EffectiveBillingFundingApplied() bool {
	if t == nil {
		return false
	}
	if t.BillingFundingApplied {
		return true
	}
	return t.PrivateData.BillingFundingApplied
}

func (t *Task) UpdateQuota() error {
	return DB.Model(t).Update("quota", t.Quota).Error
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus. MySQL commonly
// reports changed rows rather than matched rows, so a same-value no-op update
// can also return false even when the status predicate still matched.
//
// Uses Model().Select("*").Updates() instead of Save() because GORM's Save
// falls back to INSERT ON CONFLICT when the WHERE-guarded UPDATE matches
// zero rows, which silently bypasses the CAS guard.
func (t *Task) UpdateWithStatus(fromStatus TaskStatus) (bool, error) {
	result := DB.Model(t).Where("status = ?", fromStatus).Select("*").Updates(t)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// TaskBulkUpdateByID performs an unconditional bulk UPDATE by primary key IDs.
// WARNING: This function has NO CAS (Compare-And-Swap) guard — it will overwrite
// any concurrent status changes. DO NOT use in billing/quota lifecycle flows
// (e.g., timeout, success, failure transitions that trigger refunds or settlements).
// For status transitions that involve billing, use Task.UpdateWithStatus() instead.
func TaskBulkUpdateByID(ids []int64, params map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("id in (?)", ids).
		Updates(params).Error
}

type TaskQuotaUsage struct {
	Mode  string  `json:"mode"`
	Count float64 `json:"count"`
}

// TaskCountAllTasks returns total tasks that match the given query params (admin usage)
func TaskCountAllTasks(queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// TaskCountAllUserTask returns total tasks for given user
func TaskCountAllUserTask(userId int, queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{}).Where("user_id = ?", userId)
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
func (t *Task) ToOpenAIVideo() *dto.OpenAIVideo {
	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = t.TaskID
	openAIVideo.Status = t.Status.ToVideoStatus()
	openAIVideo.Model = t.Properties.OriginModelName
	openAIVideo.SetProgressStr(t.Progress)
	openAIVideo.CreatedAt = t.CreatedAt
	if t.Status == TaskStatusSuccess {
		if t.FinishTime != 0 {
			openAIVideo.CompletedAt = t.FinishTime
		} else {
			openAIVideo.CompletedAt = t.UpdatedAt
		}
	}
	return openAIVideo
}

// LOCAL-ADAPT: 以下为本地独有 task 提交期计费补偿查询/租约/用量函数
// (restored local-only, required by service/task_billing_settle.go)。

// ListTasksByBillingSettleStatusPaged lists by indexed columns with true COUNT + OFFSET/LIMIT.
// dueOnly: only rows with billing_settle_next_at = 0 OR billing_settle_next_at <= now (claimable).
func ListTasksByBillingSettleStatusPaged(statuses []string, createdAfter int64, offset, limit int, dueOnly bool) ([]*Task, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	if len(statuses) == 0 {
		return nil, 0, nil
	}
	q := DB.Model(&Task{}).Where("billing_settle_status IN ?", statuses)
	if createdAfter > 0 {
		q = q.Where("created_at >= ?", createdAfter)
	}
	if dueOnly {
		now := time.Now().Unix()
		q = q.Where("billing_settle_next_at = 0 OR billing_settle_next_at <= ?", now)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var tasks []*Task
	if err := q.Order("id desc").Offset(offset).Limit(limit).Find(&tasks).Error; err != nil {
		return nil, 0, err
	}
	return tasks, total, nil
}

// ListTasksNeedingBillingSettle returns tasks due for compensation, including
// finalizing rows whose durable funding/token receipts already exist.
func ListTasksNeedingBillingSettle(limit int, createdAfter int64) ([]*Task, error) {
	tasks, _, err := ListTasksByBillingSettleStatusPaged(
		[]string{TaskBillingSettlePending, TaskBillingSettleFundingDone, TaskBillingSettleFinalizing},
		createdAfter, 0, limit, true, /* dueOnly: next_at <= now or 0 */
	)
	return tasks, err
}

// ListTasksBillingSettleAbandoned returns abandoned tasks (no due filter).
func ListTasksBillingSettleAbandoned(limit int, createdAfter int64) ([]*Task, error) {
	tasks, _, err := ListTasksByBillingSettleStatusPaged(
		[]string{TaskBillingSettleAbandoned},
		createdAfter, 0, limit, false,
	)
	return tasks, err
}

// CountTasksByBillingSettleStatus counts by indexed column (true SQL COUNT).
func CountTasksByBillingSettleStatus(createdAfter int64, statuses ...string) (int, error) {
	if len(statuses) == 0 {
		return 0, nil
	}
	q := DB.Model(&Task{}).Where("billing_settle_status IN ?", statuses)
	if createdAfter > 0 {
		q = q.Where("created_at >= ?", createdAfter)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return 0, err
	}
	return int(total), nil
}

// ClaimTaskBillingSettleLease atomically claims a pending/funding_done/finalizing task.
// Returns true if this caller won the lease.
func ClaimTaskBillingSettleLease(id int64, claimUntil int64, now int64) (bool, error) {
	if id <= 0 {
		return false, errors.New("invalid task id")
	}
	result := DB.Model(&Task{}).
		Where(
			"id = ? AND billing_settle_status IN ? AND (billing_settle_next_at = 0 OR billing_settle_next_at <= ?)",
			id,
			[]string{TaskBillingSettlePending, TaskBillingSettleFundingDone, TaskBillingSettleFinalizing},
			now,
		).
		Updates(map[string]interface{}{
			"billing_settle_next_at": claimUntil,
			"updated_at":             now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ApplyTaskBillingUsageOnce applies the visible user/channel usage counters and
// records the result on the task in one transaction. The normal usage helpers
// intentionally remain asynchronous, but compensation cannot mark a task done
// until these writes have a durable, retryable outcome. quota may be negative
// for refunds (used_quota decrements, request count untouched); the task-row
// BillingUsageRecorded flag and row lock make a retry a no-op, so a refunded
// usage cannot be decremented twice.
func ApplyTaskBillingUsageOnce(task *Task, quota int) error {
	if task == nil {
		return errors.New("task is nil")
	}
	if task.ID <= 0 {
		return errors.New("task billing usage requires a persisted task")
	}
	if quota > common.MaxQuota || quota < -common.MaxQuota {
		return fmt.Errorf("task billing usage quota is outside bounds: %d", quota)
	}

	return DB.Transaction(func(tx *gorm.DB) error {
		var current Task
		if err := lockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return fmt.Errorf("load task billing usage receipt: %w", err)
		}
		if current.PrivateData.BillingUsageRecorded {
			*task = current
			return nil
		}

		if quota > 0 {
			if current.UserId <= 0 {
				return errors.New("task billing usage user id is missing")
			}
			var user User
			if err := lockForUpdate(tx).Where("id = ?", current.UserId).First(&user).Error; err != nil {
				return fmt.Errorf("load task billing user usage: %w", err)
			}
			if user.UsedQuota < 0 || user.UsedQuota > common.MaxQuota-quota {
				return fmt.Errorf("task billing user %d used quota would exceed bounds: %d + %d", user.Id, user.UsedQuota, quota)
			}
			if user.RequestCount >= common.MaxQuota {
				return fmt.Errorf("task billing user %d request count is at its limit", user.Id)
			}
			user.UsedQuota += quota
			user.RequestCount++
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]interface{}{
				"used_quota":    user.UsedQuota,
				"request_count": user.RequestCount,
			}).Error; err != nil {
				return fmt.Errorf("update task billing user usage: %w", err)
			}

			if current.ChannelId > 0 {
				var channel Channel
				if err := lockForUpdate(tx).Where("id = ?", current.ChannelId).First(&channel).Error; err != nil {
					return fmt.Errorf("load task billing channel usage: %w", err)
				}
				if channel.UsedQuota < 0 || channel.UsedQuota > math.MaxInt64-int64(quota) {
					return fmt.Errorf("task billing channel %d used quota would exceed bounds: %d + %d", channel.Id, channel.UsedQuota, quota)
				}
				channel.UsedQuota += int64(quota)
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).
					Update("used_quota", channel.UsedQuota).Error; err != nil {
					return fmt.Errorf("update task billing channel usage: %w", err)
				}
			}
		} else if quota < 0 {
			// Refund direction: restore usage counters without touching request count.
			if current.UserId <= 0 {
				return errors.New("task billing usage user id is missing")
			}
			refund := -quota
			var user User
			if err := lockForUpdate(tx).Where("id = ?", current.UserId).First(&user).Error; err != nil {
				return fmt.Errorf("load task billing user usage: %w", err)
			}
			if user.UsedQuota < refund {
				return fmt.Errorf("task billing user %d used quota would go negative: %d - %d", user.Id, user.UsedQuota, refund)
			}
			if err := tx.Model(&User{}).Where("id = ?", user.Id).
				Update("used_quota", gorm.Expr("used_quota - ?", refund)).Error; err != nil {
				return fmt.Errorf("update task billing user usage: %w", err)
			}

			if current.ChannelId > 0 {
				var channel Channel
				if err := lockForUpdate(tx).Where("id = ?", current.ChannelId).First(&channel).Error; err != nil {
					return fmt.Errorf("load task billing channel usage: %w", err)
				}
				if channel.UsedQuota < int64(refund) {
					return fmt.Errorf("task billing channel %d used quota would go negative: %d - %d", channel.Id, channel.UsedQuota, refund)
				}
				if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).
					Update("used_quota", gorm.Expr("used_quota - ?", refund)).Error; err != nil {
					return fmt.Errorf("update task billing channel usage: %w", err)
				}
			}
		}

		current.PrivateData.BillingUsageRecorded = true
		current.UpdatedAt = time.Now().Unix()
		if err := tx.Model(&Task{}).Where("id = ?", current.ID).Updates(map[string]interface{}{
			"private_data": current.PrivateData,
			"updated_at":   current.UpdatedAt,
		}).Error; err != nil {
			return fmt.Errorf("persist task billing usage receipt: %w", err)
		}
		*task = current
		return nil
	})
}

// GetTaskByID loads a task by primary key.
func GetTaskByID(id int64) (*Task, error) {
	if id <= 0 {
		return nil, errors.New("invalid task id")
	}
	var task Task
	if err := DB.First(&task, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	return &task, nil
}

// LOCAL-ADAPT: BackfillTaskBillingSettleColumns copies legacy PrivateData-only
// settle fields onto the indexed columns introduced for query/CAS paths.
func BackfillTaskBillingSettleColumns(batchSize int) (updated int, err error) {
	if batchSize <= 0 {
		batchSize = 200
	}
	var lastID int64
	for {
		var tasks []Task
		q := DB.Model(&Task{}).
			Where("(billing_settle_status = '' OR billing_settle_status IS NULL) AND id > ?", lastID).
			Order("id asc").
			Limit(batchSize)
		if err = q.Find(&tasks).Error; err != nil {
			return updated, err
		}
		if len(tasks) == 0 {
			return updated, nil
		}
		for i := range tasks {
			t := &tasks[i]
			lastID = t.ID
			st := t.PrivateData.BillingSettleStatus
			if st == "" {
				continue
			}
			t.SyncBillingSettleFromPrivateData()
			if err = DB.Model(t).Select(
				"billing_settle_status", "billing_settle_next_at", "billing_settle_attempts",
				"billing_funding_applied", "billing_settle_last_err", "billing_pre_consumed",
				"billing_settle_quota", "private_data", "updated_at",
			).Updates(t).Error; err != nil {
				return updated, err
			}
			updated++
		}
	}
}
