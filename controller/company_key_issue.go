package controller

import (
	"errors"
	"gorm.io/gorm"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth/company"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func employeeSearch(c *gin.Context, query company.EmployeeSearch) (*company.EmployeePage, error) {
	actor := middleware.CompanyConsoleSubject(c)
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if actor == nil || !ok || !slices.Contains(actor.Capabilities(), common.CompanyKeyIssue) {
		return nil, common.CompanyAccessDenied
	}
	store, err := service.CompanyStore()
	if err != nil {
		return nil, err
	}
	grant, err := store.Current(c.Request.Context(), identity.SessionID, identity.UserID, service.CompanyProtocol.Refresh)
	if err != nil {
		return nil, err
	}
	if grant.Subject != actor.Sub {
		return nil, common.CompanySessionInvalid
	}
	return service.CompanyProtocol.SearchEmployees(c.Request.Context(), grant, query)
}

// Decode only the three public search fields, applying defaults to omitted pagination.
func employeeQuery(raw common.RawMessage) (company.EmployeeSearch, error) {
	var fields map[string]common.RawMessage
	var q = company.EmployeeSearch{PageNum: 1, PageSize: 20}
	if common.Unmarshal(raw, &fields) != nil {
		return q, company.ErrInvalidEmployeeSearch
	}
	for key, v := range fields {
		if string(v) == "null" {
			return q, company.ErrInvalidEmployeeSearch
		}
		var err error
		switch key {
		case "name":
			err = common.Unmarshal(v, &q.Name)
		case "pageNum":
			err = common.Unmarshal(v, &q.PageNum)
		case "pageSize":
			err = common.Unmarshal(v, &q.PageSize)
		default:
			return q, company.ErrInvalidEmployeeSearch
		}
		if err != nil {
			return q, company.ErrInvalidEmployeeSearch
		}
	}
	return q, nil
}

func SearchCompanyKeyRecipients(c *gin.Context) {
	var raw common.RawMessage
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &raw) != nil {
		companyIssueError(c, company.ErrInvalidEmployeeSearch)
		return
	}
	q, err := employeeQuery(raw)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	page, err := employeeSearch(c, q)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	common.ApiSuccess(c, page)
}

var errRecipientChanged = errors.New("employee no longer in selected results")

func companyKeyRecipient(c *gin.Context, id string, selection common.RawMessage) (model.CompanyIssueRecipient, error) {
	actor := middleware.CompanyConsoleSubject(c)
	if actor == nil || !slices.Contains(actor.Capabilities(), common.CompanyKeyIssue) {
		return model.CompanyIssueRecipient{}, common.CompanyAccessDenied
	}
	if id == "" || len(id) > 256 {
		return model.CompanyIssueRecipient{}, model.ErrCompanyIssueInput
	}
	employee := company.Employee{UserID: actor.Sub, Name: actor.Name}
	if selection != nil || id != "self" && id != actor.Sub {
		q, err := employeeQuery(selection)
		if err != nil {
			return model.CompanyIssueRecipient{}, err
		}
		page, err := employeeSearch(c, q)
		if err != nil {
			return model.CompanyIssueRecipient{}, err
		}
		idx := slices.IndexFunc(page.Records, func(e company.Employee) bool { return e.UserID == id })
		if idx < 0 {
			return model.CompanyIssueRecipient{}, errRecipientChanged
		}
		employee = page.Records[idx]
	}
	binding, err := model.CompanyBindingForUser(model.DB.WithContext(c.Request.Context()), c.GetInt("id"))
	if err != nil {
		return model.CompanyIssueRecipient{}, err
	}
	if binding == nil || !binding.Enabled || binding.ProviderUserId != actor.Sub {
		return model.CompanyIssueRecipient{}, common.CompanyAccessDenied
	}
	return model.CompanyIssueRecipient{ProviderID: binding.ProviderId, Subject: employee.UserID, Name: employee.Name}, nil
}

