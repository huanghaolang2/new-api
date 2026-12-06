package controller

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/oauth/company"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/companysession"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type companyLoginHTTP struct {
	t *testing.T
	*gin.Engine
	key                              *rsa.PrivateKey
	nonce                            string
	codes                            []string
	infoStatus, infoCalls, exchanges int
}

func newCompanyLoginHTTP(t *testing.T) (*companyLoginHTTP, *model.User) {
	t.Helper()
	user, _ := setupSecurityEnrollmentTest(t)
	redisServer := miniredis.RunT(t)
	oldRedis, oldClient := common.RedisEnabled, common.RDB
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	oldProtocol, oldAddress := service.CompanyProtocol, system_setting.ServerAddress
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB, common.RedisEnabled = oldClient, oldRedis
		service.CompanyProtocol, system_setting.ServerAddress = oldProtocol, oldAddress
		oauth.UnregisterCustomProvider(common.CompanyProviderSlug)
	})
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f := &companyLoginHTTP{t: t, Engine: gin.New(), key: key, codes: []string{"platform_admin"}, infoStatus: 200}
	system_setting.ServerAddress = "http://localhost:10666"
	service.CompanyProtocol = company.NewClient(&http.Client{Transport: f})
	p := &model.CustomOAuthProvider{Name: "Company", Enabled: true, AuthStyle: common.AuthStyleCompanyPublicPKCE, Slug: common.CompanyProviderSlug, ClientId: common.CompanyClientID, WellKnown: common.CompanyIssuer + "/.well-known/openid-configuration"}
	require.NoError(t, model.DB.Create(p).Error)
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{UserId: user.Id, ProviderId: p.Id, ProviderUserId: "123"}).Error)
	oauth.RegisterOrUpdateCustomProvider(p)
	f.POST("/api/oauth/state", GenerateOAuthCode)
	f.GET("/api/oauth/:provider", HandleOAuth)
	f.POST("/api/user/login/verify", VerifyLogin)
	f.POST("/api/user/login/verify/cancel", CancelCompanyLoginVerification)
	f.POST("/api/user/login/passkey/begin", LoginPasskeyBegin)
	f.POST("/api/user/login/passkey/finish", LoginPasskeyFinish)
	f.POST("/api/user/auth/refresh", RefreshAuth)
	f.POST("/api/user/auth/logout", AuthLogout)
	f.GET("/api/user/self", middleware.UserAuth(), GetSelf)
	return f, user
}

func (f *companyLoginHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	now := time.Now().Unix()
	var data any
	status := 200
	base := common.CompanyIssuer
	switch {
	case strings.HasSuffix(r.URL.Path, "openid-configuration"):
		data = map[string]any{"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "userinfo_endpoint": base + "/userinfo", "jwks_uri": base + "/jwks", "response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"}, "id_token_signing_alg_values_supported": []string{"RS256"}, "scopes_supported": []string{"openid", "profile"}}
	case strings.HasSuffix(r.URL.Path, "/jwks"):
		data = map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "key", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(f.key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(f.key.E)).Bytes())}}}
	case strings.HasSuffix(r.URL.Path, "/token"):
		f.exchanges++
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"iss": base, "sub": "123", "aud": common.CompanyClientID, "iat": now - 1, "exp": now + 600, "nonce": f.nonce})
		token.Header["kid"] = "key"
		raw, err := token.SignedString(f.key)
		require.NoError(f.t, err)
		data = map[string]any{"access_token": "access-fixture", "refresh_token": "refresh-fixture", "id_token": raw, "token_type": "Bearer", "scope": "openid profile", "expires_in": 600, "sso_expires_at": now + 3600}
	case strings.HasSuffix(r.URL.Path, "/userinfo"):
		f.infoCalls++
		status = f.infoStatus
		data = map[string]any{"sub": "123", "user_id": "123", "name": "Test employee", "platform_code": common.CompanyClientID, "resource_codes": f.codes}
	default:
		f.t.Fatalf("unexpected company protocol endpoint %s", r.URL.Path)
	}
	b, err := common.Marshal(data)
	require.NoError(f.t, err)
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(b)))}, nil
}

