package controller

import (
	"encoding/json"
	"errors"
	"github.com/QuantumNous/new-api/service/companysession"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	passkeysvc "github.com/QuantumNous/new-api/service/passkey"
	"github.com/gin-gonic/gin"
	"github.com/go-webauthn/webauthn/protocol"
	webauthnlib "github.com/go-webauthn/webauthn/webauthn"
)

func VerifyLogin(c *gin.Context) {
	var request struct {
		FlowToken string `json:"flow_token"`
		Method    string `json:"method"`
		Code      string `json:"code"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" || request.Code == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if request.Method == "" {
		request.Method = service.VerificationMethodTwoFA
	}
	if request.Method != service.VerificationMethodTwoFA {
		writeSecurityOperationError(c, service.ErrProofMethod)
		return
	}
	v, err := service.RequireLoginVerification(request.FlowToken, service.VerificationMethodTwoFA)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	pending, err := companyChallengeAccess(c, v, request.FlowToken)
	if err != nil {
		companyFailure(c, err, "challenge_verify", v.State.UserID)
		return
	}
	if err := service.VerifyLoginFactor(v, request.Code); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	finishLoginVerification(c, request.FlowToken, v, service.VerificationMethodTwoFA, pending)
}

func LoginPasskeyBegin(c *gin.Context) {
	var request struct {
		FlowToken string `json:"flow_token"`
		RPID      string `json:"rp_id"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	verification, err := service.RequireLoginVerification(request.FlowToken, service.VerificationMethodPasskey)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if _, err := companyChallengeAccess(c, verification, request.FlowToken); err != nil {
		companyFailure(c, err, "passkey_begin", verification.State.UserID)
		return
	}
	credential, err := model.GetPasskeyByUserID(verification.State.UserID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	credentialRPID := ""
	if credential.RPID != nil {
		credentialRPID = *credential.RPID
	}
	wa, rpIDs, err := passkeysvc.BuildLoginWebAuthn(c.Request, request.RPID, credentialRPID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	user := &model.User{Id: verification.State.UserID}
	options, sessionData, err := wa.BeginLogin(passkeysvc.NewWebAuthnUser(user, credential), webauthnlib.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	token, expiresAt, err := passkeysvc.CreateSessionDataFlow(model.AuthFlowPurposeLoginPasskey, passkeysvc.FlowSecurity{
		AuthSessionIdentity: model.AuthSessionIdentity{UserID: user.Id, UserAuthVersion: verification.State.AuthVersion},
		LoginFlowID:         verification.Flow.Id, LoginExpiresAt: verification.Flow.ExpiresAt.Unix(),
	}, sessionData)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"flow_token": token, "expires_at": expiresAt, "options": options, "rp_ids": rpIDs})
}

func LoginPasskeyFinish(c *gin.Context) {
	var request struct {
		FlowToken        string          `json:"flow_token"`
		PasskeyFlowToken string          `json:"passkey_flow_token"`
		Credential       json.RawMessage `json:"credential"`
	}
	if common.DecodeJson(c.Request.Body, &request) != nil || request.FlowToken == "" || request.PasskeyFlowToken == "" || len(request.Credential) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	verification, err := service.RequireLoginVerification(request.FlowToken, service.VerificationMethodPasskey)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	pending, err := companyChallengeAccess(c, verification, request.FlowToken)
	if err != nil {
		companyFailure(c, err, "passkey_finish", verification.State.UserID)
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(request.Credential)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	identity := model.AuthSessionIdentity{UserID: verification.State.UserID, UserAuthVersion: verification.State.AuthVersion}
	sessionData, security, err := passkeysvc.PopSessionDataFlow(request.PasskeyFlowToken, model.AuthFlowPurposeLoginPasskey, identity)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	c.Set("passkey_rp_id", sessionData.RelyingPartyID)
	if security.LoginFlowID != verification.Flow.Id || sessionData.UserVerification != protocol.VerificationRequired {
		writeSecurityOperationError(c, model.ErrAuthFlowInvalid)
		return
	}
	credential, err := model.GetPasskeyByUserID(identity.UserID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	wa, err := passkeysvc.BuildWebAuthnForRPID(c.Request, sessionData.RelyingPartyID)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if credential.RPID != nil && *credential.RPID != "" && *credential.RPID != sessionData.RelyingPartyID {
		writeSecurityOperationError(c, service.ErrVerificationFailed)
		return
	}
	validated, err := wa.ValidateLogin(passkeysvc.NewWebAuthnUser(&model.User{Id: identity.UserID}, credential), *sessionData, parsed)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if err := model.UpdatePasskeyAssertionState(identity.UserID, validated, time.Now(), sessionData.RelyingPartyID); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	finishLoginVerification(c, request.FlowToken, verification, service.VerificationMethodPasskey, pending)
}

func completeVerifiedLoginResponse(c *gin.Context, bundle *service.AuthBundle, method string, migration *service.LegacyGitHubMigration) {
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	user, err := model.GetSelfUserById(identity.UserID)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}
	c.Set("login_verification_method", method)
	if migration != nil {
		// The legacy GitHub binding was rewritten together with this session.
		notificationFailed := service.NotifyAccountSecurityChange(service.AccountMailLanguage(c, user.Id), user.Email, i18n.MsgSecurityEventLoginLinked, map[string]any{"Provider": "GitHub"}) != nil
		recordLegacyGitHubBindingAudit(c, user, true, map[string]any{
			"legacy_id": migration.LegacyID, "provider_user_id": migration.GitHubID,
			"verification_method": method, "notification_failed": notificationFailed,
		})
	}
	writeLoginResponse(c, user, bundle)
}

// companyChallengeAccess uses both the already-authenticated local factor
// challenge and its original browser. An ordinary login needs no upstream call.
type companyChallenge struct {
	store   *companysession.Store
	browser string
	subject common.CompanySubject
	grant   common.CompanyGrant
}

func companyChallengeAccess(c *gin.Context, v *service.LoginVerification, flowToken string) (*companyChallenge, error) {
	if !v.IsCompanyLogin() {
		return nil, nil
	}
	store, err := service.CompanyStore()
	if err != nil {
		return nil, err
	}
	browser, _ := c.Cookie(companysession.CookieName)
	grant, uid, err := store.Challenge(c.Request.Context(), browser, flowToken)
	if err != nil {
		return nil, err
	}
	if uid != v.State.UserID {
		return nil, common.CompanySessionInvalid
	}
	binding, err := model.CompanyBindingForUser(model.DB.WithContext(c.Request.Context()), uid)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	if binding == nil || !binding.Enabled {
		return nil, common.CompanyAccessDenied
	}
	subject, err := service.ResolveCompanyChallengeAccess(c.Request.Context(), grant, binding.ProviderUserId)
	if err != nil {
		return nil, err
	}
	return &companyChallenge{store: store, browser: browser, subject: subject, grant: grant}, nil
}

func CancelCompanyLoginVerification(c *gin.Context) {
	setAuthNoStore(c)
	var req struct {
		FlowToken string `json:"flow_token"`
	}
	if common.DecodeJson(c.Request.Body, &req) != nil || req.FlowToken == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	store, err := service.CompanyStore()
	if err != nil {
		companyFailure(c, err, "cancel", 0)
		return
	}
	browser, _ := c.Cookie(companysession.CookieName)
	if err = store.CancelChallenge(c.Request.Context(), browser, req.FlowToken); err != nil {
		companyFailure(c, err, "cancel", 0)
		return
	}
	_, err = model.ConsumeAuthFlow(req.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification})
	if err != nil && !errors.Is(err, model.ErrAuthFlowConsumed) && !errors.Is(err, model.ErrAuthFlowExpired) && !errors.Is(err, model.ErrAuthFlowInvalid) {
		companyFailure(c, common.CompanyAuthUnavailable, "cancel", 0)
		return
	}
	common.ApiSuccess(c, nil)
}

func finishLoginVerification(c *gin.Context, flowToken string, verification *service.LoginVerification, method string, pending *companyChallenge) {
	bundle, migration, err := service.CompleteLoginVerification(flowToken, verification, method, c.ClientIP(), c.Request.UserAgent())
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if pending == nil {
		completeVerifiedLoginResponse(c, bundle, method, migration)
		return
	}
	uid := verification.State.UserID
	user, err := model.GetSelfUserById(uid)
	if err == nil {
		err = pending.store.FinishChallenge(c.Request.Context(), pending.browser, flowToken, bundle.Session.SID, uid, bundle.Session.ExpiresAt, pending.grant)
	}
	if err != nil {
		_, _ = model.RevokeUserSession(uid, bundle.Session.SID, "company_attach_failed")
		companyFailure(c, err, "challenge_attach", uid)
		return
	}
	c.Set("login_verification_method", method)
	writeVerifiedLogin(c, user, bundle, &pending.subject)
}
