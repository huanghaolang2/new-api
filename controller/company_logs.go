package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func companyLogScope(c *gin.Context, username string) ([]int, map[int]string, bool) {
	actor, err := companyKeyRecipient(c, "self", nil)
	if err != nil {
		companyIssueError(c, err)
		return nil, nil, false
	}
	tokenIDs, displayNames, err := model.CompanyIssuedLogScope(c.Request.Context(), actor.ProviderID, username)
	if err != nil {
		common.ApiError(c, err)
		return nil, nil, false
	}
	return tokenIDs, displayNames, true
}

func GetCompanyLogs(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	filter := logFilterFromQuery(c, true)
	tokenIDs, displayNames, ok := companyLogScope(c, filter.Username)
	if !ok {
		return
	}
	logs, total, err := model.GetCompanyLogs(c.Request.Context(), tokenIDs, displayNames, filter, pageInfo.GetStartIdx(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(logs)
	common.ApiSuccess(c, pageInfo)
}

func GetCompanyLogsStat(c *gin.Context) {
	filter := logFilterFromQuery(c, true)
	tokenIDs, _, ok := companyLogScope(c, filter.Username)
	if !ok {
		return
	}
	stat, err := model.SumCompanyUsedQuota(c.Request.Context(), tokenIDs, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"quota": stat.Quota,
			"rpm":   stat.Rpm,
			"tpm":   stat.Tpm,
		},
	})
}

func ExportCompanyLogs(c *gin.Context) {
	filter := logFilterFromQuery(c, true)
	startTimestamp, err := limitLogTimeRange(filter.StartTimestamp, filter.EndTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	filter.StartTimestamp = startTimestamp
	tokenIDs, displayNames, ok := companyLogScope(c, filter.Username)
	if !ok {
		return
	}

	userId := c.GetInt("id")
	release, acquired, err := service.AcquireLogExportLock(userId)
	if err != nil {
		common.SysError(common.LogText("failed to lock log export: %s", err.Error()))
		common.ApiErrorT(c, "Failed to export logs")
		return
	}
	if !acquired {
		common.ApiErrorT(c, "Another log export is running. Try again after it finishes.")
		return
	}
	defer release()

	c.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	count := 0
	writeLog := func(log *model.Log) error {
		line, err := common.Marshal(log)
		if err != nil {
			return err
		}
		if _, err := c.Writer.Write(append(line, '\n')); err != nil {
			return err
		}
		count++
		return nil
	}
	ctx := c.Request.Context()
	err = model.StreamCompanyLogs(ctx, tokenIDs, displayNames, filter, writeLog)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		common.SysError(common.LogText("failed to export logs: %s", err.Error()))
		common.ApiErrorT(c, "Failed to export logs")
		return
	}
	common.ApiSuccess(c, gin.H{"count": count})
}

func GetCompanyQuotaDates(c *gin.Context) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")
	tokenIDs, displayNames, ok := companyLogScope(c, username)
	if !ok {
		return
	}
	dates, err := model.GetCompanyQuotaDates(startTimestamp, endTimestamp, tokenIDs, displayNames)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    dates,
	})
}

func GetCompanyFlowQuotaDates(c *gin.Context) {
	startTimestamp, endTimestamp, ok := parseFlowQuotaTimeRange(c)
	if !ok {
		return
	}
	username := c.Query("username")
	tokenIDs, displayNames, scopeOK := companyLogScope(c, username)
	if !scopeOK {
		return
	}
	dates, err := model.GetCompanyFlowQuotaData(startTimestamp, endTimestamp, tokenIDs, displayNames)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    dates,
	})
}
