package model

import (
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestTokenAutoGroupsRoundTripThroughRedisHashCache(t *testing.T) {
	useUserCacheMiniRedis(t)
	token := Token{
		Id:         42,
		UserId:     7,
		Key:        "token-auto-groups-cache-key",
		Name:       "auto-cache",
		Group:      "auto",
		AutoGroups: `["vip","default"]`,
	}

	require.NoError(t, cacheSetTokenForTest(token))
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, token.AutoGroups, cached.AutoGroups)
	groups, err := cached.GetAutoGroups()
	require.NoError(t, err)
	assert.Equal(t, []string{"vip", "default"}, groups)
}

func TestTokenAllowUserQuotaQueryRoundTripsThroughRedisHashCache(t *testing.T) {
	server := useUserCacheMiniRedis(t)
	token := Token{Id: 43, UserId: 7, Key: "token-user-quota-cache-key", Name: "user-quota-cache", AllowUserQuotaQuery: true}

	initialized, err := cacheInitToken(token)
	require.NoError(t, err)
	require.Equal(t, 1, initialized)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.True(t, cached.AllowUserQuotaQuery)
	assert.Positive(t, server.TTL(getTokenCacheKey(token.Key)))
}

func TestTokenUpdateSynchronouslyNarrowsPreheatedAutoGroupsCache(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)
	token := Token{
		UserId:          7,
		Key:             "token-auto-groups-update-cache-key",
		Name:            "auto-cache-update",
		Status:          common.TokenStatusEnabled,
		ExpiredTime:     -1,
		UnlimitedQuota:  true,
		Group:           "auto",
		CrossGroupRetry: true,
		AutoGroups:      `["default","vip"]`,
	}
	require.NoError(t, token.Insert())
	require.NoError(t, cacheSetTokenForTest(token))

	preheated, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.JSONEq(t, `["default","vip"]`, preheated.AutoGroups)

	require.NoError(t, token.SetAutoGroups([]string{"vip"}))
	require.NoError(t, token.Update())
	// Update 是限制性变更：写库前删除缓存并设置 fence。缓存不再提供旧的
	// 宽分组值，下一次读取必须看到收紧后的分组。
	_, cacheErr := cacheGetTokenByKey(token.Key)
	require.Error(t, cacheErr, "the pre-update cache entry must be invalidated")
	reloaded, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.JSONEq(t, `["vip"]`, reloaded.AutoGroups)
}

// cacheSetTokenForTest 以测试身份写入完整 token 缓存（含额度字段），
// 模拟“已水合”的缓存状态。
func cacheSetTokenForTest(token Token) error {
	_, err := cacheInitToken(token)
	return err
}

// Test-only convenience for fixtures that supply their own snapshot.
// Production must acquire its permit before starting the database read.
func cacheInitToken(token Token) (int, error) {
	permit, err := acquireTokenCacheFill(token.Key)
	if err != nil {
		return 0, err
	}
	return cacheInitTokenWithPermit(token, permit)
}

func TestCompanyModelKeyRevocation(t *testing.T) {
	truncateTables(t)
	server := useUserCacheMiniRedis(t)
	tokens := make([]Token, 4)
	for i, key := range []string{"revoked", "other", "retry", "db-error"} {
		tokens[i] = Token{UserId: 7, Name: key, Key: "revocation-" + key, Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
		require.NoError(t, tokens[i].Insert())
		_, err := ValidateUserToken(tokens[i].Key)
		require.NoError(t, err)
		_, err = cacheGetTokenByKey(tokens[i].Key)
		require.NoError(t, err)
	}
	target, other, retry, failed := tokens[0], tokens[1], tokens[2], tokens[3]

	t.Run("slow delete and delayed snapshot", func(t *testing.T) {
		prior, err := acquireTokenCacheFill(target.Key)
		require.NoError(t, err)
		require.NotEmpty(t, prior)
		var pending string
		callback := DB.Callback().Delete()
		require.NoError(t, callback.Before("gorm:delete").Register("test:slow-token-delete", func(tx *gorm.DB) {
			// The mutation is holding its DB transaction. A reader can still
			// have the old row even when the short Redis fence has elapsed.
			server.FastForward((tokenCacheFenceSeconds + 1) * time.Second)
			permit, err := acquireTokenCacheFill(target.Key)
			require.NoError(t, err)
			require.NotEmpty(t, permit)
			published, err := cacheInitTokenWithPermit(target, permit)
			require.NoError(t, err)
			require.Equal(t, 1, published)
			pending, err = acquireTokenCacheFill(target.Key)
			require.NoError(t, err)
			require.NotEmpty(t, pending)
		}))
		t.Cleanup(func() { assert.NoError(t, callback.Remove("test:slow-token-delete")) })
		require.NoError(t, DeleteTokenById(target.Id, target.UserId))
		require.NotEmpty(t, pending)
		for _, stale := range []string{prior, pending} {
			published, err := cacheInitTokenWithPermit(target, stale)
			require.NoError(t, err)
			assert.Zero(t, published)
		}
		_, err = ValidateUserToken(target.Key)
		assert.ErrorIs(t, err, ErrTokenInvalid)
		_, err = ValidateUserToken(other.Key)
		assert.NoError(t, err)
	})

	t.Run("postcommit redis failure can only be completed by the owner", func(t *testing.T) {
		server.SetError("ERR before commit")
		err := DeleteTokenById(retry.Id, retry.UserId)
		server.SetError("")
		require.Error(t, err)
		_, err = GetTokenByIds(retry.Id, retry.UserId)
		require.NoError(t, err)

		callback := DB.Callback().Delete()
		require.NoError(t, callback.After("gorm:commit_or_rollback_transaction").Register("test:token-cache-outage", func(tx *gorm.DB) {
			server.SetError("ERR after commit")
		}))
		t.Cleanup(func() {
			server.SetError("")
			assert.NoError(t, callback.Remove("test:token-cache-outage"))
		})
		err = DeleteTokenById(retry.Id, retry.UserId)
		server.SetError("")
		require.Error(t, err)
		_, err = GetTokenByIds(retry.Id, retry.UserId)
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		require.ErrorIs(t, DeleteTokenById(retry.Id, retry.UserId+1), gorm.ErrRecordNotFound)
		require.NoError(t, DeleteTokenById(retry.Id, retry.UserId))
		_, err = ValidateUserToken(retry.Key)
		assert.ErrorIs(t, err, ErrTokenInvalid)
	})

	t.Run("failed database delete remains retryable", func(t *testing.T) {
		dbErr := errors.New("test token deletion failure")
		injectError := true
		callback := DB.Callback().Delete()
		require.NoError(t, callback.Before("gorm:delete").Register("test:token-db-outage", func(tx *gorm.DB) {
			if injectError {
				tx.AddError(dbErr)
			}
		}))
		t.Cleanup(func() { assert.NoError(t, callback.Remove("test:token-db-outage")) })
		require.ErrorIs(t, DeleteTokenById(failed.Id, failed.UserId), dbErr)
		_, err := ValidateUserToken(failed.Key)
		require.NoError(t, err)
		injectError = false
		require.NoError(t, DeleteTokenById(failed.Id, failed.UserId))
		_, err = ValidateUserToken(failed.Key)
		assert.ErrorIs(t, err, ErrTokenInvalid)
	})
}
