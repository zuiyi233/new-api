// LOCAL-ONLY: logqueue 聊天日志本地表（2026-09-10)
package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

type ChatLog struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	RequestId string `json:"request_id" gorm:"type:varchar(64);index"`
	CreatedAt int64  `json:"created_at" gorm:"index"`

	// user/token info
	UserId    int    `json:"user_id" gorm:"index"`
	TokenId   int    `json:"token_id" gorm:"index"`
	TokenName string `json:"token_name" gorm:"type:varchar(128)"`
	Group     string `json:"group" gorm:"column:group;type:varchar(64);index"`

	// model routing
	OriginModel   string `json:"origin_model" gorm:"type:varchar(128);index"`
	UpstreamModel string `json:"upstream_model" gorm:"type:varchar(128)"`

	// channel info
	ChannelId   int    `json:"channel_id" gorm:"index"`
	ChannelName string `json:"channel_name" gorm:"type:varchar(128)"`
	ChannelType int    `json:"channel_type"`

	// request lifecycle
	IsStream        bool   `json:"is_stream"`
	RetryCount      int    `json:"retry_count"`
	UsedChannels    string `json:"used_channels" gorm:"type:varchar(512)"`
	ConversionChain string `json:"conversion_chain" gorm:"type:varchar(256)"`
	RelayFormat     string `json:"relay_format" gorm:"type:varchar(32)"`

	// content
	RequestBody  string `json:"request_body" gorm:"type:text"`
	ResponseBody string `json:"response_body" gorm:"type:text"`

	// timing
	LatencyMs int64 `json:"latency_ms"`
}

func (ChatLog) TableName() string {
	return "chat_logs"
}

const (
	defaultChatLogMaxBodySize = 4 * 1024 * 1024 // 4MB, below MySQL MEDIUMTEXT 16MB limit
	chatLogTruncSuffix        = "...[truncated]"
)

var (
	chatLogEnabled     bool
	chatLogJSONLDir    string
	chatLogMaxBodySize = defaultChatLogMaxBodySize
	jsonlMu            sync.Mutex

	chatLogChannels           sync.Map // channel_id -> bool
	chatLogGroups             sync.Map // group_name -> bool
	chatLogChannelFilterCount atomic.Int64
	chatLogGroupFilterCount   atomic.Int64
)

func InitChatLog() {
	chatLogEnabled = os.Getenv("CHAT_LOG_ENABLED") == "true"
	chatLogJSONLDir = os.Getenv("CHAT_LOG_JSONL_DIR")
	if chatLogJSONLDir == "" {
		chatLogJSONLDir = "./chat_logs"
	}
	chatLogMaxBodySize = getChatLogMaxBodySize()
	if chatLogEnabled {
		if err := os.MkdirAll(chatLogJSONLDir, 0755); err != nil {
			common.SysError("failed to create chat log dir: " + err.Error())
		}
		loadChatLogFiltersFromDB()
	}
}

func getChatLogMaxBodySize() int {
	value := strings.TrimSpace(os.Getenv("CHAT_LOG_MAX_BODY_BYTES"))
	if value == "" {
		return defaultChatLogMaxBodySize
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		common.SysError("invalid CHAT_LOG_MAX_BODY_BYTES, use default")
		return defaultChatLogMaxBodySize
	}
	return parsed
}

func loadChatLogFiltersFromDB() {
	common.OptionMapRWMutex.RLock()
	channelsStr := common.OptionMap["ChatLogChannels"]
	groupsStr := common.OptionMap["ChatLogGroups"]
	common.OptionMapRWMutex.RUnlock()

	if channelsStr != "" {
		var channels []int
		if err := common.UnmarshalJsonStr(channelsStr, &channels); err == nil {
			for _, ch := range channels {
				SetChatLogChannel(ch, true)
			}
		}
	}
	if groupsStr != "" {
		var groups []string
		if err := common.UnmarshalJsonStr(groupsStr, &groups); err == nil {
			for _, g := range groups {
				SetChatLogGroup(g, true)
			}
		}
	}
}

