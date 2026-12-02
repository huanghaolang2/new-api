package common

import "slices"

const (
	CompanyIssuer              = "https://ai.chuangyedaosheng.com/identity/oidc"
	CompanyClientID            = "ai-gateway"
	CompanyProviderSlug        = "company"
	CompanyLoginMode           = "company_oidc"
	AuthStyleCompanyPublicPKCE = 3
)

type CompanyResourceCode string

const (
	CompanyPlatformAccount CompanyResourceCode = "platform_account"
	CompanyPlatformAdmin   CompanyResourceCode = "platform_admin"
)

type CompanyCapability string

const (
	CompanyPersonalRead CompanyCapability = "personal_read"
	CompanyKeyIssue     CompanyCapability = "key_issue"
)

// CompanySubject is the identity obtained after validating the issuer, subject
// and platform binding. Only capabilities derived from ResourceCodes authorize
// console actions.
type CompanySubject struct {
	Issuer        string
	Sub           string
	Name          string
	ResourceCodes []CompanyResourceCode
}

func (s CompanySubject) Capabilities() []CompanyCapability {
	if s.Issuer != CompanyIssuer || s.Sub == "" || s.ResourceCodes == nil {
		return nil
	}
	capabilities := []CompanyCapability{CompanyPersonalRead}
	if slices.Contains(s.ResourceCodes, CompanyPlatformAdmin) {
		capabilities = append(capabilities, CompanyKeyIssue)
	}
	return capabilities
}

// CompanyGrant is server-side material for the encrypted transaction or SID
// store. It must never be placed in the dashboard authentication response.
type CompanyGrant struct {
	AccessToken     string
	RefreshToken    string
	IDToken         string
	Nonce           string
	Subject         string
	AccessExpiresAt int64
	SSOExpiresAt    int64
}

type CompanyErrorCode string

const (
	CompanySessionInvalid   CompanyErrorCode = "COMPANY_SESSION_INVALID"
	CompanyAccessDenied     CompanyErrorCode = "COMPANY_ACCESS_DENIED"
	CompanyAuthUnavailable  CompanyErrorCode = "COMPANY_AUTH_UNAVAILABLE"
	CompanyRefreshUncertain CompanyErrorCode = "COMPANY_REFRESH_UNCERTAIN"
)

func (code CompanyErrorCode) Error() string { return string(code) }
