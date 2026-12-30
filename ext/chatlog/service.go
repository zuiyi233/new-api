package chatlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	defaultChatLogMaxBodySize = 4 * 1024 * 1024
	defaultChatLogJSONLDir    = "./chat_logs"
	chatLogTruncSuffix        = "...[truncated]"
)

var (
	configMu           sync.RWMutex
	chatLogEnabled     bool
	chatLogJSONLDir    = defaultChatLogJSONLDir
	chatLogMaxBodySize = defaultChatLogMaxBodySize

	filterMu        sync.RWMutex
	chatLogChannels = make(map[int]struct{})
	chatLogGroups   = make(map[string]struct{})

	jsonlMu sync.Mutex
)

func InitChatLog() {
	enabled := os.Getenv("CHAT_LOG_ENABLED") == "true"
	jsonlDir := os.Getenv("CHAT_LOG_JSONL_DIR")
	if jsonlDir == "" {
		jsonlDir = defaultChatLogJSONLDir
	}
	maxBodySize := getChatLogMaxBodySize()

	configMu.Lock()
	chatLogEnabled = enabled
	chatLogJSONLDir = jsonlDir
	chatLogMaxBodySize = maxBodySize
	configMu.Unlock()

	loadChatLogFilters(enabled)
	if !enabled {
		return
	}
	if err := os.MkdirAll(jsonlDir, 0o755); err != nil {
		common.SysError("failed to create chat log dir: " + err.Error())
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

func loadChatLogFilters(enabled bool) {
	channels := make(map[int]struct{})
	groups := make(map[string]struct{})
	if enabled {
		common.OptionMapRWMutex.RLock()
		channelsStr := common.OptionMap["ChatLogChannels"]
		groupsStr := common.OptionMap["ChatLogGroups"]
		common.OptionMapRWMutex.RUnlock()

		if channelsStr != "" {
			var ids []int
			if err := common.UnmarshalJsonStr(channelsStr, &ids); err == nil {
				for _, id := range ids {
					channels[id] = struct{}{}
				}
			}
		}
		if groupsStr != "" {
			var names []string
			if err := common.UnmarshalJsonStr(groupsStr, &names); err == nil {
				for _, name := range names {
					name = strings.TrimSpace(name)
					if name != "" {
						groups[name] = struct{}{}
					}
				}
			}
		}
	}

	filterMu.Lock()
	chatLogChannels = channels
	chatLogGroups = groups
	filterMu.Unlock()
}

func IsChatLogEnabled() bool {
	configMu.RLock()
	defer configMu.RUnlock()
	return chatLogEnabled
}

func SetChatLogChannel(channelId int, enabled bool) {
	filterMu.Lock()
	defer filterMu.Unlock()
	if enabled {
		chatLogChannels[channelId] = struct{}{}
		return
	}
	delete(chatLogChannels, channelId)
}

func SetChatLogGroup(group string, enabled bool) {
	group = strings.TrimSpace(group)
	if group == "" {
		return
	}
	filterMu.Lock()
	defer filterMu.Unlock()
	if enabled {
		chatLogGroups[group] = struct{}{}
		return
	}
	delete(chatLogGroups, group)
}

func ShouldRecordChatLog(channelId int, group string) bool {
	if !IsChatLogEnabled() {
		return false
	}
	filterMu.RLock()
	defer filterMu.RUnlock()

	hasChannelFilter := len(chatLogChannels) > 0
	hasGroupFilter := len(chatLogGroups) > 0
	if !hasChannelFilter && !hasGroupFilter {
		return true
	}
	if hasChannelFilter {
		if _, ok := chatLogChannels[channelId]; ok {
			return true
		}
	}
	if hasGroupFilter {
		if _, ok := chatLogGroups[group]; ok {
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

	configMu.RLock()
	jsonlDir := chatLogJSONLDir
	configMu.RUnlock()

	chatLog := &ChatLog{
		RequestId:       params.RequestId,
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
		RequestBody:     model.LongText(sanitizeChatLogBody(params.RequestBody)),
		ResponseBody:    model.LongText(sanitizeChatLogBody(params.ResponseBody)),
		LatencyMs:       params.LatencyMs,
	}

	db := chatLogDB()
	if db == nil {
		common.SysError("failed to save chat log to db: database is not initialized")
	} else if err := db.Create(chatLog).Error; err != nil {
		common.SysError("failed to save chat log to db: " + err.Error())
	}

	if jsonlDir != "" {
		writeChatLogJSONL(chatLog, jsonlDir)
	}
}

func sanitizeChatLogBody(body string) string {
	if body == "" {
		return ""
	}
	body = strings.ToValidUTF8(body, "")
	configMu.RLock()
	maxBodySize := chatLogMaxBodySize
	configMu.RUnlock()
	if maxBodySize <= 0 || len(body) <= maxBodySize {
		return body
	}
	if maxBodySize <= len(chatLogTruncSuffix) {
		return chatLogTruncSuffix[:maxBodySize]
	}
	limit := maxBodySize - len(chatLogTruncSuffix)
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

	f, err := os.OpenFile(filename, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		common.SysError("failed to open chat log file: " + err.Error())
		return
	}
	defer f.Close()

	if _, err := f.Write(line); err != nil {
		common.SysError("failed to write chat log: " + err.Error())
	}
}

func chatLogDB() *gorm.DB {
	if model.LOG_DB != nil {
		return model.LOG_DB
	}
	return model.DB
}

func chatLogGroupColumn() string {
	if model.LOG_DB == nil {
		if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
			return `"group"`
		}
		return "`group`"
	}
	if common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return `"group"`
	}
	return "`group`"
}

func QueryChatLogs(page, pageSize, channelId int, group, modelName string) ([]*ChatLog, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	db := chatLogDB()
	if db == nil {
		return nil, 0, errors.New("chat log database is not initialized")
	}

	logs := make([]*ChatLog, 0)
	var total int64
	query := db.Model(&ChatLog{})
	if channelId > 0 {
		query = query.Where("channel_id = ?", channelId)
	}
	if group != "" {
		query = query.Where(chatLogGroupColumn()+" = ?", group)
	}
	if modelName != "" {
		query = query.Where("origin_model = ?", modelName)
	}
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * pageSize
	if err := query.Order("id desc").Offset(offset).Limit(pageSize).Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

func UpdateChatLogFilters(channels []int, groups []string) error {
	if model.DB == nil {
		return errors.New("database is not initialized")
	}

	normalizedChannels := make([]int, 0, len(channels))
	seenChannels := make(map[int]struct{}, len(channels))
	for _, id := range channels {
		if _, ok := seenChannels[id]; ok {
			continue
		}
		seenChannels[id] = struct{}{}
		normalizedChannels = append(normalizedChannels, id)
	}
	slices.Sort(normalizedChannels)

	normalizedGroups := make([]string, 0, len(groups))
	seenGroups := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seenGroups[group]; ok {
			continue
		}
		seenGroups[group] = struct{}{}
		normalizedGroups = append(normalizedGroups, group)
	}
	slices.Sort(normalizedGroups)

	newChannels := make(map[int]struct{}, len(normalizedChannels))
	for _, id := range normalizedChannels {
		newChannels[id] = struct{}{}
	}
	newGroups := make(map[string]struct{}, len(normalizedGroups))
	for _, group := range normalizedGroups {
		newGroups[group] = struct{}{}
	}
	filterMu.Lock()
	chatLogChannels = newChannels
	chatLogGroups = newGroups
	filterMu.Unlock()

	channelsJSON, err := common.Marshal(normalizedChannels)
	if err != nil {
		return fmt.Errorf("marshal channels: %w", err)
	}
	groupsJSON, err := common.Marshal(normalizedGroups)
	if err != nil {
		return fmt.Errorf("marshal groups: %w", err)
	}

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	common.OptionMapRWMutex.Unlock()

	if err := model.UpdateOption("ChatLogChannels", string(channelsJSON)); err != nil {
		return fmt.Errorf("persist channels: %w", err)
	}
	if err := model.UpdateOption("ChatLogGroups", string(groupsJSON)); err != nil {
		return fmt.Errorf("persist groups: %w", err)
	}
	return nil
}

func GetChatLogFilters() ([]int, []string) {
	filterMu.RLock()
	channels := make([]int, 0, len(chatLogChannels))
	for id := range chatLogChannels {
		channels = append(channels, id)
	}
	groups := make([]string, 0, len(chatLogGroups))
	for group := range chatLogGroups {
		groups = append(groups, group)
	}
	filterMu.RUnlock()

	slices.Sort(channels)
	slices.Sort(groups)
	return channels, groups
}
