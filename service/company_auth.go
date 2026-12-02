package service

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth/company"
	"github.com/QuantumNous/new-api/service/companysession"
	"github.com/gin-gonic/gin"
)

var CompanyProtocol = company.NewClient(nil)

func CompanyStore() (*companysession.Store, error) {
	if !common.RedisEnabled || common.RDB == nil || common.CryptoSecret == "" {
		return nil, common.CompanyAuthUnavailable
	}
	return companysession.NewStore(common.RDB, common.CryptoSecret)
}

type CompanyAccessResult struct {
	Identity AuthIdentity
	Subject  *common.CompanySubject
	Err      error
}

// CompanyHTTPError exposes only a stable class of error to the dashboard.
func CompanyHTTPError(err error) (int, common.CompanyErrorCode) {
	switch {
	case errors.Is(err, common.CompanySessionInvalid), errors.Is(err, common.CompanyRefreshUncertain):
		return 401, common.CompanySessionInvalid
	case errors.Is(err, common.CompanyAccessDenied):
		return 403, common.CompanyAccessDenied
	default:
		return 503, common.CompanyAuthUnavailable
	}
}

func ResolveCompanyChallengeAccess(ctx context.Context, grant common.CompanyGrant, expectedSubject string) (common.CompanySubject, error) {
	if grant.Subject == "" || grant.Subject != expectedSubject {
		return common.CompanySubject{}, common.CompanySessionInvalid
	}
	subject, err := CompanyProtocol.UserInfo(ctx, grant)
	if err != nil {
		return common.CompanySubject{}, err
	}
	if len(subject.Capabilities()) == 0 {
		return subject, common.CompanyAccessDenied
	}
	return subject, nil
}

// ResolveCompanyAccess returns nil for an independent local account. Repeat
// checks in a handler and its middleware share only this request's result.
func ResolveCompanyAccess(c *gin.Context, identity AuthIdentity) (*common.CompanySubject, error) {
	const contextKey = "company_oidc_access"
	if value, ok := c.Get(contextKey); ok {
		if result, ok := value.(CompanyAccessResult); ok && result.Identity == identity {
			return result.Subject, result.Err
		}
	}
	result := CompanyAccessResult{Identity: identity}
	result.Subject, result.Err = currentCompanyAccess(c.Request.Context(), identity)
	c.Set(contextKey, result)
	return result.Subject, result.Err
}

func currentCompanyAccess(ctx context.Context, identity AuthIdentity) (*common.CompanySubject, error) {
	if identity.UserID <= 0 {
		return nil, common.CompanySessionInvalid
	}
	binding, err := model.CompanyBindingForUser(model.DB.WithContext(ctx), identity.UserID)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	if binding == nil {
		return nil, nil
	}
	if !binding.Enabled {
		return nil, common.CompanyAccessDenied
	}
	if identity.SessionID == "" {
		return nil, common.CompanyAccessDenied
	}
	if _, ok := model.ParseAccessTokenSessionID(identity.SessionID); ok {
		return nil, common.CompanyAccessDenied
	}
	sid, _, err := ValidateLoginSession(identity)
	if err != nil {
		if errors.Is(err, ErrLoginSessionRevoked) || errors.Is(err, ErrLoginSessionInvalid) {
			return nil, common.CompanySessionInvalid
		}
		return nil, common.CompanyAuthUnavailable
	}
	if sid.LoginMethod != "oauth:"+common.CompanyProviderSlug {
		return nil, common.CompanyAccessDenied
	}
	store, err := CompanyStore()
	if err != nil {
		return nil, err
	}
	grant, err := store.Current(ctx, identity.SessionID, identity.UserID, CompanyProtocol.Refresh)
	var subject common.CompanySubject
	if err == nil {
		subject, err = ResolveCompanyChallengeAccess(ctx, grant, binding.ProviderUserId)
	}
	if errors.Is(err, common.CompanySessionInvalid) || errors.Is(err, common.CompanyRefreshUncertain) {
		if _, revokeErr := model.RevokeUserSession(identity.UserID, identity.SessionID, "company_session_invalid"); revokeErr != nil {
			return nil, common.CompanyAuthUnavailable
		}
		if revokeErr := store.Revoke(ctx, identity.SessionID); revokeErr != nil {
			return nil, common.CompanyAuthUnavailable
		}
	}
	if err != nil {
		return nil, err
	}
	return &subject, nil
}
