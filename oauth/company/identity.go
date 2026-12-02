package company

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/coreos/go-oidc/v3/oidc"
)

var (
	decimalID    = regexp.MustCompile(`^[1-9][0-9]*$`)
	resourceCode = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)
	pkceVerifier = regexp.MustCompile(`^[0-9A-Za-z._~-]{43,128}$`)
)

// signingKey resolves only a named RS256 signature key. A cache miss causes
// one remote fetch; an absent key after that is a rejected token.
func (c *Client) signingKey(ctx context.Context, endpoint, kid string) (*rsa.PublicKey, error) {
	c.keysMu.Lock()
	defer c.keysMu.Unlock()
	if key := c.keys[kid]; key != nil && time.Now().Before(c.keysUntil) {
		return key, nil
	}
	var set struct {
		Keys []struct {
			Kid string   `json:"kid"`
			Kty string   `json:"kty"`
			Alg string   `json:"alg"`
			Use string   `json:"use"`
			Ops []string `json:"key_ops"`
			N   string   `json:"n"`
			E   string   `json:"e"`
		} `json:"keys"`
	}
	if err := c.request(ctx, endpoint, nil, "", &set); err != nil || set.Keys == nil {
		return nil, common.CompanyAuthUnavailable
	}
	keys := make(map[string]*rsa.PublicKey, len(set.Keys))
	for _, jwk := range set.Keys {
		if jwk.Kid == "" || jwk.Kty != "RSA" || jwk.Use != "sig" || jwk.Alg != "RS256" || (jwk.Ops != nil && !slices.Contains(jwk.Ops, "verify")) {
			continue
		}
		n, nerr := base64.RawURLEncoding.DecodeString(jwk.N)
		e, eerr := base64.RawURLEncoding.DecodeString(jwk.E)
		modulus := new(big.Int).SetBytes(n)
		exponent := new(big.Int).SetBytes(e)
		if nerr != nil || eerr != nil || modulus.BitLen() < 2048 || modulus.Bit(0) == 0 || exponent.BitLen() > 31 || exponent.Int64() < 3 || exponent.Bit(0) == 0 || keys[jwk.Kid] != nil {
			return nil, common.CompanyAuthUnavailable
		}
		keys[jwk.Kid] = &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}
	}
	c.keys, c.keysUntil = keys, time.Now().Add(5*time.Minute)
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, common.CompanySessionInvalid
}

func (c *Client) verifyIDToken(ctx context.Context, jwks, raw, access, nonce string) (string, error) {
	encoded, _, ok := strings.Cut(raw, ".")
	headerBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	var header struct {
		Kid string `json:"kid"`
		Alg string `json:"alg"`
	}
	if !ok || err != nil || common.Unmarshal(headerBytes, &header) != nil || header.Alg != oidc.RS256 || strings.TrimSpace(header.Kid) == "" {
		return "", common.CompanySessionInvalid
	}
	key, err := c.signingKey(ctx, jwks, header.Kid)
	if err != nil {
		return "", err
	}
	verifier := oidc.NewVerifier(common.CompanyIssuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{key}}, &oidc.Config{ClientID: common.CompanyClientID, SupportedSigningAlgs: []string{oidc.RS256}})
	id, err := verifier.Verify(ctx, raw)
	if err != nil {
		logger.LogWarn(ctx, "Company OIDC ID token signature or standard claims failed verification")
		return "", common.CompanySessionInvalid
	}
	now := time.Now()
	if !decimalID.MatchString(id.Subject) || id.IssuedAt.Unix() <= 0 || !id.Expiry.After(now) || !id.Expiry.After(id.IssuedAt) {
		logger.LogWarn(ctx, "Company OIDC ID token has an invalid subject or validity interval")
		return "", common.CompanySessionInvalid
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		logger.LogWarn(ctx, "Company OIDC ID token nonce mismatch")
		return "", common.CompanySessionInvalid
	}
	var claims struct {
		AZP  common.RawMessage `json:"azp"`
		Hash common.RawMessage `json:"at_hash"`
	}
	if err := id.Claims(&claims); err != nil {
		return "", common.CompanySessionInvalid
	}
	if claims.AZP != nil || len(id.Audience) > 1 {
		var party string
		if common.Unmarshal(claims.AZP, &party) != nil || party != common.CompanyClientID {
			return "", common.CompanySessionInvalid
		}
	}
	if claims.Hash != nil && id.VerifyAccessToken(access) != nil {
		return "", common.CompanySessionInvalid
	}
	return id.Subject, nil
}

type userInfo struct {
	Sub            string                       `json:"sub"`
	UserID         string                       `json:"user_id"`
	Name           string                       `json:"name"`
	PlatformCode   string                       `json:"platform_code"`
	Codes          []common.CompanyResourceCode `json:"resource_codes"`
	DepartmentID   common.RawMessage            `json:"department_id"`
	DepartmentName common.RawMessage            `json:"department_name"`
	FeishuUserID   *string                      `json:"feishu_user_id"`
	FeishuJobTitle *string                      `json:"feishu_job_title"`
	Permissions    common.RawMessage            `json:"permissions"`
}

func (info *userInfo) valid() bool {
	if !decimalID.MatchString(info.Sub) || !decimalID.MatchString(info.UserID) || strings.TrimSpace(info.Name) == "" || strings.TrimSpace(info.PlatformCode) == "" || len(info.PlatformCode) > 64 || info.Codes == nil {
		return false
	}
	for _, code := range info.Codes {
		if !resourceCode.MatchString(string(code)) {
			return false
		}
	}
	if info.DepartmentID != nil {
		var id string
		if common.Unmarshal(info.DepartmentID, &id) != nil || !decimalID.MatchString(id) {
			return false
		}
	}
	if info.DepartmentName != nil {
		var name string
		if common.Unmarshal(info.DepartmentName, &name) != nil || strings.TrimSpace(name) == "" {
			return false
		}
	}
	if info.Permissions != nil {
		var catalog []struct {
			Code   string `json:"code"`
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		if common.Unmarshal(info.Permissions, &catalog) != nil || catalog == nil {
			return false
		}
		for _, item := range catalog {
			if !resourceCode.MatchString(item.Code) || strings.TrimSpace(item.Name) == "" || (item.Status != "ENABLED" && item.Status != "DISABLED") {
				return false
			}
		}
	}
	return true
}

func (c *Client) UserInfo(ctx context.Context, grant common.CompanyGrant) (common.CompanySubject, error) {
	if grant.AccessToken == "" || !decimalID.MatchString(grant.Subject) || grant.SSOExpiresAt <= time.Now().Unix() || grant.AccessExpiresAt <= time.Now().Unix() {
		return common.CompanySubject{}, common.CompanySessionInvalid
	}
	data, err := c.discover(ctx)
	if err != nil {
		return common.CompanySubject{}, err
	}
	var info userInfo
	if err := c.request(ctx, data.UserInfo, nil, grant.AccessToken, &info); err != nil {
		return common.CompanySubject{}, err
	}
	if !info.valid() {
		return common.CompanySubject{}, common.CompanyAuthUnavailable
	}
	if info.Sub != info.UserID || info.Sub != grant.Subject || info.PlatformCode != common.CompanyClientID {
		return common.CompanySubject{}, common.CompanySessionInvalid
	}
	return common.CompanySubject{Issuer: common.CompanyIssuer, Sub: info.Sub, Name: info.Name, ResourceCodes: info.Codes}, nil
}
