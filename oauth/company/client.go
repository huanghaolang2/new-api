// Package company implements the public OIDC client for the company identity service.
package company

import (
	"context"
	"crypto/rsa"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"golang.org/x/oauth2"
)

const maxResponseBytes = 1 << 20

// Client shares verified discovery metadata and signing keys across login and
// refresh requests. The transport is injectable without changing the issuer.
type Client struct {
	http        *http.Client
	discoveryMu sync.Mutex
	metadata    *metadata
	keysMu      sync.Mutex
	keys        map[string]*rsa.PublicKey
	keysUntil   time.Time
}

type metadata struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	UserInfo      string   `json:"userinfo_endpoint"`
	JWKS          string   `json:"jwks_uri"`
	ResponseTypes []string `json:"response_types_supported"`
	Challenges    []string `json:"code_challenge_methods_supported"`
	AuthMethods   []string `json:"token_endpoint_auth_methods_supported"`
	Algorithms    []string `json:"id_token_signing_alg_values_supported"`
	Scopes        []string `json:"scopes_supported"`
}

func NewClient(client *http.Client) *Client {
	if client == nil {
		client = http.DefaultClient
	}
	transport := *client
	if transport.Timeout == 0 {
		transport.Timeout = 10 * time.Second
	}
	// Each credential is sent solely to its discovered endpoint. In particular
	// a redirect must never replay a token form or forward a UserInfo bearer.
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	transport.Jar = nil
	return &Client{http: &transport}
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !u.ForceQuery && u.RawQuery == "" && u.Fragment == ""
}

func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.EscapedPath() != "/oauth/"+common.CompanyProviderSlug {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())
}

func (c *Client) discover(ctx context.Context) (*metadata, error) {
	c.discoveryMu.Lock()
	defer c.discoveryMu.Unlock()
	if c.metadata != nil {
		return c.metadata, nil
	}
	var data metadata
	if err := c.request(ctx, common.CompanyIssuer+"/.well-known/openid-configuration", nil, "", &data); err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	if data.Issuer != common.CompanyIssuer || !validEndpoint(data.Authorization) || !validEndpoint(data.Token) || !validEndpoint(data.UserInfo) || !validEndpoint(data.JWKS) ||
		!slices.Contains(data.ResponseTypes, "code") || !slices.Contains(data.Challenges, "S256") || !slices.Contains(data.AuthMethods, "none") ||
		!slices.Contains(data.Algorithms, "RS256") || !slices.Contains(data.Scopes, "openid") || !slices.Contains(data.Scopes, "profile") {
		return nil, common.CompanyAuthUnavailable
	}
	c.metadata = &data
	return c.metadata, nil
}