func (f *companyLoginHTTP) request(method, path string, body any, bearer string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := common.Marshal(body)
	require.NoError(f.t, err)
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for _, cookie := range cookies {
		if cookie != nil {
			req.AddCookie(cookie)
		}
	}
	w := httptest.NewRecorder()
	f.ServeHTTP(w, req)
	return w
}
func (f *companyLoginHTTP) start() (string, *http.Cookie) {
	f.t.Helper()
	w := f.request("POST", "/api/oauth/state", map[string]string{"provider": "company", "intent": "login"}, "")
	var body struct {
		Success bool
		Data    struct {
			URL   string `json:"authorization_url"`
			State string `json:"flow_token"`
		}
	}
	require.NoError(f.t, common.Unmarshal(w.Body.Bytes(), &body))
	require.True(f.t, body.Success, w.Body.String())
	u, err := url.Parse(body.Data.URL)
	require.NoError(f.t, err)
	f.nonce = u.Query().Get("nonce")
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == companysession.CookieName {
			return body.Data.State, cookie
		}
	}
	f.t.Fatal("missing company browser cookie")
	return "", nil
}
func (f *companyLoginHTTP) callback(state, bearer string, cookie *http.Cookie) *httptest.ResponseRecorder {
	return f.request("GET", "/api/oauth/company?code=fixture&state="+url.QueryEscape(state), nil, bearer, cookie)
}

