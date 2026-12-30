package concurrency

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
)

func GetSelfConcurrency(c *gin.Context) {
	snapshot, err := GetUserConcurrencySnapshot(c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, snapshot)
}

type createGrantRequest struct {
	UserId     int    `json:"user_id"`
	SourceType string `json:"source_type"`
	SourceId   int    `json:"source_id"`
	Mode       string `json:"mode"`
	Value      int    `json:"value"`
	Status     string `json:"status"`
	StartsAt   int64  `json:"starts_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Notes      string `json:"notes"`
}

func ListConcurrencyGrants(c *gin.Context) {
	userId, err := strconv.Atoi(c.Query("user_id"))
	if err != nil || userId <= 0 {
		common.ApiError(c, errors.New("invalid user_id"))
		return
	}
	grants, err := ListUserConcurrencyGrants(userId, c.Query("status"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, grants)
}

func CreateConcurrencyGrant(c *gin.Context) {
	var req createGrantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, fmt.Errorf("invalid request body: %w", err))
		return
	}
	db, err := requireDB()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	grant := &UserConcurrencyGrant{
		UserId:     req.UserId,
		SourceType: req.SourceType,
		SourceId:   req.SourceId,
		Mode:       req.Mode,
		Value:      req.Value,
		Status:     req.Status,
		StartsAt:   req.StartsAt,
		ExpiresAt:  req.ExpiresAt,
		Notes:      req.Notes,
	}
	if err := CreateUserConcurrencyGrantTx(db, grant); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, grant)
}

func RevokeConcurrencyGrant(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiError(c, errors.New("invalid concurrency grant id"))
		return
	}
	grant, err := RevokeUserConcurrencyGrant(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, grant)
}

type updateOverrideRequest struct {
	ConcurrencyOverride *int `json:"concurrency_override"`
}

func UpdateUserConcurrencyOverride(c *gin.Context) {
	userId, err := strconv.Atoi(c.Param("id"))
	if err != nil || userId <= 0 {
		common.ApiError(c, errors.New("invalid user id"))
		return
	}
	var req updateOverrideRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if err := SetUserConcurrencyOverride(userId, req.ConcurrencyOverride); err != nil {
		common.ApiError(c, err)
		return
	}
	snapshot, err := GetUserConcurrencySnapshot(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, snapshot)
}
