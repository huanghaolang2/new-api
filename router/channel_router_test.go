package router

import (
	"bytes"
	"context"
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth/company"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelDefaultBaseURLsRequireReadPermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/default_base_urls", authz.ChannelRead, controller.GetChannelDefaultBaseURLs)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	registerChannelRoutes(engine.Group("/api"))
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/channel/default_base_urls", nil))
	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestChannelStatusRoutesUseExpectedPermissions(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodGet, "/priority/order", authz.ChannelRead, controller.GetChannelPriorityOrder)
	assertChannelRoutePermission(t, http.MethodPost, "/priority/reorder", authz.ChannelWrite, controller.ReorderChannelPriority)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/vllm/status", authz.ChannelRead, controller.GetVLLMChannelStatus)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/sglang/status", authz.ChannelRead, controller.GetSGLangChannelStatus)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/status", authz.ChannelOperate, controller.UpdateChannelStatus)
	assertChannelRoutePermission(t, http.MethodPost, "/status/batch", authz.ChannelOperate, controller.BatchUpdateChannelStatus)
	assertChannelRoutePermission(t, http.MethodPut, "/", authz.ChannelWrite, controller.UpdateChannel)
}

func TestChannelDeleteRoutesUseSensitiveWritePermission(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodDelete, "/:id", authz.ChannelSensitiveWrite, controller.DeleteChannel)
	assertChannelRoutePermission(t, http.MethodPost, "/batch", authz.ChannelSensitiveWrite, controller.DeleteChannelBatch)
	assertChannelRoutePermission(t, http.MethodDelete, "/disabled", authz.ChannelSensitiveWrite, controller.DeleteDisabledChannel)
	assertChannelRoutePermission(t, http.MethodPut, "/", authz.ChannelWrite, controller.UpdateChannel)
	assertChannelRoutePermission(t, http.MethodPut, "/tag", authz.ChannelWrite, controller.EditTagChannels)
	assertChannelRoutePermission(t, http.MethodPost, "/batch/tag", authz.ChannelWrite, controller.BatchSetChannelTag)
}

func TestPluginLoginRoutesUseExpectedPermissions(t *testing.T) {
	assertChannelRoutePermission(t, http.MethodPost, "/:id/plugin_login", authz.ChannelSensitiveWrite, controller.StartPluginLogin)
	assertChannelRoutePermission(t, http.MethodPost, "/:id/plugin_login/continue", authz.ChannelSensitiveWrite, controller.ContinuePluginLogin)
	assertChannelRoutePermission(t, http.MethodPost, "/plugin_login/callback", authz.ChannelSensitiveWrite, controller.CompletePluginLoginCallback)
	assertChannelRoutePermission(t, http.MethodGet, "/:id/plugin_credentials", authz.ChannelRead, controller.GetPluginCredentials)
}

func TestChannelStatusRoutesRegisterWithoutConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	api := engine.Group("/api")

	require.NotPanics(t, func() {
		registerChannelRoutes(api)
	})
}

func assertChannelRoutePermission(t *testing.T, method string, path string, permission authz.Permission, handler any) {
	t.Helper()
	for _, route := range channelPermissionRoutes {
		if route.method == method && route.path == path {
			assert.Equal(t, permission, route.permission)
			assert.Equal(t, reflect.ValueOf(handler).Pointer(), reflect.ValueOf(route.handler).Pointer())
			return
		}
	}
	t.Fatalf("route %s %s not found", method, path)
}

type companyTransport func(*http.Request) (*http.Response, error)

