package chatlog

import "github.com/QuantumNous/new-api/model"

type ChatLog struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	RequestId string `json:"request_id" gorm:"type:varchar(64);index"`
	CreatedAt int64  `json:"created_at" gorm:"index"`

	UserId    int    `json:"user_id" gorm:"index"`
	TokenId   int    `json:"token_id" gorm:"index"`
	TokenName string `json:"token_name" gorm:"type:varchar(128)"`
	Group     string `json:"group" gorm:"column:group;type:varchar(64);index"`

	OriginModel   string `json:"origin_model" gorm:"type:varchar(128);index"`
	UpstreamModel string `json:"upstream_model" gorm:"type:varchar(128)"`

	ChannelId   int    `json:"channel_id" gorm:"index"`
	ChannelName string `json:"channel_name" gorm:"type:varchar(128)"`
	ChannelType int    `json:"channel_type"`

	IsStream        bool   `json:"is_stream"`
	RetryCount      int    `json:"retry_count"`
	UsedChannels    string `json:"used_channels" gorm:"type:varchar(512)"`
	ConversionChain string `json:"conversion_chain" gorm:"type:varchar(256)"`
	RelayFormat     string `json:"relay_format" gorm:"type:varchar(32)"`

	RequestBody  model.LongText `json:"request_body"`
	ResponseBody model.LongText `json:"response_body"`

	LatencyMs int64 `json:"latency_ms"`
}

func (ChatLog) TableName() string {
	return "chat_logs"
}
