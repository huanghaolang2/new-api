package company

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// The controlled identity endpoint uses the real client, HTTP forms, bearer
// headers and signatures. Only the network hop is replaced by a RoundTripper.
type companyTestTransport struct {
	handler http.Handler
	fixture *protocolFixture
}

func (t companyTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	t.handler.ServeHTTP(rec, req)
	if t.fixture.failRefresh && req.URL.Path == "/identity/oidc/token" {
		return nil, io.ErrUnexpectedEOF
	}
	return rec.Result(), nil
}

type protocolFixture struct {
	metadata      map[string]any
	profile       map[string]any
	claims        jwt.MapClaims
	form          url.Values
	headers       http.Header
	tokenStatus   int
	response      any
	grantExpiry   int64
	jwksStatus    int
	jwksReads     int
	profileReads  int
	calls         int
	key           *rsa.PrivateKey
	kid           string
	signingKid    string
	signingMethod jwt.SigningMethod
	failRefresh   bool
}

func newProtocolFixture(t *testing.T, key *rsa.PrivateKey) (*protocolFixture, *Client) {
	t.Helper()
	issuer := common.CompanyIssuer
	now := time.Now().Unix()
	hash := sha256.Sum256([]byte("company-test-access"))
	f := &protocolFixture{
		metadata: map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "userinfo_endpoint": issuer + "/userinfo", "jwks_uri": issuer + "/jwks",
			"response_types_supported": []string{"code"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none"},
			"id_token_signing_alg_values_supported": []string{"RS256"}, "scopes_supported": []string{"openid", "profile"},
		},
		profile: map[string]any{"sub": "123", "user_id": "123", "platform_code": common.CompanyClientID, "name": "员工甲", "resource_codes": []string{"platform_account"}},
		claims:  jwt.MapClaims{"iss": issuer, "aud": common.CompanyClientID, "sub": "123", "exp": now + 300, "iat": now - 10, "nonce": "test-nonce", "at_hash": base64.RawURLEncoding.EncodeToString(hash[:16])},
		key:     key, kid: "company-key", signingKid: "company-key", signingMethod: jwt.SigningMethodRS256, grantExpiry: now + 600,
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var data any
		switch r.URL.Path {
		case "/identity/oidc/.well-known/openid-configuration":
			data = f.metadata
		case "/identity/oidc/jwks":
			f.jwksReads++
			if f.jwksStatus != 0 {
				w.WriteHeader(f.jwksStatus)
				return
			}
			data = map[string]any{"keys": []any{map[string]any{"kid": f.kid, "kty": "RSA", "use": "sig", "alg": "RS256", "key_ops": []string{"verify"}, "n": base64.RawURLEncoding.EncodeToString(f.key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(f.key.E)).Bytes())}}}
		case "/identity/oidc/token":
			f.calls++
			assert.Equal(t, http.MethodPost, r.Method)
			assert.NoError(t, r.ParseForm())
			f.form = r.PostForm
			f.headers = r.Header.Clone()
			if f.tokenStatus != 0 {
				w.WriteHeader(f.tokenStatus)
				data = f.response
				break
			}
			token := jwt.NewWithClaims(f.signingMethod, f.claims)
			if f.signingKid != "" {
				token.Header["kid"] = f.signingKid
			}
			signed, err := token.SignedString(f.key)
			if !assert.NoError(t, err) {
				w.WriteHeader(500)
				return
			}
			data = map[string]any{"token_type": "Bearer", "access_token": "company-test-access", "refresh_token": "company-test-refresh", "id_token": signed, "scope": "openid profile", "expires_in": 300, "sso_expires_at": f.grantExpiry}
		case "/identity/oidc/userinfo":
			f.profileReads++
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "Bearer company-test-access", r.Header.Get("Authorization"))
			data = f.profile
		default:
			t.Errorf("unexpected protocol endpoint %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		encoded, err := common.Marshal(data)
		if assert.NoError(t, err) {
			_, _ = w.Write(encoded)
		}
	})
	client := NewClient(&http.Client{Transport: companyTestTransport{handler: handler, fixture: f}, Timeout: 3 * time.Second})
	return f, client
}