func (fn companyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestCompanyConsoleRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB, previousLog := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster := common.IsMasterNode
	previousRedis, previousRDB, previousMemory := common.RedisEnabled, common.RDB, common.MemoryCacheEnabled
	oldClient := service.CompanyProtocol
	oldSecret := common.SessionSecret
	common.SessionSecret = "company-console-sessions-fixture"
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	model.DB, model.LOG_DB = db, db
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, model.InitLogDB())
	redisFixture := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisFixture.Addr()})
	common.RedisEnabled, common.RDB, common.MemoryCacheEnabled = true, redisClient, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLog
		common.SetDatabaseTypes(previousMainType, previousLogType)
		common.IsMasterNode = previousMaster
		common.RedisEnabled, common.RDB, common.MemoryCacheEnabled = previousRedis, previousRDB, previousMemory
		service.CompanyProtocol = oldClient
		common.SessionSecret = oldSecret
		redisClient.Close()
		pool.Close()
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.CustomOAuthProvider{}, &model.UserOAuthBinding{}, &model.Token{}, &model.CompanyKeyIssue{}, &model.AuditLog{}, &model.Channel{}, &model.Ability{}, &model.SystemTask{}, &model.Log{}, &model.Model{}, &model.Vendor{}))
	codes := []string{"platform_account"}
	apiCalls := 0
	infoStatus := 200
	activeEmployee := true
	directoryCalls := 0
	base := common.CompanyIssuer
	service.CompanyProtocol = company.NewClient(&http.Client{Transport: companyTransport(func(r *http.Request) (*http.Response, error) {
		status := 200
		var data any
		if strings.HasSuffix(r.URL.Path, "/openid-configuration") {
			data = map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "userinfo_endpoint": base + "/userinfo", "jwks_uri": base + "/jwks", "response_types_supported": []string{"code"}, "scopes_supported": []string{"openid", "profile"}, "id_token_signing_alg_values_supported": []string{"RS256"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}}
		} else if r.URL.Path == "/identity/api/v1/identity/users/search" {
			directoryCalls++
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "Bearer access-first", r.Header.Get("Authorization"))
			var search company.EmployeeSearch
			require.NoError(t, common.DecodeJson(r.Body, &search))
			require.Equal(t, "employee", search.Name)
			require.Equal(t, 1, search.PageNum)
			require.Equal(t, 20, search.PageSize)
			records := []company.Employee{{UserID: "123", Name: "employee"}}
			if activeEmployee {
				records = append(records, company.Employee{UserID: "456", Name: "employee"})
			}
			data = map[string]any{"code": "SUCCESS", "data": company.EmployeePage{PageNum: 1, PageSize: 20, Total: int64(len(records)), Records: records}}
		} else {
			apiCalls++
			status = infoStatus
			data = map[string]any{"name": "employee", "sub": "123", "user_id": "123", "platform_code": "ai-gateway", "resource_codes": codes}
			if status == http.StatusUnauthorized {
				data = map[string]string{"error": "invalid_token"}
			}
		}
		body, err := common.Marshal(data)
		require.NoError(t, err)
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
	})})
	u := &model.User{Username: "employee", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
	require.NoError(t, db.Create(u).Error)
	provider := model.CustomOAuthProvider{Name: "Company", Slug: common.CompanyProviderSlug, Enabled: true, ClientId: common.CompanyClientID, AuthStyle: common.AuthStyleCompanyPublicPKCE, WellKnown: base + "/.well-known/openid-configuration"}
	require.NoError(t, db.Create(&provider).Error)
	require.NoError(t, db.Create(&model.UserOAuthBinding{UserId: u.Id, ProviderId: provider.Id, ProviderUserId: "123"}).Error)
	b, err := service.CreateLoginSession(u.Id, "oauth:company", "", "")
	require.NoError(t, err)
	s, err := service.CompanyStore()
	require.NoError(t, err)
	now := time.Now().Unix()
	grant := common.CompanyGrant{Subject: "123", Nonce: "first", IDToken: "id", AccessToken: "access-first", RefreshToken: "r", AccessExpiresAt: now + 3600, SSOExpiresAt: now + 7200}
	require.NoError(t, s.Activate(context.Background(), b.Session.SID, u.Id, b.Session.ExpiresAt, grant))
	second, err := service.CreateLoginSession(u.Id, "oauth:company", "", "")
	require.NoError(t, err)
	require.NotEqual(t, b.Session.SID, second.Session.SID)
	grant.Nonce, grant.AccessToken, grant.RefreshToken = "second", "access-second", "refresh-second"
	require.NoError(t, s.Activate(context.Background(), second.Session.SID, u.Id, second.Session.ExpiresAt, grant))
	engine := gin.New()
	SetApiRouter(engine)
	SetRelayRouter(engine)
	operation := "14228b93-1b5a-4fb5-8216-8a47c7b04afe"
	reqAs := func(session *service.AuthBundle, method, path, body string, expected int) map[string]any {
		t.Helper()
		c := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+session.AccessToken)
		r.Header.Set("Idempotency-Key", operation)
		engine.ServeHTTP(c, r)
		require.Equal(t, expected, c.Code, c.Body.String())
		var out map[string]any
		require.NoError(t, common.Unmarshal(c.Body.Bytes(), &out))
		return out
	}
	req := func(method, path, body string, expected int) map[string]any {
		t.Helper()
		return reqAs(b, method, path, body, expected)
	}
	for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
		operator := model.User{Username: fmt.Sprintf("local-%d", role), AffCode: fmt.Sprint(role), Role: role, Status: common.UserStatusEnabled, AuthVersion: 1}
		require.NoError(t, db.Create(&operator).Error)
		local, err := service.CreateLoginSession(operator.Id, "password", "", "")
		require.NoError(t, err)
		want := http.StatusForbidden
		if role == common.RoleRootUser {
			want = http.StatusOK
		}
		for _, path := range []string{"/api/channel/default_base_urls", "/api/group/", "/api/vendors/", "/api/models/"} {
			reqAs(local, "GET", path, "", want)
		}
		reqAs(local, "GET", "/api/company/key-issues/models?recipient_id=self", "", 403)
	}
	for _, request := range []struct{ method, path string }{{"POST", "/api/token/"}, {"PUT", "/api/token/"}, {"DELETE", "/api/token/1"}, {"POST", "/api/token/batch"}, {"GET", "/api/channel/"}, {"POST", "/api/models/"}} {
		req(request.method, request.path, "{}", 403)
	}
	req("POST", "/pg/chat/completions", `{"model":"fixture"}`, 403)
	other := &model.User{Username: "other", AffCode: "other", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
	require.NoError(t, db.Create(other).Error)
	mine := &model.Token{UserId: u.Id, Key: "fixture-owned-secret", Name: "owned"}
	foreign := &model.Token{UserId: other.Id, Key: "fixture-other-secret", Name: "other"}
	require.NoError(t, db.Create(mine).Error)
	require.NoError(t, db.Create(foreign).Error)
	batch := req("POST", "/api/token/batch/keys", fmt.Sprintf(`{"ids":[%d,%d]}`, foreign.Id, mine.Id), 200)
	require.Equal(t, true, batch["success"])
	assert.Equal(t, map[string]any{"keys": map[string]any{fmt.Sprint(mine.Id): mine.Key}}, batch["data"])
	single := req("POST", fmt.Sprintf("/api/token/%d/key", foreign.Id), "", 200)
	require.Equal(t, false, single["success"])
	assert.NotContains(t, fmt.Sprint(single), foreign.Key)
	const issuePath = "/api/company/key-issues"
	const issueBody = `{"recipient_id":"self","name":"issued","models":["fixture"]}`
	req("POST", issuePath, issueBody, 403)
	req("POST", issuePath+"/recipients", `{"name":"employee"}`, 403)
	require.Zero(t, directoryCalls)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "fixture", ChannelId: 1, Enabled: true}).Error)
	codes = []string{"platform_admin"}
	for range 2 {
		receipt := req("POST", issuePath, issueBody, 200)["data"].(map[string]any)
		assert.Equal(t, "123", receipt["recipient_id"])
		assert.NotContains(t, receipt, "key")
	}
	var issued model.Token
	require.NoError(t, db.Where("name = ? AND user_id = ?", "issued", u.Id).Take(&issued).Error)
	assert.Equal(t, "fixture", issued.ModelLimits)
	require.True(t, issued.ModelLimitsEnabled)
	assert.NotContains(t, fmt.Sprint(req("POST", issuePath, issueBody, 200)), issued.Key)
	req("POST", issuePath, `{"recipient_id":"another","name":"foreign","models":["fixture"]}`, 422)
	req("POST", issuePath, `{"recipient_id":"self","name":"invalid","models":["fixture"],"group":"auto"}`, 400)
	oldRegister := common.RegisterEnabled
	common.RegisterEnabled = true
	t.Cleanup(func() { common.RegisterEnabled = oldRegister })
	oldGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	oldPrice := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(oldGroupRatio))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
	})
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"default":0.5}}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"fixture":2}`))
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "preview", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "default", Models: "fixture"}).Error)
	req("POST", issuePath+"/recipients", `{"name":"employee","platform_code":"other"}`, 422)
	req("POST", issuePath+"/recipients", `{"name":"  ","pageNum":0}`, 422)
	require.Zero(t, directoryCalls)
	result := req("POST", issuePath+"/recipients", `{"name":"employee"}`, 200)
	require.Len(t, result["data"].(map[string]any)["records"], 2)
	preview := req("POST", issuePath+"/models", `{"recipient_id":"456","selection":{"name":"employee","pageNum":1,"pageSize":20}}`, 200)
	require.Equal(t, "456", preview["data"].(map[string]any)["recipient_id"])
	data := preview["data"].(map[string]any)
	require.Equal(t, 0.5, data["group_ratio"])
	options := data["models"].([]any)
	require.Len(t, options, 1)
	price := options[0].(map[string]any)["price"].(map[string]any)
	require.Equal(t, float64(2), price["model_price"])
	require.Equal(t, []any{"current"}, price["enable_groups"])
	var bindings int64
	require.NoError(t, db.Model(&model.UserOAuthBinding{}).Where("provider_user_id = ?", "456").Count(&bindings).Error)
	require.Zero(t, bindings)
	operation = "d99faa19-11ee-4913-ab28-3a01980bdd94"
	const delegated = `{"recipient_id":"456","name":"for-employee","models":["fixture"],"selection":{"name":"employee","pageNum":1,"pageSize":20}}`
	receipt := req("POST", issuePath, delegated, 200)["data"].(map[string]any)
	owner, err := model.GetUserByOAuthBinding(provider.Id, "456")
	require.NoError(t, err)
	require.NotEqual(t, u.Id, owner.Id)
	var employeeKey model.Token
	require.NoError(t, db.Where("user_id = ? AND name = ?", owner.Id, "for-employee").Take(&employeeKey).Error)
	require.NotContains(t, fmt.Sprint(receipt), employeeKey.Key)
	// This account may manage receipts issued by any administrator but cannot
	// obtain their owners' credentials or alter unrelated personal tokens.
	require.NoError(t, db.Model(&model.CompanyKeyIssue{}).Where("token_id = ?", employeeKey.Id).Update("issuer_id", other.Id).Error)
	managed := fmt.Sprintf("%s/managed/%d", issuePath, employeeKey.Id)
	list := req("GET", issuePath, "", 200)
	assert.NotContains(t, fmt.Sprint(list), employeeKey.Key)
	req("GET", fmt.Sprintf("%s/managed/%d", issuePath, mine.Id), "", 404)
	req("PATCH", managed, `{"revision":0,"models":["fixture"],"remain_quota":150}`, 200)
	updated := req("GET", managed, "", 200)["data"].(map[string]any)["policy"].(map[string]any)
	assert.Equal(t, float64(150), updated["remain_quota"])
	assert.Equal(t, false, updated["unlimited_quota"])
	// A warm quota counter can be ahead of the database; policy edits must
	// retain that reservation and keep the same bearer usable under new rules.
	_, err = model.GetTokenByKey(employeeKey.Key, false)
	require.NoError(t, err)
	previousBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() { common.BatchUpdateEnabled = previousBatch })
	ok, err := model.TryReserveTokenQuota(employeeKey.Id, employeeKey.Key, 25, false)
	require.NoError(t, err)
	require.True(t, ok)
	req("PATCH", managed, `{"revision":1,"remain_quota":75}`, 200)
	live, err := model.GetTokenByKey(employeeKey.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 75, live.RemainQuota)
	assert.Equal(t, 25, live.UsedQuota)
	req("PATCH", managed, `{"revision":2,"models":["fixture"]}`, 200)
	detail := req("GET", managed, "", 200)["data"].(map[string]any)["policy"].(map[string]any)
	assert.Equal(t, float64(75), detail["remain_quota"])
	ok, err = model.TryReserveTokenQuota(employeeKey.Id, employeeKey.Key, 76, false)
	require.NoError(t, err)
	assert.False(t, ok)
	// Balance the fixture's queued delta before restoring package-wide batch settings.
	require.NoError(t, model.IncreaseTokenQuota(employeeKey.Id, employeeKey.Key, 25))
	common.BatchUpdateEnabled = previousBatch
	req("PATCH", managed, `{"revision":0,"remain_quota":30}`, 409)
	req("PATCH", managed, `{"revision":1,"group":"auto"}`, 400)
	codes = []string{"platform_account"}
	req("GET", issuePath, "", 403)
	req("PATCH", managed, `{"revision":1,"remain_quota":null}`, 403)
	codes = []string{"platform_admin"}
	activeEmployee = false
	req("POST", issuePath, delegated, 409)
	require.Equal(t, 4, directoryCalls)
	operation = "14228b93-1b5a-4fb5-8216-8a47c7b04afe"
	req("GET", "/api/channel/default_base_urls", "", 403)
	req("GET", "/api/token/", "", 200)
	req("GET", "/api/log/", "", 403)
	req("PUT", "/api/option/", "{}", 403)
	req("PATCH", "/api/option/model_pricing", "{}", 403)
	req("POST", "/api/user/topup/complete", "{}", 403)
	req("POST", "/api/user/manage", "{}", 403)
	req("POST", "/api/channel/1/key", "{}", 403)
	req("DELETE", "/api/channel/1", "", 403)
	out := req("POST", "/api/channel/", `{"mode":"single","channel":{"name":"company-fixture","type":1,"key":"fixture-test","models":"fixture","group":"default"}}`, 403)
	require.Equal(t, false, out["success"])
	var count int64
	require.NoError(t, db.Model(&model.Channel{}).Where("name = ?", "company-fixture").Count(&count).Error)
	require.Zero(t, count)
	reqAs(second, "GET", "/api/channel/default_base_urls", "", 403)
	codes = []string{"platform_account", "platform_admin"}
	require.Equal(t, true, req("GET", "/api/token/", "", 200)["success"])
	req("GET", "/api/log/", "", 403)
	codes = []string{"platform_account"}
	req("POST", issuePath, issueBody, 403)
	for _, session := range []*service.AuthBundle{b, second} {
		before := apiCalls
		out = reqAs(session, "POST", "/api/channel/1/status", `{"status":2}`, 403)
		require.Equal(t, string(common.CompanyAccessDenied), out["code"])
		assert.Equal(t, before+1, apiCalls, "the first request on this pre-existing SID must fetch current UserInfo")
		before = apiCalls
		out = reqAs(session, "GET", "/api/user/self", "", 200)
		require.Equal(t, true, out["success"])
		assert.Equal(t, before+1, apiCalls, "middleware and self projection must share a single UserInfo response")
	}
	codes = []string{}
	for _, session := range []*service.AuthBundle{b, second} {
		require.Equal(t, true, reqAs(session, "GET", "/api/token/", "", 200)["success"])
	}
	codes = nil // JSON null is a malformed contract, unlike a valid empty array.
	assert.Equal(t, string(common.CompanyAuthUnavailable), req("GET", "/api/token/", "", 503)["code"])
	codes = []string{"platform_account"}
	infoStatus = 503
	assert.Equal(t, string(common.CompanyAuthUnavailable), req("GET", "/api/token/", "", 503)["code"])
	infoStatus = 200
	require.Equal(t, true, req("GET", "/api/token/", "", 200)["success"])
	infoStatus = 401
	assert.Equal(t, string(common.CompanySessionInvalid), req("GET", "/api/token/", "", 401)["code"])
	infoStatus = 200
	before := apiCalls
	req("GET", "/api/token/", "", 401)
	assert.Equal(t, before, apiCalls, "revoked local SID must be rejected before UserInfo")
	require.Equal(t, true, reqAs(second, "GET", "/api/token/", "", 200)["success"])
}

func TestIssuedCompanyKeyUsesEmployeeWalletAndModelScope(t *testing.T) {
	h := newRelayHarness(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.CompanyKeyIssue{}, &model.CustomOAuthProvider{}, &model.UserOAuthBinding{}))
	provider := model.CustomOAuthProvider{Name: "Company", Slug: common.CompanyProviderSlug, Enabled: true, ClientId: common.CompanyClientID, AuthStyle: common.AuthStyleCompanyPublicPKCE, WellKnown: common.CompanyIssuer + "/.well-known/openid-configuration"}
	require.NoError(t, db.Create(&provider).Error)
	require.NoError(t, db.Create(&model.UserOAuthBinding{UserId: h.userID, ProviderId: provider.Id, ProviderUserId: "951"}).Error)
	channel := h.newChannel(constant.ChannelTypeOpenAI, "upstream-fixture")
	channel.Models = relayTestModel + ",other-fixture"
	h.install(t, channel)
	employee := model.CompanyIssueRecipient{ProviderID: provider.Id, Subject: "951", Name: "Employee"}
	before, err := model.GetUserById(h.userID, false)
	require.NoError(t, err)
	receipt, err := employee.Issue(t.Context(), h.userID+1, "b7f34495-ceca-4b7a-b1c0-0943f1039f47", "relay", "limited", []string{relayTestModel})
	require.NoError(t, err)
	token, err := model.GetTokenByIds(receipt.TokenID, h.userID)
	require.NoError(t, err)
	after, err := model.GetUserById(h.userID, false)
	require.NoError(t, err)
	assert.Equal(t, before.Quota, after.Quota)
	send := func(name string) int {
		request, err := http.NewRequest(http.MethodPost, h.gateway.URL+"/v1/chat/completions", strings.NewReader(strings.ReplaceAll(relayTestBody, relayTestModel, name)))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer sk-"+token.Key)
		resp, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		_, err = io.Copy(io.Discard, resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		h.waitIdle(t)
		return resp.StatusCode
	}
	require.Equal(t, 200, send(relayTestModel))
	var usage model.Log
	require.NoError(t, model.LOG_DB.Where("type = ? AND token_id = ?", model.LogTypeConsume, token.Id).Take(&usage).Error)
	require.Equal(t, h.userID, usage.UserId)
	require.Positive(t, usage.Quota)
	after, err = model.GetUserById(h.userID, false)
	require.NoError(t, err)
	assert.Equal(t, before.Quota-usage.Quota, after.Quota)
	require.Equal(t, 403, send("other-fixture"))
	require.NoError(t, model.UpdateCompanyKeyPolicy(t.Context(), provider.Id, token.Id, model.CompanyKeyPolicyPatch{Models: []string{"other-fixture"}, Revision: 0}))
	require.Equal(t, 403, send(relayTestModel))
	require.NoError(t, model.UpdateCompanyKeyPolicy(t.Context(), provider.Id, token.Id, model.CompanyKeyPolicyPatch{Models: []string{relayTestModel}, ChangeQuota: true, Remaining: common.GetPointer(0), Revision: 1}))
	require.NotEqual(t, 200, send(relayTestModel))
	require.Len(t, h.upstream.captured(), 1)
	require.NoError(t, model.UpdateCompanyKeyPolicy(t.Context(), provider.Id, token.Id, model.CompanyKeyPolicyPatch{ChangeQuota: true, Remaining: common.GetPointer(2000000), Revision: 2}))
	require.Equal(t, 200, send(relayTestModel))
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", 0).Error)
	require.Equal(t, 403, send(relayTestModel))
	require.Len(t, h.upstream.captured(), 2)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", before.Quota).Error)
	channel.Models = "other-fixture"
	h.install(t, channel)
	require.NotEqual(t, 200, send(relayTestModel))
	require.Len(t, h.upstream.captured(), 2)
}
