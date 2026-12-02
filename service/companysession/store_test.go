package companysession

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompanyCredentialLifecycle(t *testing.T) {
	endpoint := os.Getenv("COMPANY_TEST_REDIS_URL")
	if endpoint == "" {
		t.Skip("set COMPANY_TEST_REDIS_URL to run the isolated Redis lifecycle tests")
	}
	options, err := redis.ParseURL(endpoint)
	require.NoError(t, err)
	options.MaxRetries = -1
	client := redis.NewClient(options)
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	require.NoError(t, client.Ping(ctx).Err())
	secret := randomHandle()
	store, err := NewStore(client, secret)
	require.NoError(t, err)
	other, err := NewStore(client, secret)
	require.NoError(t, err)
	start := time.Now().Unix()
	until := start + 900
	const userID = 81
	const redirectURI = "http://localhost:10666/oauth/company"
	grant := common.CompanyGrant{Nonce: randomHandle(), Subject: "42", AccessToken: "access-" + randomHandle(), RefreshToken: "refresh-" + randomHandle(), IDToken: "id-" + randomHandle(), AccessExpiresAt: start + 180, SSOExpiresAt: until}

	t.Run("browser ownership, one recovery, bounded lifetime", func(t *testing.T) {
		state := randomHandle()
		browser, a, err := store.Start(ctx, state, 4, redirectURI, start+120)
		require.NoError(t, err)
		require.NotEmpty(t, a.Nonce)
		require.Len(t, a.Verifier, 43)
		c := BrowserCookie(browser, false)
		assert.True(t, c.HttpOnly)
		assert.False(t, c.Secure)
		assert.Equal(t, "/", c.Path)
		assert.True(t, BrowserCookie(browser, true).Secure)
		key := store.key("round", browser)
		initialExpiry, err := client.Do(ctx, "EXPIRETIME", key).Int64()
		require.NoError(t, err)
		material, err := client.Get(ctx, store.key("attempt", browser+"\x00"+state)).Result()
		require.NoError(t, err)
		assert.NotContains(t, material, a.Nonce)
		assert.NotContains(t, material, a.Verifier)
		_, err = other.Claim(ctx, "different-browser", state)
		require.ErrorIs(t, err, common.CompanyAccessDenied)
		_, err = store.Claim(ctx, browser, "unknown-state")
		require.ErrorIs(t, err, common.CompanyAccessDenied)
		claimed, err := other.Claim(ctx, browser, state)
		require.NoError(t, err)
		assert.Equal(t, Claimed, claimed.Status)
		assert.Equal(t, a.Nonce, claimed.Nonce)
		assert.Equal(t, a.Verifier, claimed.Verifier)
		busy, err := store.Claim(ctx, browser, state)
		require.NoError(t, err)
		assert.Equal(t, Processing, busy.Status)
		assert.Empty(t, busy.Ticket)
		assert.Empty(t, busy.Verifier)
		nextState := randomHandle()
		next, err := store.Retry(ctx, browser, state, claimed.Ticket, nextState, start+200)
		require.NoError(t, err)
		assert.NotEqual(t, a.Nonce, next.Nonce)
		assert.NotEqual(t, a.Verifier, next.Verifier)
		finalExpiry, err := client.Do(ctx, "EXPIRETIME", key).Int64()
		require.NoError(t, err)
		assert.Equal(t, initialExpiry, finalExpiry)
		replaced, err := other.Claim(ctx, browser, state)
		require.NoError(t, err)
		assert.Equal(t, Superseded, replaced.Status)
		// Model the independent lifetime of the one-time material without a sleep.
		require.NoError(t, client.Del(ctx, store.key("attempt", browser+"\x00"+nextState)).Err())
		expired, err := store.Claim(ctx, browser, nextState)
		require.NoError(t, err)
		assert.Equal(t, Expired, expired.Status)
		assert.Empty(t, expired.Verifier)
		stopped, err := store.Retry(ctx, browser, nextState, expired.Ticket, randomHandle(), until)
		require.NoError(t, err)
		assert.Equal(t, Stopped, stopped.Status)
		terminal, err := store.Claim(ctx, browser, nextState)
		require.NoError(t, err)
		assert.Equal(t, Stopped, terminal.Status)
	})

	t.Run("login and challenge attachment", func(t *testing.T) {
		for _, mfa := range []bool{false, true} {
			state, sid, challenge := randomHandle(), randomHandle(), randomHandle()
			browser, _, err := store.Start(ctx, state, 4, redirectURI, start+120)
			require.NoError(t, err)
			a, err := store.Claim(ctx, browser, state)
			require.NoError(t, err)
			if mfa {
				require.NoError(t, store.StageChallenge(ctx, browser, state, a.Ticket, challenge, userID, start+60, grant))
				pending, uid, err := other.Challenge(ctx, browser, challenge)
				require.NoError(t, err)
				assert.Equal(t, userID, uid)
				assert.Equal(t, grant, pending)
				_, _, err = store.Challenge(ctx, "wrong-browser", challenge)
				require.ErrorIs(t, err, common.CompanyAccessDenied)
				require.Error(t, store.CancelChallenge(ctx, "wrong-browser", challenge))
				require.Error(t, store.FinishChallenge(ctx, browser, challenge, sid, userID+1, until, grant))
				require.NoError(t, other.FinishChallenge(ctx, browser, challenge, sid, userID, until, pending))
				require.Error(t, store.CancelChallenge(ctx, browser, challenge))
			} else {
				require.NoError(t, store.FinishLogin(ctx, browser, state, a.Ticket, sid, userID, until, grant))
				require.Error(t, other.FinishLogin(ctx, browser, state, a.Ticket, randomHandle(), userID, until, grant))
			}
			result, err := other.Claim(ctx, browser, state)
			require.NoError(t, err)
			assert.Equal(t, Completed, result.Status)
			assert.Equal(t, sid, result.SID)
			assert.Equal(t, userID, result.UserID)
			assert.Empty(t, result.Ticket)
			cached, err := client.Get(ctx, store.key("sid", sid)).Result()
			require.NoError(t, err)
			assert.NotContains(t, cached, grant.RefreshToken)
			assert.NotContains(t, cached, grant.Nonce)
			got, err := store.Current(ctx, sid, userID, nil)
			require.NoError(t, err)
			assert.Equal(t, grant, got)
			_, err = store.Current(ctx, sid, userID+1, nil)
			require.ErrorIs(t, err, common.CompanySessionInvalid)
		}
	})

	t.Run("cancel and finish have one winner", func(t *testing.T) {
		state, sid, challenge := randomHandle(), randomHandle(), randomHandle()
		browser, _, err := store.Start(ctx, state, 4, redirectURI, start+120)
		require.NoError(t, err)
		a, err := store.Claim(ctx, browser, state)
		require.NoError(t, err)
		require.NoError(t, store.StageChallenge(ctx, browser, state, a.Ticket, challenge, userID, start+60, grant))
		gate := make(chan struct{})
		cancelResult, finishResult := make(chan error, 1), make(chan error, 1)
		go func() { <-gate; cancelResult <- store.CancelChallenge(ctx, browser, challenge) }()
		go func() {
			<-gate
			finishResult <- other.FinishChallenge(ctx, browser, challenge, sid, userID, until, grant)
		}()
		close(gate)
		cancelErr, finishErr := <-cancelResult, <-finishResult
		require.NotEqual(t, cancelErr == nil, finishErr == nil)
		_, err = store.Current(ctx, sid, userID, nil)
		if cancelErr == nil {
			require.ErrorIs(t, err, common.CompanySessionInvalid)
			require.NoError(t, other.CancelChallenge(ctx, browser, challenge))
		} else {
			require.NoError(t, err)
		}
	})

	expired := grant
	expired.AccessExpiresAt = start - 1
	next := grant
	next.AccessToken = "new-" + randomHandle()
	next.RefreshToken = "new-" + randomHandle()
	t.Run("concurrent refresh commits one successor across stores", func(t *testing.T) {
		sid := randomHandle()
		require.NoError(t, store.Activate(ctx, sid, userID, until, expired))
		var calls atomic.Int32
		enter, release := make(chan struct{}), make(chan struct{})
		refresh := func(ctx context.Context, g common.CompanyGrant) (common.CompanyGrant, error) {
			if calls.Add(1) == 1 {
				close(enter)
			}
			<-release
			return next, nil
		}
		var wg sync.WaitGroup
		grants := make(chan common.CompanyGrant, 6)
		errs := make(chan error, 6)
		for i := range 6 {
			reader := store
			if i%2 != 0 {
				reader = other
			}
			wg.Go(func() { g, err := reader.Current(ctx, sid, userID, refresh); grants <- g; errs <- err })
		}
		<-enter
		var claimed sidCredentials
		_, err := store.read(ctx, store.key("sid", sid), &claimed)
		require.NoError(t, err)
		assert.NotZero(t, claimed.RefreshDeadline)
		close(release)
		wg.Wait()
		close(grants)
		close(errs)
		for err := range errs {
			assert.NoError(t, err)
		}
		for g := range grants {
			assert.Equal(t, next, g)
		}
		assert.EqualValues(t, 1, calls.Load())
	})
	t.Run("uncertain refresh never resends", func(t *testing.T) {
		sid := randomHandle()
		require.NoError(t, store.Activate(ctx, sid, userID, until, expired))
		calls := 0
		refresh := func(context.Context, common.CompanyGrant) (common.CompanyGrant, error) {
			calls++
			return common.CompanyGrant{}, common.CompanyRefreshUncertain
		}
		_, err := store.Current(ctx, sid, userID, refresh)
		require.ErrorIs(t, err, common.CompanyRefreshUncertain)
		_, err = other.Current(ctx, sid, userID, refresh)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
		assert.Equal(t, 1, calls)
		require.Error(t, other.Activate(ctx, sid, userID, until, next))
	})
	t.Run("known dependency failure keeps grant", func(t *testing.T) {
		sid := randomHandle()
		require.NoError(t, store.Activate(ctx, sid, userID, until, expired))
		_, err := store.Current(ctx, sid, userID, func(context.Context, common.CompanyGrant) (common.CompanyGrant, error) {
			return common.CompanyGrant{}, common.CompanyAuthUnavailable
		})
		require.ErrorIs(t, err, common.CompanyAuthUnavailable)
		got, err := other.Current(ctx, sid, userID, func(_ context.Context, g common.CompanyGrant) (common.CompanyGrant, error) {
			assert.Equal(t, expired, g)
			return next, nil
		})
		require.NoError(t, err)
		assert.Equal(t, next, got)
	})
	t.Run("logout wins against late refresh", func(t *testing.T) {
		sid := randomHandle()
		require.NoError(t, store.Activate(ctx, sid, userID, until, expired))
		started, release, result := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		go func() {
			_, err := store.Current(ctx, sid, userID, func(context.Context, common.CompanyGrant) (common.CompanyGrant, error) {
				close(started)
				<-release
				return next, nil
			})
			result <- err
		}()
		<-started
		require.NoError(t, other.Revoke(ctx, sid))
		close(release)
		require.ErrorIs(t, <-result, common.CompanySessionInvalid)
		_, err := store.Current(ctx, sid, userID, nil)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
	})
	t.Run("expired refresh ownership is not permission to resend", func(t *testing.T) {
		sid := randomHandle()
		require.NoError(t, store.Activate(ctx, sid, userID, until, expired))
		key := store.key("sid", sid)
		var record sidCredentials
		old, err := store.read(ctx, key, &record)
		require.NoError(t, err)
		record.RefreshDeadline = time.Now().Add(-time.Second).UnixMilli()
		require.NoError(t, store.commit(ctx, change{key, old, record, until}))
		_, err = other.Current(ctx, sid, userID, func(context.Context, common.CompanyGrant) (common.CompanyGrant, error) {
			t.Error("reused abandoned refresh credential")
			return next, nil
		})
		require.ErrorIs(t, err, common.CompanyRefreshUncertain)
	})
	t.Run("missing and unavailable are distinguishable", func(t *testing.T) {
		_, err := store.Current(ctx, randomHandle(), userID, nil)
		require.ErrorIs(t, err, common.CompanySessionInvalid)
		unavailable := redis.NewClient(options)
		require.NoError(t, unavailable.Close())
		duringOutage, err := NewStore(unavailable, secret)
		require.NoError(t, err)
		_, err = duringOutage.Current(ctx, randomHandle(), userID, nil)
		require.ErrorIs(t, err, common.CompanyAuthUnavailable)
		assert.False(t, errors.Is(err, common.CompanySessionInvalid))
	})
}