// request returns only redacted, classified errors. The outcome of a refresh
// POST is indeterminate on I/O failure or an unreadable success response.
func (c *Client) request(ctx context.Context, endpoint string, form url.Values, bearer string, dest any) error {
	method := http.MethodGet
	var input io.Reader
	if form != nil {
		method = http.MethodPost
		input = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, input)
	if err != nil {
		return common.CompanyAuthUnavailable
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	failure := common.CompanyAuthUnavailable
	if form.Get("grant_type") == "refresh_token" {
		failure = common.CompanyRefreshUncertain
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return failure
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes {
		return failure
	}
	if resp.StatusCode != http.StatusOK {
		var rejected struct {
			Error string `json:"error"`
		}
		_ = common.Unmarshal(body, &rejected)
		switch {
		case resp.StatusCode == http.StatusForbidden || rejected.Error == "access_denied":
			return common.CompanyAccessDenied
		case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized:
			if rejected.Error == "invalid_token" || rejected.Error == "invalid_grant" {
				return common.CompanySessionInvalid
			}
			// A documented OAuth error is a definite rejection. A garbled
			// refresh response cannot prove the previous credential is reusable.
			if rejected.Error != "" {
				return common.CompanyAuthUnavailable
			}
		}
		return failure
	}
	if err := common.Unmarshal(body, dest); err != nil {
		return failure
	}
	return nil
}

func (c *Client) AuthorizationURL(ctx context.Context, state, nonce, verifier, redirectURI string) (string, error) {
	if state == "" || nonce == "" || !pkceVerifier.MatchString(verifier) || !validRedirect(redirectURI) {
		return "", common.CompanyAuthUnavailable
	}
	data, err := c.discover(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{
		"client_id": {common.CompanyClientID}, "redirect_uri": {redirectURI}, "scope": {"openid profile"},
		"response_type": {"code"}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"},
		"code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)},
	}
	return data.Authorization + "?" + q.Encode(), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
	SSOExpiresAt int64  `json:"sso_expires_at"`
}

// Exchange exchanges the browser's one-time code and authenticates the user.
// UserInfo containing a valid empty resource list is returned unchanged.
func (c *Client) Exchange(ctx context.Context, code, nonce, verifier, redirectURI string) (common.CompanyGrant, common.CompanySubject, error) {
	if code == "" || nonce == "" || !pkceVerifier.MatchString(verifier) || !validRedirect(redirectURI) {
		return common.CompanyGrant{}, common.CompanySubject{}, common.CompanySessionInvalid
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {common.CompanyClientID}, "code": {code}, "redirect_uri": {redirectURI}, "code_verifier": {verifier}}
	grant, err := c.exchangeTokens(ctx, form, common.CompanyGrant{Nonce: nonce})
	if err != nil {
		return common.CompanyGrant{}, common.CompanySubject{}, err
	}
	subject, err := c.UserInfo(ctx, grant)
	if err != nil {
		logger.LogWarn(ctx, "Company OIDC UserInfo validation failed: %s", err)
		return common.CompanyGrant{}, common.CompanySubject{}, err
	}
	return grant, subject, nil
}

// Refresh verifies the entire successor grant but intentionally does not call
// UserInfo: the session store must commit this generation before reading it.
func (c *Client) Refresh(ctx context.Context, current common.CompanyGrant) (common.CompanyGrant, error) {
	if current.RefreshToken == "" || current.Nonce == "" || !decimalID.MatchString(current.Subject) || current.SSOExpiresAt <= time.Now().Unix() {
		return common.CompanyGrant{}, common.CompanySessionInvalid
	}
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {common.CompanyClientID}, "refresh_token": {current.RefreshToken}}
	return c.exchangeTokens(ctx, form, current)
}

func (c *Client) exchangeTokens(ctx context.Context, form url.Values, previous common.CompanyGrant) (common.CompanyGrant, error) {
	data, err := c.discover(ctx)
	if err != nil {
		return common.CompanyGrant{}, err
	}
	var token tokenResponse
	if err := c.request(ctx, data.Token, form, "", &token); err != nil {
		logger.LogWarn(ctx, "Company OIDC token endpoint failed: %s", err)
		return common.CompanyGrant{}, err
	}
	scopes := strings.Fields(token.Scope)
	invalidResponse := common.CompanyAuthUnavailable
	if form.Get("grant_type") == "refresh_token" {
		invalidResponse = common.CompanyRefreshUncertain
	}
	if token.AccessToken == "" || token.RefreshToken == "" || token.IDToken == "" || !strings.EqualFold(token.TokenType, "Bearer") ||
		token.ExpiresIn <= 0 || token.SSOExpiresAt <= 0 || !slices.Contains(scopes, "openid") ||
		slices.ContainsFunc(scopes, func(scope string) bool { return scope != "openid" && scope != "profile" }) {
		return common.CompanyGrant{}, invalidResponse
	}
	sub, err := c.verifyIDToken(ctx, data.JWKS, token.IDToken, token.AccessToken, previous.Nonce)
	if err != nil {
		logger.LogWarn(ctx, "Company OIDC ID token validation failed: %s", err)
		if err == common.CompanyAuthUnavailable {
			return common.CompanyGrant{}, invalidResponse
		}
		return common.CompanyGrant{}, err
	}
	if previous.Subject != "" && previous.Subject != sub {
		return common.CompanyGrant{}, common.CompanySessionInvalid
	}
	deadline := token.SSOExpiresAt
	if previous.SSOExpiresAt != 0 {
		deadline = min(deadline, previous.SSOExpiresAt)
	}
	now := time.Now().Unix()
	if deadline <= now {
		return common.CompanyGrant{}, common.CompanySessionInvalid
	}
	return common.CompanyGrant{AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, IDToken: token.IDToken, Subject: sub, Nonce: previous.Nonce, SSOExpiresAt: deadline, AccessExpiresAt: now + min(token.ExpiresIn, deadline-now)}, nil
}