func TestCompanyProtocol(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	ctx := context.Background()
	const callback = "http://localhost:10666/oauth/company"
	const state = "bound-state"
	const nonce = "test-nonce"
	verifier := oauth2.GenerateVerifier()
	exchange := func(client *Client) (common.CompanyGrant, common.CompanySubject, error) {
		return client.Exchange(ctx, "code", nonce, verifier, callback)
	}

	t.Run("public client form and verified identity", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		raw, err := client.AuthorizationURL(ctx, state, nonce, verifier, callback)
		require.NoError(t, err)
		u, err := url.Parse(raw)
		require.NoError(t, err)
		assert.Equal(t, url.Values{
			"client_id": {common.CompanyClientID}, "redirect_uri": {callback}, "response_type": {"code"}, "scope": {"openid profile"},
			"state": {state}, "nonce": {nonce}, "code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "code_challenge_method": {"S256"},
		}, u.Query())
		assert.Equal(t, common.CompanyIssuer+"/authorize", u.Scheme+"://"+u.Host+u.Path)
		grant, subject, err := exchange(client)
		require.NoError(t, err)
		assert.Equal(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {common.CompanyClientID}, "code": {"code"}, "redirect_uri": {callback}, "code_verifier": {verifier}}, f.form)
		assert.Empty(t, f.headers.Get("Authorization"))
		assert.Equal(t, "application/x-www-form-urlencoded", f.headers.Get("Content-Type"))
		assert.Equal(t, "123", grant.Subject)
		assert.Equal(t, nonce, grant.Nonce)
		assert.Equal(t, common.CompanySubject{Issuer: common.CompanyIssuer, Sub: "123", Name: "员工甲", ResourceCodes: []common.CompanyResourceCode{"platform_account"}}, subject)
		assert.Equal(t, 1, f.jwksReads)
		assert.Equal(t, 1, f.profileReads)
		f.grantExpiry += 3600
		delete(f.claims, "at_hash")
		next, err := client.Refresh(ctx, grant)
		require.NoError(t, err)
		assert.Equal(t, grant.SSOExpiresAt, next.SSOExpiresAt)
		assert.LessOrEqual(t, next.AccessExpiresAt, next.SSOExpiresAt)
		assert.Equal(t, url.Values{"grant_type": {"refresh_token"}, "client_id": {common.CompanyClientID}, "refresh_token": {grant.RefreshToken}}, f.form)
		assert.Empty(t, f.headers.Get("Authorization"))
		assert.Equal(t, 1, f.jwksReads)
		assert.Equal(t, 1, f.profileReads, "new generation is committed before next UserInfo")
	})

	t.Run("discovery contract", func(t *testing.T) {
		for field, bad := range map[string]any{"issuer": "https://different.example", "jwks_uri": "http://public.example/keys", "token_endpoint_auth_methods_supported": []string{"client_secret_basic"}, "code_challenge_methods_supported": []string{"plain"}, "scopes_supported": []string{"openid"}} {
			t.Run(field, func(t *testing.T) {
				f, client := newProtocolFixture(t, key)
				f.metadata[field] = bad
				_, err := client.AuthorizationURL(ctx, state, nonce, verifier, callback)
				require.ErrorIs(t, err, common.CompanyAuthUnavailable)
				assert.Zero(t, f.calls)
			})
		}
	})

	t.Run("issued at is independent of the gateway clock", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		f.claims["iat"] = time.Now().Add(time.Minute).Unix()
		_, _, err := exchange(client)
		require.NoError(t, err)
		assert.Equal(t, 1, f.profileReads)
	})

	t.Run("signed claims", func(t *testing.T) {
		cases := []struct {
			name, claim string
			value       any
		}{
			{"issuer", "iss", "https://different.example"}, {"audience", "aud", "other-client"}, {"audience requires azp", "aud", []string{common.CompanyClientID, "other"}},
			{"azp", "azp", "other"}, {"missing subject", "sub", nil}, {"expiry", "exp", time.Now().Add(-time.Hour).Unix()},
			{"issued after expiry", "iat", time.Now().Add(time.Hour).Unix()}, {"missing issued at", "iat", nil}, {"nonce", "nonce", "other"}, {"access token hash", "at_hash", "wrong"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f, client := newProtocolFixture(t, key)
				if tc.value == nil {
					delete(f.claims, tc.claim)
				} else {
					f.claims[tc.claim] = tc.value
				}
				_, _, err := exchange(client)
				assert.ErrorIs(t, err, common.CompanySessionInvalid)
				assert.Zero(t, f.profileReads)
			})
		}
	})

	t.Run("signature and key rotation", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		_, _, err := exchange(client)
		require.NoError(t, err)
		f.signingKid = "unknown"
		_, _, err = exchange(client)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
		assert.Equal(t, 2, f.jwksReads)
		newKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		f.kid, f.signingKid, f.key = "new", "new", newKey
		_, _, err = exchange(client)
		require.NoError(t, err)
		assert.Equal(t, 3, f.jwksReads)
		f.key = key // known kid, wrong signature
		_, _, err = exchange(client)
		assert.ErrorIs(t, err, common.CompanySessionInvalid)
		f.signingKid = ""
		_, _, err = exchange(client)
		assert.ErrorIs(t, err, common.CompanySessionInvalid)
		f.signingMethod = jwt.SigningMethodRS512
		f.signingKid = "new"
		_, _, err = exchange(client)
		assert.ErrorIs(t, err, common.CompanySessionInvalid)
	})

	t.Run("userinfo contract", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		grant, _, err := exchange(client)
		require.NoError(t, err)
		original := maps.Clone(f.profile)
		for _, tc := range []struct {
			name, field string
			value       any
			err         error
		}{
			{"empty", "resource_codes", []string{}, nil}, {"unknown", "resource_codes", []string{"company_custom"}, nil}, {"feishu null", "feishu_user_id", nil, nil},
			{"missing codes", "resource_codes", nil, common.CompanyAuthUnavailable}, {"invalid code item", "resource_codes", []string{" "}, common.CompanyAuthUnavailable},
			{"name", "name", " ", common.CompanyAuthUnavailable}, {"mismatched subject", "user_id", "124", common.CompanySessionInvalid},
			{"platform", "platform_code", "other", common.CompanySessionInvalid}, {"directory does not grant", "permissions", []any{map[string]any{"name": "管理员", "code": "platform_admin", "status": "ENABLED"}}, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f.profile = maps.Clone(original)
				f.profile[tc.field] = tc.value
				if tc.name == "missing codes" {
					delete(f.profile, "resource_codes")
				}
				subject, err := client.UserInfo(ctx, grant)
				if tc.err != nil {
					require.ErrorIs(t, err, tc.err)
					return
				}
				require.NoError(t, err)
				if tc.field == "permissions" {
					assert.Equal(t, []common.CompanyResourceCode{"platform_account"}, subject.ResourceCodes)
				}
				if tc.name == "empty" {
					assert.NotNil(t, subject.ResourceCodes)
					assert.Empty(t, subject.ResourceCodes)
				}
			})
		}
	})

	t.Run("refresh outcome", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		grant, _, err := exchange(client)
		require.NoError(t, err)
		f.claims["sub"] = "125"
		_, err = client.Refresh(ctx, grant)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
		f.claims["sub"] = grant.Subject
		f.tokenStatus = http.StatusBadRequest
		f.response = map[string]string{"error": "invalid_grant"}
		_, err = client.Refresh(ctx, grant)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
		f.tokenStatus = http.StatusForbidden
		_, err = client.Refresh(ctx, grant)
		require.ErrorIs(t, err, common.CompanyAccessDenied)
		f.tokenStatus = 0
		f.failRefresh = true
		_, err = client.Refresh(ctx, grant)
		require.ErrorIs(t, err, common.CompanyRefreshUncertain)
	})

	t.Run("JWKS unavailable", func(t *testing.T) {
		f, client := newProtocolFixture(t, key)
		f.jwksStatus = http.StatusServiceUnavailable
		_, _, err := exchange(client)
		assert.ErrorIs(t, err, common.CompanyAuthUnavailable)
		assert.Zero(t, f.profileReads)
	})
}