func TestCompanyLoginSession(t *testing.T) {
	t.Run("new employee with empty resource list", func(t *testing.T) {
		f, seed := newCompanyLoginHTTP(t)
		f.codes = []string{}
		previous := common.RegisterEnabled
		common.RegisterEnabled = true
		t.Cleanup(func() { common.RegisterEnabled = previous })
		require.NoError(t, model.DB.Where("user_id = ?", seed.Id).Delete(&model.UserOAuthBinding{}).Error)
		require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
		state, cookie := f.start()
		w := f.callback(state, "", cookie)
		require.Equal(t, 200, w.Code)
		var result struct {
			Success bool
			Data    struct {
				User struct {
					ID          int
					Permissions struct {
						Access []common.CompanyCapability `json:"company_access"`
					}
				}
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.Positive(t, result.Data.User.ID)
		assert.NotEqual(t, seed.Id, result.Data.User.ID)
		assert.Equal(t, []common.CompanyCapability{common.CompanyPersonalRead}, result.Data.User.Permissions.Access)
		count, err := model.CountUserTokens(result.Data.User.ID)
		require.NoError(t, err)
		assert.Zero(t, count)
	})
	t.Run("signed login refresh self and cookie-only logout", func(t *testing.T) {
		f, u := newCompanyLoginHTTP(t)
		state, browser := f.start()
		w := f.callback(state, "", browser)
		var body struct {
			Success bool
			Data    struct {
				AccessToken string `json:"access_token"`
				User        map[string]any
				Session     service.LoginSessionView
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success, w.Body.String())
		assert.Contains(t, body.Data.User, "quota")
		assert.Contains(t, body.Data.User, "setting")
		require.NotEmpty(t, body.Data.AccessToken)
		var cookie *http.Cookie
		for _, c := range w.Result().Cookies() {
			if c.Name == service.RefreshCookieName {
				cookie = c
			}
		}
		require.NotNil(t, cookie)
		good := body.Data.AccessToken
		self := f.request("GET", "/api/user/self", nil, good)
		assert.Equal(t, 200, self.Code)
		assert.Contains(t, self.Body.String(), "key_issue")
		assert.Contains(t, self.Body.String(), `"quota":`)
		prior := f.infoCalls
		w = f.request("POST", "/api/user/auth/refresh", nil, "", &http.Cookie{Name: cookie.Name, Value: body.Data.Session.SID + "." + strings.Repeat("x", 64)})
		assert.Equal(t, 401, w.Code)
		assert.Equal(t, prior, f.infoCalls)
		f.infoStatus = 503
		w = f.request("POST", "/api/user/auth/refresh", nil, "", cookie)
		assert.Equal(t, 503, w.Code)
		assert.Empty(t, w.Result().Cookies())
		f.infoStatus = 200
		f.codes = []string{"platform_account"}
		w = f.request("POST", "/api/user/auth/refresh", nil, "", cookie)
		require.Equal(t, 200, w.Code)
		assert.Contains(t, w.Body.String(), "personal_read")
		assert.Contains(t, w.Body.String(), `"quota":`)
		for _, c := range w.Result().Cookies() {
			if c.Name == service.RefreshCookieName {
				cookie = c
			}
		}
		w = f.request("POST", "/api/user/auth/logout", nil, "", cookie)
		require.Equal(t, 200, w.Code)
		store, err := service.CompanyStore()
		require.NoError(t, err)
		_, err = store.Current(context.Background(), body.Data.Session.SID, u.Id, nil)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
	})
	for _, mode := range []string{"totp", "passkey", "denied", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f, u := newCompanyLoginHTTP(t)
			factor := &model.TwoFA{UserId: u.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			key := newSecurityLoginPasskey(t, u.Id)
			state, browser := f.start()
			w := f.callback(state, "", browser)
			var response struct {
				Success bool
				Data    service.LoginChallenge
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
			require.True(t, response.Success, w.Body.String())
			require.NotEmpty(t, response.Data.FlowToken)
			require.Empty(t, w.Result().Cookies())
			flow := response.Data.FlowToken
			code, err := totp.GenerateCode(factor.Secret, time.Now())
			require.NoError(t, err)
			body := map[string]any{"flow_token": flow, "code": code}
			foreign := f.request("POST", "/api/user/login/verify", body, "", nil)
			assert.Equal(t, 403, foreign.Code)
			assert.Empty(t, foreign.Result().Cookies())
			switch mode {
			case "cancel":
				for range 2 {
					w = f.request("POST", "/api/user/login/verify/cancel", body, "", browser)
					require.Equal(t, 200, w.Code)
				}
				w = f.request("POST", "/api/user/login/verify", body, "", browser)
				assert.NotContains(t, w.Body.String(), `"success":true`)
				assert.Empty(t, w.Result().Cookies())
			case "denied":
				f.codes = []string{}
				w = f.request("POST", "/api/user/login/verify", body, "", browser)
				require.Equal(t, 200, w.Code)
				assert.NotContains(t, w.Body.String(), "key_issue")
				assert.NotEmpty(t, w.Result().Cookies())
			case "totp":
				w = f.request("POST", "/api/user/login/verify", body, "", browser)
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "key_issue")
				require.NotEmpty(t, w.Result().Cookies())
			case "passkey":
				w = f.request("POST", "/api/user/login/passkey/begin", body, "", browser)
				var begin struct {
					Data struct {
						FlowToken string `json:"flow_token"`
						Options   struct {
							PublicKey struct {
								Challenge string `json:"challenge"`
							} `json:"publicKey"`
						}
					}
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &begin))
				require.NotEmpty(t, begin.Data.FlowToken, w.Body.String())
				body["passkey_flow_token"] = begin.Data.FlowToken
				body["credential"] = securityPasskeyResponse(t, key, begin.Data.Options.PublicKey.Challenge, false, 0, true)
				w = f.request("POST", "/api/user/login/passkey/finish", body, "", browser)
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "key_issue")
				require.NotEmpty(t, w.Result().Cookies())
			}
		})
	}
}

