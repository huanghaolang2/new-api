package companysession

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type AttemptStatus string

const (
	Pending    AttemptStatus = "pending"
	Claimed    AttemptStatus = "claimed"
	Expired    AttemptStatus = "expired"
	Processing AttemptStatus = "processing"
	Superseded AttemptStatus = "superseded"
	Completed  AttemptStatus = "completed"
	Challenged AttemptStatus = "challenged"
	Stopped    AttemptStatus = "stopped"
)

// Attempt is server-owned. Ticket is the exclusive right to finish a callback;
// only the matching winning Claim receives the PKCE verifier.
type Attempt struct {
	Status                                    AttemptStatus
	Ticket, Nonce, Verifier, RedirectURI, SID string
	ProviderID, UserID                        int
	ExpiresAt                                 int64
}
type loginRound struct {
	Attempt
	StateKey, PreviousKey, ChallengeKey string
	Until                               int64
}
type attemptSecret struct{ Nonce, Verifier string }
type challengeData struct {
	RoundKey string
	UserID   int
	Grant    common.CompanyGrant
}

func (s *Store) Start(ctx context.Context, state string, providerID int, redirectURI string, expiresAt int64) (string, Attempt, error) {
	if state == "" || providerID <= 0 || redirectURI == "" || expiresAt <= time.Now().Unix() {
		return "", Attempt{}, common.CompanySessionInvalid
	}
	browser := randomHandle()
	round := loginRound{Attempt: Attempt{ProviderID: providerID, RedirectURI: redirectURI}, Until: time.Now().Add(roundLifetime).Unix()}
	a, err := s.newAttempt(ctx, browser, state, expiresAt, "", round)
	if err != nil {
		return "", Attempt{}, err
	}
	return browser, a, nil
}

func (s *Store) newAttempt(ctx context.Context, browser, state string, expiresAt int64, old string, round loginRound) (Attempt, error) {
	round.Status = Pending
	round.Ticket = ""
	round.PreviousKey = round.StateKey
	round.StateKey = s.key("state", state)
	round.ExpiresAt = min(expiresAt, round.Until)
	secret := attemptSecret{Nonce: randomHandle(), Verifier: randomHandle()}
	key := s.key("round", browser)
	err := s.commit(ctx, change{key, old, round, round.Until}, change{s.key("attempt", browser+"\x00"+state), "", secret, round.ExpiresAt})
	if err != nil {
		return Attempt{}, err
	}
	a := round.Attempt
	a.Nonce, a.Verifier = secret.Nonce, secret.Verifier
	return a, nil
}

func (s *Store) round(ctx context.Context, browser string) (loginRound, string, error) {
	if browser == "" {
		return loginRound{}, "", common.CompanyAccessDenied
	}
	var r loginRound
	old, err := s.read(ctx, s.key("round", browser), &r)
	if err == common.CompanySessionInvalid {
		return r, "", common.CompanyAccessDenied
	}
	return r, old, err
}

func (s *Store) Claim(ctx context.Context, browser, state string) (Attempt, error) {
	if state == "" {
		return Attempt{}, common.CompanyAccessDenied
	}
	stateKey := s.key("state", state)
	for range 3 {
		r, old, err := s.round(ctx, browser)
		if err != nil {
			return Attempt{}, err
		}
		if r.PreviousKey == stateKey {
			return Attempt{Status: Superseded}, nil
		}
		if r.StateKey != stateKey {
			return Attempt{}, common.CompanyAccessDenied
		}
		if r.Status != Pending {
			a := r.Attempt
			a.Ticket = ""
			return a, nil
		}
		key := s.key("attempt", browser+"\x00"+state)
		var secret attemptSecret
		material, err := s.read(ctx, key, &secret)
		if err != nil && err != common.CompanySessionInvalid {
			return Attempt{}, err
		}
		r.Status, r.Ticket = Processing, randomHandle()
		changes := []change{{s.key("round", browser), old, r, r.Until}}
		if material != "" {
			changes = append(changes, change{key: key, old: material})
		}
		ok, err := s.update(ctx, changes...)
		if err != nil {
			return Attempt{}, err
		}
		if !ok {
			continue
		}
		a := r.Attempt
		if material == "" || r.ExpiresAt <= time.Now().Unix() {
			a.Status = Expired
			return a, nil
		}
		a.Status, a.Nonce, a.Verifier = Claimed, secret.Nonce, secret.Verifier
		return a, nil
	}
	return Attempt{}, common.CompanyAuthUnavailable
}

func (s *Store) owned(ctx context.Context, browser, state, ticket string) (loginRound, string, error) {
	r, old, err := s.round(ctx, browser)
	if err != nil {
		return r, "", err
	}
	if state == "" || ticket == "" || r.StateKey != s.key("state", state) || r.Status != Processing || r.Ticket != ticket {
		return r, "", common.CompanyAccessDenied
	}
	return r, old, nil
}

