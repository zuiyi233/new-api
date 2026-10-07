package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

func GetChatLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	channelId, _ := strconv.Atoi(c.Query("channel_id"))
	group := c.Query("group")
	modelName := c.Query("model")

	logs, total, err := model.GetChatLogs(page, pageSize, channelId, group, modelName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    logs,
		"total":   total,
	})
}

func UpdateChatLogConfig(c *gin.Context) {
	var req struct {
		Channels []int    `json:"channels"`
		Groups   []string `json:"groups"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "invalid request: " + err.Error(),
		})
		return
	}

	if err := model.UpdateChatLogFilters(req.Channels, req.Groups); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "failed to persist config: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "chat log config updated",
	})
}

func GetChatLogConfig(c *gin.Context) {
	channels, groups := model.GetChatLogFilters()
	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"channels": channels,
		"groups":   groups,
		"enabled":  model.IsChatLogEnabled(),
	})
}