// Exercise the existing browser credential across an upstream role change.
func TestCompanySessionEmployeeDataAfterRevocation(t *testing.T) {
	f, user := newCompanyLoginHTTP(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.CompanyKeyIssue{}, &model.QuotaData{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	f.GET("/api/token/", middleware.UserAuth(), GetAllTokens)
	f.GET("/api/log/self", middleware.UserAuth(), GetUserLogs)
	f.GET("/api/data/self", middleware.UserAuth(), GetUserQuotaDates)
	f.GET("/api/data/flow/self", middleware.UserAuth(), GetUserFlowQuotaDates)
	f.GET("/api/company/key-issues", middleware.UserAuth(), ListCompanyKeyPolicies)
	f.PATCH("/api/company/key-issues/managed/:id", middleware.UserAuth(), UpdateCompanyKeyPolicy)

	now := time.Now().Unix()
	own := seedToken(t, model.DB, user.Id, "own key", "test-own-key")
	recipient := model.User{Username: "recipient", DisplayName: user.DisplayName, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "recipient"}
	require.NoError(t, model.DB.Create(&recipient).Error)
	binding, err := model.CompanyBindingForUser(model.DB, user.Id)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{UserId: recipient.Id, ProviderId: binding.ProviderId, ProviderUserId: "recipient"}).Error)
	other := seedToken(t, model.DB, recipient.Id, "other key", "test-other-key")
	require.NoError(t, model.DB.Create(&model.CompanyKeyIssue{IssuerID: user.Id, OwnerID: recipient.Id, TokenID: other.Id, Subject: "recipient", Name: other.Name, OperationID: "test-issue"}).Error)
	for _, key := range []*model.Token{own, other} {
		require.NoError(t, model.LOG_DB.Create(&model.Log{UserId: key.UserId, TokenName: key.Name, CreatedAt: now, Type: model.LogTypeSystem}).Error)
		require.NoError(t, model.DB.Create(&model.QuotaData{UserID: key.UserId, ModelName: key.Name, TokenID: key.Id, CreatedAt: now, UseGroup: "default", Count: 1}).Error)
	}
	state, cookie := f.start()
	login := decodeAPIResponse(t, f.callback(state, "", cookie))
	require.True(t, login.Success)
	var bundle struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, common.Unmarshal(login.Data, &bundle))
	require.NotEmpty(t, bundle.AccessToken)
	permitted := f.request("GET", "/api/company/key-issues?view=console", nil, bundle.AccessToken)
	require.Equal(t, http.StatusOK, permitted.Code)
	list := decodeAPIResponse(t, permitted)
	require.True(t, list.Success)
	require.Contains(t, string(list.Data), other.Name)

	f.codes = []string{"platform_account"}
	window := fmt.Sprintf("?start_timestamp=%d&end_timestamp=%d", now-60, now+1)
	for _, path := range []string{"/api/token/", "/api/log/self" + window, "/api/data/self" + window, "/api/data/flow/self" + window} {
		w := f.request("GET", path, nil, bundle.AccessToken)
		require.Equal(t, http.StatusOK, w.Code, path)
		res := decodeAPIResponse(t, w)
		require.True(t, res.Success, path)
		assert.Contains(t, string(res.Data), own.Name, path)
		assert.NotContains(t, string(res.Data), other.Name, path)
	}
	update := f.request("PATCH", fmt.Sprintf("/api/company/key-issues/managed/%d", other.Id), map[string]int{"remain_quota": 0, "revision": 0}, bundle.AccessToken)
	require.Equal(t, http.StatusForbidden, update.Code)
	assert.Contains(t, update.Body.String(), string(common.CompanyAccessDenied))
	saved, err := model.GetTokenByIds(other.Id, recipient.Id)
	require.NoError(t, err)
	assert.Equal(t, other.RemainQuota, saved.RemainQuota)
}