func (s *Store) Retry(ctx context.Context, browser, oldState, ticket, newState string, expiresAt int64) (Attempt, error) {
	r, old, err := s.owned(ctx, browser, oldState, ticket)
	if err != nil {
		return Attempt{}, err
	}
	if r.PreviousKey != "" {
		r.Status, r.Ticket = Stopped, ""
		err = s.commit(ctx, change{s.key("round", browser), old, r, r.Until})
		return Attempt{Status: Stopped}, err
	}
	if newState == "" || oldState == newState || expiresAt <= time.Now().Unix() {
		return Attempt{}, common.CompanySessionInvalid
	}
	return s.newAttempt(ctx, browser, newState, expiresAt, old, r)
}

func (s *Store) Stop(ctx context.Context, browser, state, ticket string) error {
	r, old, err := s.owned(ctx, browser, state, ticket)
	if err != nil {
		return err
	}
	r.Status, r.Ticket = Stopped, ""
	return s.commit(ctx, change{s.key("round", browser), old, r, r.Until})
}

func (s *Store) StageChallenge(ctx context.Context, browser, state, ticket, challenge string, userID int, expiresAt int64, grant common.CompanyGrant) error {
	r, old, err := s.owned(ctx, browser, state, ticket)
	if err != nil {
		return err
	}
	if challenge == "" || !usableGrant(grant, userID, expiresAt) {
		return common.CompanySessionInvalid
	}
	rkey := s.key("round", browser)
	r.Status, r.Ticket, r.ChallengeKey = Challenged, "", s.key("challenge", challenge)
	pending := challengeData{RoundKey: rkey, UserID: userID, Grant: grant}
	return s.commit(ctx, change{rkey, old, r, r.Until}, change{r.ChallengeKey, "", pending, min(expiresAt, r.Until, grant.SSOExpiresAt)})
}

func (s *Store) readChallenge(ctx context.Context, browser, challenge string, r loginRound) (challengeData, string, error) {
	var p challengeData
	if challenge == "" || r.Status != Challenged || r.ChallengeKey != s.key("challenge", challenge) {
		return p, "", common.CompanyAccessDenied
	}
	raw, err := s.read(ctx, r.ChallengeKey, &p)
	if err == nil && p.RoundKey != s.key("round", browser) {
		return p, "", common.CompanyAccessDenied
	}
	return p, raw, err
}

func (s *Store) Challenge(ctx context.Context, browser, challenge string) (common.CompanyGrant, int, error) {
	r, _, err := s.round(ctx, browser)
	if err != nil {
		return common.CompanyGrant{}, 0, err
	}
	p, _, err := s.readChallenge(ctx, browser, challenge, r)
	if err != nil {
		return common.CompanyGrant{}, 0, err
	}
	return p.Grant, p.UserID, nil
}

func (s *Store) CancelChallenge(ctx context.Context, browser, challenge string) error {
	for range 2 {
		r, old, err := s.round(ctx, browser)
		if err != nil {
			return err
		}
		if challenge != "" && r.Status == Stopped && r.ChallengeKey == s.key("challenge", challenge) {
			return nil
		}
		_, raw, err := s.readChallenge(ctx, browser, challenge, r)
		if err == common.CompanySessionInvalid {
			continue
		}
		if err != nil {
			return err
		}
		r.Status = Stopped
		ok, err := s.update(ctx, change{s.key("round", browser), old, r, r.Until}, change{key: r.ChallengeKey, old: raw})
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return common.CompanySessionInvalid
}

func (s *Store) FinishLogin(ctx context.Context, browser, state, ticket, sid string, userID int, sidExpiresAt int64, grant common.CompanyGrant) error {
	r, old, err := s.owned(ctx, browser, state, ticket)
	if err != nil {
		return err
	}
	return s.finish(ctx, browser, r, old, sid, userID, sidExpiresAt, grant, nil)
}

func (s *Store) FinishChallenge(ctx context.Context, browser, challenge, sid string, userID int, sidExpiresAt int64, grant common.CompanyGrant) error {
	r, old, err := s.round(ctx, browser)
	if err != nil {
		return err
	}
	p, raw, err := s.readChallenge(ctx, browser, challenge, r)
	if err != nil {
		return err
	}
	if p.UserID != userID || p.Grant.Subject != grant.Subject || p.Grant.Nonce != grant.Nonce || grant.SSOExpiresAt > p.Grant.SSOExpiresAt {
		return common.CompanySessionInvalid
	}
	return s.finish(ctx, browser, r, old, sid, userID, sidExpiresAt, grant, []change{{key: r.ChallengeKey, old: raw}})
}

func (s *Store) finish(ctx context.Context, browser string, r loginRound, old, sid string, userID int, sidExpiresAt int64, grant common.CompanyGrant, changes []change) error {
	activate, err := s.activation(sid, userID, sidExpiresAt, grant)
	if err != nil {
		return err
	}
	r.Status, r.Ticket, r.UserID, r.SID = Completed, "", userID, sid
	return s.commit(ctx, append(changes, change{s.key("round", browser), old, r, r.Until}, activate)...)
}