func TestCompanyEmployeeSearchContract(t *testing.T) {
	const success = `{"code":"SUCCESS","data":{"pageNum":2,"pageSize":2,"total":4,"records":[{"userId":"9007199254740993","name":"同名"},{"userId":"9007199254740994","name":"同名"}]}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"paginated literal", 200, success, nil},
		{"expired", 401, `{"code":"AUTH_LOGIN_EXPIRED","traceId":"trace-1"}`, common.CompanySessionInvalid},
		{"revoked platform access", 403, `{"code":"OIDC_PLATFORM_PERMISSION_REQUIRED"}`, common.CompanyAccessDenied},
		{"invalid", 422, `{"code":"COMMON_INVALID_ARGUMENT"}`, ErrInvalidEmployeeSearch},
		{"unavailable", 503, `{"code":"SERVICE_UNAVAILABLE","traceId":"trace-1"}`, common.CompanyAuthUnavailable},
		{"malformed data", 200, `{"code":"SUCCESS","data":{"pageNum":2,"pageSize":2,"records":[]}}`, common.CompanyAuthUnavailable},
		{"business error", 200, `{"code":"SERVICE_UNAVAILABLE"}`, common.CompanyAuthUnavailable},
		{"wrong page", 200, strings.Replace(success, `"pageNum":2`, `"pageNum":1`, 1), common.CompanyAuthUnavailable},
		{"invalid id", 200, strings.Replace(success, "9007199254740993", "invalid", 1), common.CompanyAuthUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/identity/api/v1/identity/users/search", r.URL.Path)
				assert.Equal(t, "POST", r.Method)
				assert.Equal(t, "Bearer example-access", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Cookie"))
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				assert.JSONEq(t, `{"name":"同%_\\","pageNum":2,"pageSize":2}`, string(body))
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			c := NewClient(&http.Client{Transport: companyTestTransport{fixture: &protocolFixture{}, handler: handler}})
			page, err := c.SearchEmployees(t.Context(), common.CompanyGrant{AccessToken: "example-access"}, EmployeeSearch{Name: "  同%_\\  ", PageNum: 2, PageSize: 2})
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
				assert.Nil(t, page)
				if strings.Contains(tc.body, "trace-1") {
					var upstream *DirectoryError
					require.ErrorAs(t, err, &upstream)
					assert.Equal(t, "trace-1", upstream.TraceID)
				}
				return
			}
			require.NoError(t, err)
			require.Len(t, page.Records, 2)
			assert.Equal(t, "9007199254740994", page.Records[1].UserID)
		})
	}
}