func TestCompanyAdminLogsAndDashboardScope(t *testing.T) {
	f, admin := newCompanyLoginHTTP(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.CompanyKeyIssue{}, &model.QuotaData{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	f.GET("/api/company/logs", middleware.UserAuth(), GetCompanyLogs)
	f.GET("/api/company/logs/stat", middleware.UserAuth(), GetCompanyLogsStat)
	f.GET("/api/company/data", middleware.UserAuth(), GetCompanyQuotaDates)
	f.GET("/api/company/data/flow", middleware.UserAuth(), GetCompanyFlowQuotaDates)

	now := time.Now().Unix()
	ownPersonal := seedToken(t, model.DB, admin.Id, "own personal key", "test-own-personal")
	empA := model.User{Username: "co_emp_a", DisplayName: "Alice Zhang", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "emp_a"}
	empB := model.User{Username: "co_emp_b", DisplayName: "Bob Li", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "emp_b"}
	localUser := model.User{Username: "local_bob", DisplayName: "Bob Local", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "local_b"}
	require.NoError(t, model.DB.Create(&empA).Error)
	require.NoError(t, model.DB.Create(&empB).Error)
	require.NoError(t, model.DB.Create(&localUser).Error)

	binding, err := model.CompanyBindingForUser(model.DB, admin.Id)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{UserId: empA.Id, ProviderId: binding.ProviderId, ProviderUserId: "sub-a"}).Error)
	require.NoError(t, model.DB.Create(&model.UserOAuthBinding{UserId: empB.Id, ProviderId: binding.ProviderId, ProviderUserId: "sub-b"}).Error)

	keyA := seedToken(t, model.DB, empA.Id, "company key A", "test-key-a")
	keyB := seedToken(t, model.DB, empB.Id, "company key B", "test-key-b")
	keyLocal := seedToken(t, model.DB, localUser.Id, "local key", "test-key-local")
	require.NoError(t, model.DB.Create(&model.CompanyKeyIssue{IssuerID: admin.Id, OwnerID: empA.Id, TokenID: keyA.Id, Subject: "sub-a", Name: keyA.Name, OperationID: "op-a"}).Error)
	require.NoError(t, model.DB.Create(&model.CompanyKeyIssue{IssuerID: admin.Id, OwnerID: empB.Id, TokenID: keyB.Id, Subject: "sub-b", Name: keyB.Name, OperationID: "op-b"}).Error)

	for _, entry := range []struct {
		user  model.User
		token *model.Token
		quota int
	}{
		{*admin, ownPersonal, 100},
		{empA, keyA, 250},
		{empB, keyB, 400},
		{localUser, keyLocal, 999},
	} {
		require.NoError(t, model.LOG_DB.Create(&model.Log{
			UserId: entry.user.Id, Username: entry.user.Username, TokenId: entry.token.Id, TokenName: entry.token.Name,
			ModelName: "gpt-4o", ChannelId: 77, ChannelName: "secret-channel", CreatedAt: now, Type: model.LogTypeConsume, Quota: entry.quota,
		}).Error)
		require.NoError(t, model.DB.Create(&model.QuotaData{
			UserID: entry.user.Id, Username: entry.user.Username, ModelName: "gpt-4o", TokenID: entry.token.Id,
			ChannelID: 77, CreatedAt: now, UseGroup: "default", Count: 1, Quota: entry.quota,
		}).Error)
	}

	state, cookie := f.start()
	login := decodeAPIResponse(t, f.callback(state, "", cookie))
	require.True(t, login.Success)
	var bundle struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, common.Unmarshal(login.Data, &bundle))

	window := fmt.Sprintf("start_timestamp=%d&end_timestamp=%d", now-60, now+60)

	// 1. All company-issued keys only (excludes ownPersonal and localUser, strips channel)
	logsRes := decodeAPIResponse(t, f.request("GET", "/api/company/logs?"+window, nil, bundle.AccessToken))
	require.True(t, logsRes.Success)
	body := string(logsRes.Data)
	assert.Contains(t, body, keyA.Name)
	assert.Contains(t, body, keyB.Name)
	assert.Contains(t, body, "Alice Zhang")
	assert.Contains(t, body, "Bob Li")
	assert.NotContains(t, body, ownPersonal.Name)
	assert.NotContains(t, body, keyLocal.Name)
	assert.NotContains(t, body, "secret-channel")

	// 2. Username filter matches DisplayName (Alice) and excludes Bob
	filteredRes := decodeAPIResponse(t, f.request("GET", "/api/company/logs?"+window+"&username=Alice", nil, bundle.AccessToken))
	require.True(t, filteredRes.Success)
	assert.Contains(t, string(filteredRes.Data), keyA.Name)
	assert.NotContains(t, string(filteredRes.Data), keyB.Name)

	// 3. Stats & Dashboard (/api/company/data, /api/company/data/flow) respect same scope & username filter
	statRes := decodeAPIResponse(t, f.request("GET", "/api/company/logs/stat?"+window+"&username=Alice", nil, bundle.AccessToken))
	require.True(t, statRes.Success)
	assert.Contains(t, string(statRes.Data), `"quota":250`)

	dataRes := decodeAPIResponse(t, f.request("GET", "/api/company/data?"+window+"&username=Bob", nil, bundle.AccessToken))
	require.True(t, dataRes.Success)
	assert.Contains(t, string(dataRes.Data), `"quota":400`)
	assert.NotContains(t, string(dataRes.Data), "Bob Local")

	flowRes := decodeAPIResponse(t, f.request("GET", "/api/company/data/flow?"+window, nil, bundle.AccessToken))
	require.True(t, flowRes.Success)
	assert.Contains(t, string(flowRes.Data), keyA.Name)
	assert.NotContains(t, string(flowRes.Data), keyLocal.Name)
	assert.NotContains(t, string(flowRes.Data), `"channel_id":77`)

	// 4. Ordinary employee (without platform_admin) is forbidden on all company log/data endpoints
	f.codes = []string{"platform_account"}
	for _, path := range []string{"/api/company/logs?" + window, "/api/company/logs/stat?" + window, "/api/company/data?" + window, "/api/company/data/flow?" + window} {
		w := f.request("GET", path, nil, bundle.AccessToken)
		assert.Equal(t, http.StatusForbidden, w.Code, path)
	}
}

