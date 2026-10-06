package service

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

func channelWithConcurrency(id int, maxConcurrency int, queueWaitMs int) *model.Channel {
	setting := `{"max_concurrency":` + strconv.Itoa(maxConcurrency) + `,"concurrency_queue_wait_ms":` + strconv.Itoa(queueWaitMs) + `}`
	return &model.Channel{
		Id:       id,
		Name:     "limited",
		Weight:   common.GetPointer(uint(1)),
		Priority: common.GetPointer(int64(0)),
		Setting:  &setting,
	}
}

func TestAcquireFromChannelPoolUsesAnotherLimitedChannel(t *testing.T) {
	origRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = origRedisEnabled
		channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()
	})
	channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()

	channels := []*model.Channel{
		channelWithConcurrency(1, 1, 10),
		channelWithConcurrency(2, 1, 10),
	}

	first, err := acquireFromChannelPool(context.Background(), "group", "model", 0, channels, nil)
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}
	defer first.Release()

	second, err := acquireFromChannelPool(context.Background(), "group", "model", 0, channels, nil)
	if err != nil {
		t.Fatalf("second acquire failed: %v", err)
	}
	defer second.Release()

	if first.Channel.Id == second.Channel.Id {
		t.Fatalf("expected second acquire to use another channel, got channel %d twice", first.Channel.Id)
	}
}

func TestAcquireFromChannelPoolReturnsBusyWhenAllLimitedChannelsFull(t *testing.T) {
	origRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = origRedisEnabled
		channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()
	})
	channelConcurrencyLimiter = newChannelMemoryConcurrencyLimiter()

	channels := []*model.Channel{channelWithConcurrency(10, 1, 1)}
	first, err := acquireFromChannelPool(context.Background(), "group", "model", 0, channels, nil)
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}
	defer first.Release()

	second, err := acquireFromChannelPool(context.Background(), "group", "model", 0, channels, nil)
	if second != nil {
		second.Release()
		t.Fatalf("expected no second selection while the channel is full")
	}
	if !errors.Is(err, errChannelConcurrencyBusy) {
		t.Fatalf("expected busy error, got %v", err)
	}
}

func TestWeightedChannelOrderSkipsExcludedWhenAlternativeExists(t *testing.T) {
	channels := []*model.Channel{
		channelWithConcurrency(1, 1, 10),
		channelWithConcurrency(2, 1, 10),
	}

	ordered := weightedChannelOrder(channels, "group", "model", 0, map[int]bool{1: true})
	if len(ordered) != 1 || ordered[0].Id != 2 {
		t.Fatalf("expected only non-excluded channel 2, got %#v", ordered)
	}
}

func TestWeightedChannelOrderFallsBackToExcludedWhenNoAlternativeExists(t *testing.T) {
	channels := []*model.Channel{
		channelWithConcurrency(1, 1, 10),
		channelWithConcurrency(2, 1, 10),
	}

	ordered := weightedChannelOrder(channels, "group", "model", 0, map[int]bool{1: true, 2: true})
	if len(ordered) != 2 {
		t.Fatalf("expected all channels when every candidate is excluded, got %#v", ordered)
	}
	seen := map[int]bool{}
	for _, channel := range ordered {
		seen[channel.Id] = true
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("expected both original channels, got %#v", ordered)
	}
}

func BenchmarkWeightedChannelOrderManyCandidates(b *testing.B) {
	channels := make([]*model.Channel, 0, 256)
	for i := 0; i < 256; i++ {
		channels = append(channels, channelWithConcurrency(i+1, 1, 10))
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		ordered := weightedChannelOrder(channels, "group", "model", 0, nil)
		if len(ordered) != len(channels) {
			b.Fatalf("unexpected order length: %d", len(ordered))
		}
	}
}