func companyIssueError(c *gin.Context, err error) {
	status, key := http.StatusServiceUnavailable, "Service unavailable"
	switch {
	case errors.Is(err, common.CompanySessionInvalid), errors.Is(err, common.CompanyRefreshUncertain):
		status, key = http.StatusUnauthorized, "Unauthorized, not logged in and no access token provided"
	case errors.Is(err, company.ErrInvalidEmployeeSearch):
		status, key = http.StatusUnprocessableEntity, "Invalid parameters"
	case errors.Is(err, errRecipientChanged):
		status, key = http.StatusConflict, "Select the employee again"
	case errors.Is(err, common.CompanyAccessDenied):
		status, key = http.StatusForbidden, "Unauthorized, insufficient privileges"
	case errors.Is(err, model.ErrCompanyIssueInput):
		status, key = http.StatusBadRequest, "Invalid parameters"
	case errors.Is(err, model.ErrCompanyIssueModels):
		status, key = http.StatusConflict, "Selected models are no longer available"
	case errors.Is(err, model.ErrCompanyIssueLimit):
		status, key = http.StatusConflict, "Maximum number of tokens reached"
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, key = http.StatusNotFound, "API key not found"
	case errors.Is(err, model.ErrCompanyKeyPolicyConflict):
		status, key = http.StatusConflict, "The key has changed. Reopen it to edit the latest settings."
	case errors.Is(err, model.ErrCompanyIssueConflict):
		status, key = http.StatusConflict, "Issuance request has changed"
	}
	var directory *company.DirectoryError
	if errors.As(err, &directory) && len(directory.TraceID) > 0 && len(directory.TraceID) <= 128 {
		common.ApiErrorStatus(c, status, common.NewMessage(key), gin.H{"upstream_trace_id": directory.TraceID})
		return
	}
	common.ApiErrorStatus(c, status, common.NewMessage(key))
}

func PreviewCompanyKeyModels(c *gin.Context) {
	id := c.Query("recipient_id")
	var selection common.RawMessage
	if c.Request.Method == http.MethodPost {
		var input struct {
			ID        string            `json:"recipient_id"`
			Selection common.RawMessage `json:"selection"`
		}
		if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &input) != nil {
			companyIssueError(c, model.ErrCompanyIssueInput)
			return
		}
		id, selection = input.ID, input.Selection
	}
	r, err := companyKeyRecipient(c, id, selection)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	group, models, err := r.Preview(c.Request.Context())
	if err != nil {
		companyIssueError(c, err)
		return
	}
	prices, err := model.CompanyGroupPrices(c.Request.Context(), group)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	type candidate struct {
		Name  string         `json:"name"`
		Price *model.Pricing `json:"price,omitempty"`
	}
	candidates := make([]candidate, 0, len(models))
	for _, m := range models {
		item := candidate{Name: m}
		if price, ok := prices[m]; ok {
			item.Price = &price
		}
		candidates = append(candidates, item)
	}
	common.ApiSuccess(c, gin.H{
		"recipient_id": r.Subject, "recipient_name": r.Name,
		"models": candidates, "group_ratio": service.GetUserGroupRatio(group, group),
	})
}

func CreateCompanyKeyIssue(c *gin.Context) {
	fields := model.AuditFields{}
	issued := false
	defer func() {
		status := c.Writer.Status()
		if !issued && status == http.StatusOK {
			status = http.StatusInternalServerError
		}
		model.RecordAuditLog(c, model.AuditLog{
			UserId: c.GetInt("id"), ActorRole: c.GetInt("role"),
			Category: model.AuditCategoryOperation, Action: "company.key.issue",
			Status: status, Success: issued,
			Other: model.AuditOther{Op: &model.AuditOperation{Action: "company.key.issue", Params: fields}},
		})
	}()
	var raw map[string]common.RawMessage
	if err := common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &raw); err != nil {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	for k := range raw {
		switch k {
		case "recipient_id", "name", "models", "selection", "remain_quota":
		default:
			companyIssueError(c, model.ErrCompanyIssueInput)
			return
		}
	}
	quota, err := companyIssueQuota(raw["remain_quota"])
	if err != nil {
		companyIssueError(c, err)
		return
	}
	var id, name string
	var models []string
	operation := c.GetHeader("Idempotency-Key")
	parsed, err := uuid.Parse(operation)
	if err != nil || parsed.String() != operation {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	if common.Unmarshal(raw["recipient_id"], &id) != nil ||
		common.Unmarshal(raw["name"], &name) != nil ||
		common.Unmarshal(raw["models"], &models) != nil {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	r, err := companyKeyRecipient(c, id, raw["selection"])
	if err != nil {
		companyIssueError(c, err)
		return
	}
	fields["recipient_id"] = r.Subject
	receipt, err := r.IssueWithQuota(c.Request.Context(), c.GetInt("id"), operation, c.GetString(common.RequestIdKey), name, models, quota)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	issued = true
	fields["initial_quota"] = receipt.InitialQuota
	fields["owner_id"] = receipt.OwnerID
	fields["key_id"] = receipt.TokenID
	fields["models"] = strings.Split(receipt.Models, ",")
	common.ApiSuccess(c, gin.H{
		"recipient_id": receipt.Subject, "recipient_name": receipt.RecipientName,
		"key_id": receipt.TokenID, "name": receipt.Name, "models": fields["models"],
	})
}

// An omitted or null quota creates an unlimited Key; zero is a real limit.
func companyIssueQuota(raw common.RawMessage) (*int, error) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}
	var n int
	if common.Unmarshal(raw, &n) != nil || n < 0 || n > maxTokenQuota() {
		return nil, model.ErrCompanyIssueInput
	}
	return &n, nil
}