func TestCompanyOAuthRecovery(t *testing.T) {
	f, _ := newCompanyLoginHTTP(t)
	state, browser := f.start()
	w := f.callback(state, "", nil)
	require.Equal(t, 403, w.Code)
	assert.Zero(t, f.exchanges)
	w = f.request("GET", "/api/oauth/company?error=login_required&state="+state, nil, "", browser)
	var next struct {
		Data struct {
			Recovery string `json:"company_recovery"`
			State    string `json:"flow_token"`
			URL      string `json:"authorization_url"`
		}
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &next))
	require.Equal(t, "reauthorize", next.Data.Recovery)
	assert.NotEqual(t, state, next.Data.State)
	old := f.callback(state, "", browser)
	require.Equal(t, 403, old.Code)
	assert.Zero(t, f.exchanges)
	w = f.request("GET", "/api/oauth/company?error=login_required&state="+next.Data.State, nil, "", browser)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), string(common.CompanySessionInvalid))
	assert.Zero(t, f.exchanges)
	state, browser = f.start()
	w = f.callback(state, "", browser)
	var signed struct{ Data service.AuthBundle }
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &signed))
	require.NotEmpty(t, signed.Data.AccessToken, w.Body.String())
	assert.Contains(t, f.callback(state, "", browser).Body.String(), "check_session")
	assert.Contains(t, f.callback(state, signed.Data.AccessToken, browser).Body.String(), "already_completed")
	w = f.request("POST", "/api/user/auth/logout", nil, signed.Data.AccessToken)
	require.Equal(t, 200, w.Code)
	w = f.callback(state, signed.Data.AccessToken, browser)
	require.Equal(t, 401, w.Code)
	assert.Equal(t, 1, f.exchanges)
}

