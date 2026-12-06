package middleware

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
)

const companySubjectContext = "company_console_subject"

// Only listed dashboard operations can use company privileges. Gin's exact
// route template distinguishes GET /api/models from the management group.
func companyRouteAllowed(c *gin.Context, subject *common.CompanySubject) bool {
	var needed common.CompanyCapability
	switch c.Request.Method + " " + c.FullPath() {
	case "GET /api/user/self", "GET /api/user/oauth/bindings", "GET /api/user/sessions",
		"DELETE /api/user/sessions/:sid", "POST /api/user/sessions/revoke-others",
		"GET /api/verify/methods", "POST /api/verify", "GET /api/user/passkey", "GET /api/user/2fa/status",
		"POST /api/user/passkey/register/begin", "POST /api/user/passkey/register/finish", "POST /api/user/passkey/verify/begin", "POST /api/user/passkey/verify/finish", "DELETE /api/user/passkey",
		"POST /api/user/2fa/setup", "POST /api/user/2fa/enable", "POST /api/user/2fa/disable", "POST /api/user/2fa/backup_codes":
		return true
	case "GET /api/token/", "GET /api/token/search", "GET /api/token/:id", "GET /api/token/auto-groups",
		"POST /api/token/:id/key", "POST /api/token/batch/keys", "GET /api/log/self", "GET /api/log/self/stat", "GET /api/log/self/search", "GET /api/log/self/export",
		"GET /api/data/self", "GET /api/data/flow/self", "GET /api/models", "GET /api/user/models", "GET /api/user/self/groups":
		needed = common.CompanyPersonalRead
	case "GET /api/company/key-issues", "GET /api/company/key-issues/managed/:id", "PATCH /api/company/key-issues/managed/:id", "POST /api/company/key-issues/recipients", "POST /api/company/key-issues/models", "GET /api/company/key-issues/models", "POST /api/company/key-issues",
		"GET /api/company/logs", "GET /api/company/logs/stat", "GET /api/company/logs/export",
		"GET /api/company/data", "GET /api/company/data/flow":
		needed = common.CompanyKeyIssue
	default:
		return false
	}
	return slices.Contains(subject.Capabilities(), needed)
}

func CompanyConsoleSubject(c *gin.Context) *common.CompanySubject {
	value, _ := c.Get(companySubjectContext)
	subject, _ := value.(*common.CompanySubject)
	return subject
}

func CanDashboardPermission(c *gin.Context, permission authz.Permission) bool {
	if CompanyConsoleSubject(c) != nil {
		return false
	}
	return authz.Can(c.GetInt("id"), c.GetInt("role"), permission)
}

func RejectCompanyRequest(c *gin.Context, userID, role int, err error) {
	status, code := service.CompanyHTTPError(err)
	model.RecordAuditLog(c, model.AuditLog{UserId: userID, ActorRole: role, Category: model.AuditCategorySecurity, Action: "company.access_denied", Status: status, Success: false, Content: string(code)})
	msg := "Unauthorized, insufficient privileges"
	if status == 503 {
		msg = "Service unavailable"
	}
	if status == 401 {
		msg = "Unauthorized, not logged in and no access token provided"
	}
	abortWithWebMessage(c, status, string(code), common.NewMessage(msg))
}
