package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

func ResolveChannelEgressForChannel(c *gin.Context, channel *model.Channel) (dto.ChannelSettings, *EgressResolution, func(), error) {
	if channel == nil {
		return dto.ChannelSettings{}, nil, func() {}, fmt.Errorf("channel is required")
	}
	setting := channel.GetSetting()
	resolution, err := ResolveChannelEgressWithContext(c, setting)
	if err != nil {
		return setting, nil, func() {}, err
	}
	return ApplyResolvedEgressToSetting(setting, resolution), resolution, func() {
		ReleaseResolvedEgress(resolution)
	}, nil
}