func TestAuthLogoutRejectsRefreshCookieSessionMismatch(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "auth-logout-mismatch-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
	})

	user := &model.User{
		Username: "logout-mismatch-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	sessionA, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-a")
	require.NoError(t, err)
	sessionB, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "agent-b")
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/logout", nil)
	c.Request.Header.Set("Authorization", "Bearer "+sessionA.AccessToken)
	c.Request.Header.Set("X-Auth-Session", sessionA.Session.SID)
	c.Request.AddCookie(&http.Cookie{Name: service.RefreshCookieName, Value: sessionB.RefreshToken})

	AuthLogout(c)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
	assert.Equal(t, "AUTH_SESSION_MISMATCH", response.Code)
	for _, sid := range []string{sessionA.Session.SID, sessionB.Session.SID} {
		stored, err := model.GetUserSessionBySID(sid)
		require.NoError(t, err)
		assert.Equal(t, model.UserSessionStatusActive, stored.Status)
	}
}

func TestWriteAuthSessionErrorMapsSessionGrowthLimits(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name           string
		err            error
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "active session limit",
			err:            model.ErrUserSessionLimit,
			expectedStatus: http.StatusConflict,
			expectedCode:   "AUTH_SESSION_LIMIT",
		},
		{
			name:           "issuance limit",
			err:            model.ErrUserSessionIssuanceLimit,
			expectedStatus: http.StatusTooManyRequests,
			expectedCode:   "AUTH_SESSION_ISSUANCE_LIMIT",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			writeAuthSessionError(c, test.err)

			assert.Equal(t, test.expectedStatus, recorder.Code)
			var response struct {
				Success bool   `json:"success"`
				Code    string `json:"code"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			assert.False(t, response.Success)
			assert.Equal(t, test.expectedCode, response.Code)
		})
	}
}

func TestSessionLimitDoesNotRecordRejectedLoginAsSuccessful(t *testing.T) {
	previousDB := model.DB
	previousRedis := common.RedisEnabled
	previousActiveLimit := common.UserSessionActiveLimit
	previousIssuanceLimit := common.UserSessionIssuanceLimit
	previousIssuanceWindow := common.UserSessionIssuanceWindowSeconds
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	model.DB = db
	common.RedisEnabled = false
	common.UserSessionActiveLimit = 1
	common.UserSessionIssuanceLimit = 100
	common.UserSessionIssuanceWindowSeconds = int64(common.DefaultUserSessionIssuanceWindowSeconds)
	t.Cleanup(func() {
		model.DB = previousDB
		common.RedisEnabled = previousRedis
		common.UserSessionActiveLimit = previousActiveLimit
		common.UserSessionIssuanceLimit = previousIssuanceLimit
		common.UserSessionIssuanceWindowSeconds = previousIssuanceWindow
	})

	const previousLastLoginAt = int64(123)
	user := &model.User{
		Username: "rejected-login-audit-user", Password: "unused", Role: common.RoleCommonUser,
		Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, LastLoginAt: previousLastLoginAt,
	}
	require.NoError(t, db.Create(user).Error)
	now := time.Now().Unix()
	require.NoError(t, db.Create(&model.UserSession{
		SID: "existing-active-session", UserID: user.Id, Version: 1, UserAuthVersion: user.AuthVersion,
		Status: model.UserSessionStatusActive, RefreshHash: "hash", LoginMethod: "password",
		CreatedAt: now, LastActiveAt: now, ExpiresAt: now + 3600,
	}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", nil)
	setupLogin(user, nil, c)

	assert.Equal(t, http.StatusConflict, recorder.Code)
	var stored model.User
	require.NoError(t, db.First(&stored, user.Id).Error)
	assert.Equal(t, previousLastLoginAt, stored.LastLoginAt)
}