func ListCompanyKeyPolicies(c *gin.Context) {
	actor, err := companyKeyRecipient(c, "self", nil)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	page := common.GetPageQuery(c)
	if page.Page < 1 || page.Page > 10000000 || page.PageSize < 1 {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	if c.Query("view") == "console" {
		rows, total, err := model.ListCompanyConsoleKeys(c.Request.Context(), actor.ProviderID, c.GetInt("id"), c.Query("keyword"), c.Query("token"), page.GetStartIdx(), page.PageSize)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		type consoleItem struct {
			*tokenResponse
			RecipientName string `json:"recipient_name"`
			Managed       bool   `json:"company_managed"`
			Owned         bool   `json:"owned"`
		}
		items := make([]consoleItem, 0, len(rows))
		for _, row := range rows {
			owned := row.OwnToken != nil
			token := row.OwnToken
			if !owned {
				token = &model.Token{
					Id: row.TokenID, UserId: row.OwnerID, Name: row.Name, Status: row.Status,
					ModelLimitsEnabled: true, ModelLimits: row.ModelLimits,
					UnlimitedQuota: row.UnlimitedQuota, RemainQuota: row.RemainQuota,
				}
			}
			name := row.RecipientName
			if name == "" {
				if owned {
					name = actor.Name
				} else {
					name = "#" + strconv.Itoa(row.OwnerID)
				}
			}
			items = append(items, consoleItem{
				tokenResponse: buildMaskedTokenResponse(token), RecipientName: name,
				Managed: row.Editable, Owned: owned,
			})
		}
		page.SetItems(items)
		page.SetTotal(int(total))
		common.ApiSuccess(c, page)
		return
	}
	rows, total, err := model.ListCompanyKeyPolicies(c.Request.Context(), actor.ProviderID, page.GetStartIdx(), page.PageSize)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	page.SetItems(rows)
	page.SetTotal(int(total))
	common.ApiSuccess(c, page)
}

func GetCompanyKeyPolicy(c *gin.Context) {
	actor, err := companyKeyRecipient(c, "self", nil)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	policy, models, err := model.GetCompanyKeyPolicy(c.Request.Context(), actor.ProviderID, id)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"policy": policy, "available_models": models})
}

func UpdateCompanyKeyPolicy(c *gin.Context) {
	actor, err := companyKeyRecipient(c, "self", nil)
	if err != nil {
		companyIssueError(c, err)
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	var raw map[string]common.RawMessage
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &raw) != nil {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	var patch model.CompanyKeyPolicyPatch
	for field, v := range raw {
		switch field {
		case "revision":
			err = common.Unmarshal(v, &patch.Revision)
		case "models":
			err = common.Unmarshal(v, &patch.Models)
			if patch.Models == nil {
				err = model.ErrCompanyIssueInput
			}
		case "remain_quota":
			patch.ChangeQuota = true
			patch.Remaining, err = companyIssueQuota(v)
		default:
			err = model.ErrCompanyIssueInput
		}
		if err != nil {
			companyIssueError(c, model.ErrCompanyIssueInput)
			return
		}
	}
	if raw["revision"] == nil || string(raw["revision"]) == "null" {
		companyIssueError(c, model.ErrCompanyIssueInput)
		return
	}
	err = model.UpdateCompanyKeyPolicy(c.Request.Context(), actor.ProviderID, id, patch)
	if err != nil {
		companyIssueError(c, err)
	} else {
		common.ApiSuccess(c, nil)
	}
	params := model.AuditFields{"key_id": id, "revision": patch.Revision}
	if patch.Models != nil {
		params["models"] = patch.Models
	}
	if patch.ChangeQuota {
		params["remain_quota"] = patch.Remaining
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "company.key.update", Status: c.Writer.Status(), Success: err == nil, Other: model.AuditOther{Op: &model.AuditOperation{Action: "company.key.update", Params: params}}})
}