func IsChatLogEnabled() bool {
	return chatLogEnabled
}

func SetChatLogChannel(channelId int, enabled bool) {
	if enabled {
		if _, loaded := chatLogChannels.LoadOrStore(channelId, true); !loaded {
			chatLogChannelFilterCount.Add(1)
		}
	} else {
		if _, loaded := chatLogChannels.LoadAndDelete(channelId); loaded {
			chatLogChannelFilterCount.Add(-1)
		}
	}
}

func SetChatLogGroup(group string, enabled bool) {
	group = strings.TrimSpace(group)
	if group == "" {
		return
	}
	if enabled {
		if _, loaded := chatLogGroups.LoadOrStore(group, true); !loaded {
			chatLogGroupFilterCount.Add(1)
		}
	} else {
		if _, loaded := chatLogGroups.LoadAndDelete(group); loaded {
			chatLogGroupFilterCount.Add(-1)
		}
	}
}

func UpdateChatLogGroups(value string) error {
	groups, err := parseLogGroupsJSON(value)
	if err != nil {
		return fmt.Errorf("parse chat log groups: %w", err)
	}
	chatLogGroups.Range(func(key, _ interface{}) bool {
		chatLogGroups.Delete(key)
		return true
	})
	chatLogGroupFilterCount.Store(0)
	for _, group := range groups {
		SetChatLogGroup(group, true)
	}
	normalized, err := common.Marshal(groups)
	if err != nil {
		return fmt.Errorf("marshal chat log groups: %w", err)
	}
	common.OptionMap["ChatLogGroups"] = string(normalized)
	return nil
}

func ShouldRecordChatLog(channelId int, group string) bool {
	if !chatLogEnabled {
		return false
	}
	// if no specific channels/groups configured, log everything
	hasChannelFilter := chatLogChannelFilterCount.Load() > 0
	hasGroupFilter := chatLogGroupFilterCount.Load() > 0

	if !hasChannelFilter && !hasGroupFilter {
		return true
	}

	if hasChannelFilter {
		if _, ok := chatLogChannels.Load(channelId); ok {
			return true
		}
	}
	if hasGroupFilter {
		if _, ok := chatLogGroups.Load(group); ok {
			return true
		}
	}

	return false
}

type ChatLogParams struct {
	RequestId       string
	UserId          int
	TokenId         int
	TokenName       string
	Group           string
	OriginModel     string
	UpstreamModel   string
	ChannelId       int
	ChannelName     string
	ChannelType     int
	IsStream        bool
	RetryCount      int
	UsedChannels    string
	ConversionChain string
	RelayFormat     string
	RequestBody     string
	ResponseBody    string
	LatencyMs       int64
}

func RecordChatLog(params ChatLogParams) {
	if !ShouldRecordChatLog(params.ChannelId, params.Group) {
		return
	}

	requestId := params.RequestId
	logDB := LOG_DB
	jsonlDir := chatLogJSONLDir

	enqueueLogWrite(logWriteKindChat, func() {
		reqBody := sanitizeChatLogBody(params.RequestBody)
		respBody := sanitizeChatLogBody(params.ResponseBody)

		chatLog := &ChatLog{
			RequestId:       requestId,
			CreatedAt:       common.GetTimestamp(),
			UserId:          params.UserId,
			TokenId:         params.TokenId,
			TokenName:       params.TokenName,
			Group:           params.Group,
			OriginModel:     params.OriginModel,
			UpstreamModel:   params.UpstreamModel,
			ChannelId:       params.ChannelId,
			ChannelName:     params.ChannelName,
			ChannelType:     params.ChannelType,
			IsStream:        params.IsStream,
			RetryCount:      params.RetryCount,
			UsedChannels:    params.UsedChannels,
			ConversionChain: params.ConversionChain,
			RelayFormat:     params.RelayFormat,
			RequestBody:     reqBody,
			ResponseBody:    respBody,
			LatencyMs:       params.LatencyMs,
		}

		if err := logDB.Create(chatLog).Error; err != nil {
			common.SysError("failed to save chat log to db: " + err.Error())
		}

		writeChatLogJSONL(chatLog, jsonlDir)
	})
}

