package billingguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
)

type confirmCompensationTaskRequest struct {
	Amount int    `json:"amount"`
	Notes  string `json:"notes"`
}

type notesRequest struct {
	Notes string `json:"notes"`
}

func parseCompensationTaskID(c *gin.Context) (int, error) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return 0, errors.New("invalid compensation task id")
	}
	return id, nil
}

func parsePositiveQueryInt(c *gin.Context, name string, defaultValue int) (int, error) {
	raw := strings.TrimSpace(c.Query(name))
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return value, nil
}

func HandleListCompensationTasks(c *gin.Context) {
	page, err := parsePositiveQueryInt(c, "page", 1)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageSize, err := parsePositiveQueryInt(c, "page_size", defaultListPageSize)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	list, err := ListCompensationTasks(c.Query("status"), page, pageSize)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, list)
}

func HandleGetCompensationTask(c *gin.Context) {
	id, err := parseCompensationTaskID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	task, err := GetCompensationTask(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, task)
}

func HandleConfirmCompensationTask(c *gin.Context) {
	id, err := parseCompensationTaskID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req confirmCompensationTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.ApiError(c, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if err := ConfirmCompensationTask(id, req.Amount, req.Notes); err != nil {
		common.ApiError(c, err)
		return
	}
	task, err := GetCompensationTask(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, task)
}

func HandleDismissCompensationTask(c *gin.Context) {
	id, err := parseCompensationTaskID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req notesRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.ApiError(c, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if err := DismissCompensationTask(id, req.Notes); err != nil {
		common.ApiError(c, err)
		return
	}
	task, err := GetCompensationTask(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, task)
}

func HandleExecuteCompensationTask(c *gin.Context) {
	id, err := parseCompensationTaskID(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var req notesRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		common.ApiError(c, fmt.Errorf("invalid request body: %w", err))
		return
	}
	if err := ExecuteCompensationTask(id, c.GetInt("id"), req.Notes); err != nil {
		common.ApiError(c, err)
		return
	}
	task, err := GetCompensationTask(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, task)
}

func HandleRunAudit(c *gin.Context) {
	ctx := context.Background()
	if c.Request != nil {
		ctx = c.Request.Context()
	}
	createdCount, scanned, err := AuditRecentFailedRequests(ctx)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, AuditResult{CreatedCount: createdCount, Scanned: scanned})
}
