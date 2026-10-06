package controller

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

type codeBatchPayload struct {
	Ids []int `json:"ids"`
}

type codeBatchStatusPayload struct {
	Ids    []int `json:"ids"`
	Status int   `json:"status"`
}

func normalizePositiveIDs(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	result := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

// LOCAL-ADAPT: 对齐上游 rc.41 binding 契约——ids 含非正数、超过 1000 条时整体
// 拒绝(而非静默过滤/放行),避免调用方误判已删除范围。
const codeBatchMaxIDs = 1000

func parseCodeBatchPayload(c *gin.Context) ([]int, error) {
	payload := &codeBatchPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		return nil, err
	}
	if err := validateCodeBatchIDs(payload.Ids); err != nil {
		return nil, err
	}
	// LOCAL-ADAPT: 校验后返回原始 ids(不去重),操作审计需如实记录请求;
	// 删除/更新 SQL 对重复 id 幂等,去重无必要。
	if len(payload.Ids) == 0 {
		return nil, errors.New("请选择至少一条记录")
	}
	return payload.Ids, nil
}

func validateCodeBatchIDs(ids []int) error {
	if len(ids) > codeBatchMaxIDs {
		return errors.New("单次批量操作最多 1000 条记录")
	}
	for _, id := range ids {
		if id <= 0 {
			return errors.New("记录 ID 必须为正整数")
		}
	}
	return nil
}

func parseCodeBatchStatusPayload(c *gin.Context, allowedStatuses ...int) ([]int, int, error) {
	payload := &codeBatchStatusPayload{}
	if err := common.DecodeJson(c.Request.Body, payload); err != nil {
		return nil, 0, err
	}
	if err := validateCodeBatchIDs(payload.Ids); err != nil {
		return nil, 0, err
	}
	ids := normalizePositiveIDs(payload.Ids)
	if len(ids) == 0 {
		return nil, 0, errors.New("请选择至少一条记录")
	}
	statusAllowed := false
	for _, status := range allowedStatuses {
		if payload.Status == status {
			statusAllowed = true
			break
		}
	}
	if !statusAllowed {
		return nil, 0, errors.New("状态参数无效")
	}
	return ids, payload.Status, nil
}