func sanitizeChatLogBody(body string) string {
	if body == "" {
		return ""
	}
	body = strings.ToValidUTF8(body, "")
	if chatLogMaxBodySize == 0 || len(body) <= chatLogMaxBodySize {
		return body
	}
	if chatLogMaxBodySize <= len(chatLogTruncSuffix) {
		return chatLogTruncSuffix[:chatLogMaxBodySize]
	}
	limit := chatLogMaxBodySize - len(chatLogTruncSuffix)
	for limit > 0 && !utf8.ValidString(body[:limit]) {
		limit--
	}
	return body[:limit] + chatLogTruncSuffix
}

func writeChatLogJSONL(chatLog *ChatLog, jsonlDir string) {
	dateStr := time.Unix(chatLog.CreatedAt, 0).Format("2006-01-02")
	filename := filepath.Join(jsonlDir, fmt.Sprintf("chat_%s.jsonl", dateStr))

	line, err := common.Marshal(chatLog)
	if err != nil {
		common.SysError("failed to marshal chat log: " + err.Error())
		return
	}
	line = append(line, '\n')

	jsonlMu.Lock()
	defer jsonlMu.Unlock()

	f, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		common.SysError("failed to open chat log file: " + err.Error())
		return
	}
	defer f.Close()

	if _, err := f.Write(line); err != nil {
		common.SysError("failed to write chat log: " + err.Error())
	}
}

func GetChatLogs(page, pageSize, channelId int, group, modelName string) ([]*ChatLog, int64, error) {
	var logs []*ChatLog
	var total int64

	query := LOG_DB.Model(&ChatLog{})
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	if group != "" {
		query = query.Where(logGroupCol+" = ?", group)
	}
	if modelName != "" {
		query = query.Where("origin_model = ?", modelName)
	}

	query.Count(&total)

	offset := (page - 1) * pageSize
	err := query.Order("id desc").Offset(offset).Limit(pageSize).Find(&logs).Error
	return logs, total, err
}

func UpdateChatLogFilters(channels []int, groups []string) error {
	chatLogChannels.Range(func(key, _ interface{}) bool {
		chatLogChannels.Delete(key)
		return true
	})
	chatLogGroups.Range(func(key, _ interface{}) bool {
		chatLogGroups.Delete(key)
		return true
	})
	chatLogChannelFilterCount.Store(0)
	chatLogGroupFilterCount.Store(0)

	for _, ch := range channels {
		SetChatLogChannel(ch, true)
	}
	for _, g := range groups {
		SetChatLogGroup(g, true)
	}

	channelsJSON, err := common.Marshal(channels)
	if err != nil {
		return fmt.Errorf("marshal channels: %w", err)
	}
	if err := UpdateOption("ChatLogChannels", string(channelsJSON)); err != nil {
		return fmt.Errorf("persist channels: %w", err)
	}

	groupsJSON, err := common.Marshal(groups)
	if err != nil {
		return fmt.Errorf("marshal groups: %w", err)
	}
	if err := UpdateOption("ChatLogGroups", string(groupsJSON)); err != nil {
		return fmt.Errorf("persist groups: %w", err)
	}

	return nil
}

func GetChatLogFilters() ([]int, []string) {
	var channels []int
	var groups []string
	chatLogChannels.Range(func(key, _ interface{}) bool {
		if id, ok := key.(int); ok {
			channels = append(channels, id)
		}
		return true
	})
	chatLogGroups.Range(func(key, _ interface{}) bool {
		if g, ok := key.(string); ok {
			groups = append(groups, g)
		}
		return true
	})
	return channels, groups
}
