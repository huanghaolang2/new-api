package companysession

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

type sidCredentials struct {
	UserID int
	Until  int64
	Grant  common.CompanyGrant
	// Nonzero once a process exclusively owns this credential generation.
	// Losing the owner cannot make an already-sent refresh safe to repeat.
	RefreshDeadline int64
}

func usableGrant(g common.CompanyGrant, userID int, until int64) bool {
	return userID > 0 && until > time.Now().Unix() && g.SSOExpiresAt > time.Now().Unix() &&
		g.Subject != "" && g.Nonce != "" && g.AccessToken != "" && g.RefreshToken != "" && g.IDToken != "" &&
		g.AccessExpiresAt > 0 && g.AccessExpiresAt <= g.SSOExpiresAt
}

func (s *Store) activation(sid string, userID int, sidExpiresAt int64, grant common.CompanyGrant) (change, error) {
	if sid == "" || !usableGrant(grant, userID, sidExpiresAt) {
		return change{}, common.CompanySessionInvalid
	}
	entry := sidCredentials{UserID: userID, Until: min(sidExpiresAt, grant.SSOExpiresAt), Grant: grant}
	return change{s.key("sid", sid), "", entry, entry.Until}, nil
}

func (s *Store) Activate(ctx context.Context, sid string, userID int, sidExpiresAt int64, grant common.CompanyGrant) error {
	entry, err := s.activation(sid, userID, sidExpiresAt, grant)
	if err != nil {
		return err
	}
	return s.commit(ctx, entry)
}

// The fence outlives any outstanding login round; preserve a longer existing
// session TTL. In particular, revoke-before-attach must defeat SET-if-absent.
var revokeSID = redis.NewScript(`
local ttl=redis.call("PTTL",KEYS[1])
redis.call("SET",KEYS[1],ARGV[1],"PX",math.max(ttl,tonumber(ARGV[2])))
return 1`)

func (s *Store) Revoke(ctx context.Context, sid string) error {
	if sid == "" {
		return common.CompanySessionInvalid
	}
	if err := revokeSID.Run(ctx, s.db, []string{s.key("sid", sid)}, revoked, roundLifetime.Milliseconds()).Err(); err != nil {
		return common.CompanyAuthUnavailable
	}
	return nil
}

func (s *Store) Current(ctx context.Context, sid string, userID int, refresh func(context.Context, common.CompanyGrant) (common.CompanyGrant, error)) (common.CompanyGrant, error) {
	if sid == "" || userID <= 0 {
		return common.CompanyGrant{}, common.CompanySessionInvalid
	}
	key := s.key("sid", sid)
	for {
		var entry sidCredentials
		raw, err := s.read(ctx, key, &entry)
		if err != nil {
			return common.CompanyGrant{}, err
		}
		now := time.Now()
		if userID != entry.UserID || entry.Until <= now.Unix() {
			return common.CompanyGrant{}, common.CompanySessionInvalid
		}
		if entry.RefreshDeadline != 0 {
			if entry.RefreshDeadline <= now.UnixMilli() {
				// A crashed owner leaves a consumed-or-uncertain generation.
				// Only invalidate this exact observed value; logout/new data wins.
				removed, err := s.update(ctx, change{key, raw, revokedFence{}, entry.Until})
				if err != nil {
					return common.CompanyGrant{}, err
				}
				if !removed {
					continue
				}
				return common.CompanyGrant{}, common.CompanyRefreshUncertain
			}
			timer := time.NewTimer(20 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return common.CompanyGrant{}, common.CompanyAuthUnavailable
			case <-timer.C:
				continue
			}
		}
		if entry.Grant.AccessExpiresAt > now.Unix() {
			return entry.Grant, nil
		}
		if refresh == nil {
			return common.CompanyGrant{}, common.CompanyAuthUnavailable
		}
		entry.RefreshDeadline = now.Add(refreshLease).UnixMilli()
		// Retain the exact encrypted claim as the generation identifier.
		plain, err := common.Marshal(entry)
		if err != nil {
			return common.CompanyGrant{}, common.CompanyAuthUnavailable
		}
		owned := s.aead.Seal(nil, nil, plain, []byte(key))
		ok, err := compareAndSwap.Run(ctx, s.db, []string{key}, raw, owned, entry.Until).Int()
		if err != nil {
			return common.CompanyGrant{}, common.CompanyAuthUnavailable
		}
		if ok == 0 {
			continue
		}
		next, refreshErr := refresh(ctx, entry.Grant)
		if refreshErr == nil && (!usableGrant(next, userID, entry.Until) || next.Subject != entry.Grant.Subject ||
			next.Nonce != entry.Grant.Nonce || next.SSOExpiresAt > entry.Grant.SSOExpiresAt || next.AccessExpiresAt <= time.Now().Unix()) {
			refreshErr = common.CompanySessionInvalid
		}
		// A cancelled HTTP request must still settle or invalidate the owned
		// generation. A late result never overwrites a revocation fence.
		settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		update := change{key, string(owned), revokedFence{}, entry.Until}
		switch {
		case refreshErr == nil:
			entry.Grant, entry.Until = next, min(entry.Until, next.SSOExpiresAt)
			entry.RefreshDeadline = 0
			update.next, update.until = entry, entry.Until
		case errors.Is(refreshErr, common.CompanyAuthUnavailable), errors.Is(refreshErr, common.CompanyAccessDenied):
			// The protocol client uses these only for a known failure with no
			// ambiguous refresh consumption. Leave the session recoverable.
			entry.RefreshDeadline = 0
			update.next, update.until = entry, entry.Until
		case !errors.Is(refreshErr, common.CompanySessionInvalid):
			refreshErr = common.CompanyRefreshUncertain
		}
		committed, err := s.update(settleCtx, update)
		cancel()
		if err != nil {
			return common.CompanyGrant{}, common.CompanyRefreshUncertain
		}
		if !committed {
			return common.CompanyGrant{}, common.CompanySessionInvalid
		}
		if refreshErr != nil {
			return common.CompanyGrant{}, refreshErr
		}
		return next, nil
	}
}
