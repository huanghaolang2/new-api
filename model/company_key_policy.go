package model

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// CompanyKeyPolicy is the live administrative view, never a Token (which includes a credential).
type CompanyKeyPolicy struct {
	TokenID        int    `json:"key_id"`
	OwnerID        int    `json:"owner_id"`
	RecipientName  string `json:"recipient_name"`
	Name           string `json:"name"`
	ModelLimits    string `json:"model_limits"`
	UnlimitedQuota bool   `json:"unlimited_quota"`
	RemainQuota    int    `json:"remain_quota"`
	Revision       int64  `json:"revision"`
	Group          string `gorm:"column:owner_group" json:"-"`
}

var ErrCompanyKeyPolicyConflict = errors.New("company key policy changed")

func companyManagedKeys(db *gorm.DB, providerID int) *gorm.DB {
	return db.Table("company_key_issues AS i").
		Joins("JOIN tokens AS t ON t.id = i.token_id AND t.user_id = i.owner_id AND t.deleted_at IS NULL").
		Joins("JOIN users AS u ON u.id = i.owner_id AND u.deleted_at IS NULL").
		Joins("JOIN user_oauth_bindings AS b ON b.user_id = i.owner_id AND b.provider_user_id = i.subject").
		Where("b.provider_id = ? AND u.role = ? AND u.status = ?", providerID, common.RoleCommonUser, common.UserStatusEnabled).
		Select("i.token_id, i.owner_id, u.display_name AS recipient_name, t.name, t.model_limits, t.unlimited_quota, t.remain_quota, i.revision, u." + commonGroupCol + " AS owner_group")
}

func ListCompanyKeyPolicies(ctx context.Context, providerID, offset, limit int) ([]CompanyKeyPolicy, int64, error) {
	q := companyManagedKeys(DB.WithContext(ctx), providerID)
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]CompanyKeyPolicy, 0)
	err := q.Order("i.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, total, err
}

func GetCompanyKeyPolicy(ctx context.Context, providerID, tokenID int) (CompanyKeyPolicy, []string, error) {
	db := DB.WithContext(ctx)
	var policy CompanyKeyPolicy
	if err := companyManagedKeys(db, providerID).Where("i.token_id = ?", tokenID).Take(&policy).Error; err != nil {
		return policy, nil, err
	}
	if common.RedisEnabled && !policy.UnlimitedQuota {
		var token Token
		if err := db.Select("id", commonKeyCol, "used_quota", "remain_quota").Where("id = ? AND user_id = ?", policy.TokenID, policy.OwnerID).Take(&token).Error; err != nil {
			return policy, nil, err
		}
		used, err := companyTokenUsage(ctx, &token)
		if err != nil {
			return policy, nil, err
		}
		policy.RemainQuota = token.RemainQuota + token.UsedQuota - used
	}
	models, err := companyIssueModels(db, policy.Group)
	return policy, models, err
}

type CompanyKeyPolicyPatch struct {
	Revision    int64
	Models      []string
	ChangeQuota bool
	Remaining   *int
}

// Usage counters can be newer than the database until batch persistence completes.
func companyTokenUsage(ctx context.Context, token *Token) (int, error) {
	if !common.RedisEnabled {
		return token.UsedQuota, nil
	}
	values, err := common.RDB.HMGet(ctx, getTokenCacheKey(token.Key), "Id", "UsedQuota").Result()
	if err != nil {
		return 0, err
	}
	if values[0] != strconv.Itoa(token.Id) || values[1] == nil {
		return token.UsedQuota, nil
	}
	raw, ok := values[1].(string)
	if !ok {
		return 0, errors.New("invalid token usage counter")
	}
	used, err := strconv.Atoi(raw)
	if err != nil || used > common.MaxWalletQuota || used < -common.MaxWalletQuota {
		return 0, errors.New("invalid token usage counter")
	}
	return used, nil
}

// Refresh a warm hash from its durable quota ceiling without throwing away
// reservations still queued for batch persistence. Clearing the fill permit
// and MAC makes later metadata reads rehydrate the committed policy.
func refreshCompanyKeyCache(token *Token) error {
	if !common.RedisEnabled {
		return nil
	}
	const script = `
redis.call('DEL', KEYS[2])
if redis.call('HGET', KEYS[1], 'Id') ~= ARGV[1] then return 0 end
redis.call('HDEL', KEYS[1], 'CacheMAC')
local used = redis.call('HGET', KEYS[1], 'UsedQuota')
if ARGV[2] ~= '' and used and string.match(used, '^%-?%d+$') then
  redis.call('HSET', KEYS[1], 'RemainQuota', ARGV[2])
  if used ~= '0' then
    local inverse = string.sub(used, 1, 1) == '-' and string.sub(used, 2) or '-' .. used
    redis.call('HINCRBY', KEYS[1], 'RemainQuota', inverse)
  end
end
return 1`
	var ceiling any = ""
	if !token.UnlimitedQuota {
		ceiling = int64(token.RemainQuota) + int64(token.UsedQuota)
	}
	return common.RDB.Eval(context.Background(), script, []string{getTokenCacheKey(token.Key), getTokenCacheFillKey(token.Key)}, token.Id, ceiling).Err()
}

func UpdateCompanyKeyPolicy(ctx context.Context, providerID, tokenID int, patch CompanyKeyPolicyPatch) error {
	if tokenID <= 0 || patch.Revision < 0 || (!patch.ChangeQuota && patch.Models == nil) || patch.Remaining != nil && (*patch.Remaining < 0 || *patch.Remaining > common.MaxWalletQuota) {
		return ErrCompanyIssueInput
	}
	var tokenKey string
	err := withCompanyProviderTransaction(ctx, providerID, func(tx *gorm.DB) error {
		var policy CompanyKeyPolicy
		if err := companyManagedKeys(tx, providerID).Where("i.token_id = ?", tokenID).Take(&policy).Error; err != nil {
			return err
		}
		var owner User
		if err := lockForUpdate(tx).Select("id", commonGroupCol, "status", "role").Where("id = ?", policy.OwnerID).Take(&owner).Error; err != nil {
			return err
		}
		if owner.Status != common.UserStatusEnabled || owner.Role != common.RoleCommonUser {
			return common.CompanyAccessDenied
		}
		var tok Token
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", tokenID, policy.OwnerID).Take(&tok).Error; err != nil {
			return err
		}
		tokenKey = tok.Key
		if policy.Revision != patch.Revision {
			return ErrCompanyKeyPolicyConflict
		}
		updates := map[string]any{}
		if patch.Models != nil {
			available, err := companyIssueModels(tx, owner.Group)
			if err != nil {
				return err
			}
			models := slices.Clone(patch.Models)
			slices.Sort(models)
			models = slices.Compact(models)
			if len(models) == 0 {
				return ErrCompanyIssueModels
			}
			for _, m := range models {
				if !slices.Contains(available, m) {
					return ErrCompanyIssueModels
				}
			}
			updates["model_limits"] = strings.Join(models, ",")
			updates["model_limits_enabled"] = true
		}
		if patch.ChangeQuota {
			updates["unlimited_quota"] = patch.Remaining == nil
			if patch.Remaining != nil {
				used, err := companyTokenUsage(ctx, &tok)
				if err != nil {
					return err
				}
				// Store the target ceiling minus persisted usage. Later quota
				// delta flushes preserve the ceiling and cannot restore spent funds.
				remain := int64(*patch.Remaining) + int64(used) - int64(tok.UsedQuota)
				updates["remain_quota"] = remain
			}
			if tok.Status == common.TokenStatusExhausted && (patch.Remaining == nil || *patch.Remaining > 0) {
				updates["status"] = common.TokenStatusEnabled
			}
		}
		if err := refreshCompanyKeyCache(&tok); err != nil {
			return err
		}
		if err := tx.Model(&Token{}).Where("id = ? AND user_id = ?", tok.Id, owner.Id).Updates(updates).Error; err != nil {
			return err
		}
		return tx.Model(&CompanyKeyIssue{}).Where("token_id = ? AND owner_id = ?", tok.Id, owner.Id).UpdateColumn("revision", gorm.Expr("revision + 1")).Error
	})
	if common.RedisEnabled && tokenKey != "" && (err == nil || errors.Is(err, ErrCompanyKeyPolicyConflict)) {
		// Serialize publication with later edits. A delayed publisher always
		// applies the latest durable ceiling, even after a client retry.
		cacheErr := DB.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
			var latest Token
			if err := lockForUpdate(tx).Where("id = ?", tokenID).Take(&latest).Error; err != nil {
				return err
			}
			if err := refreshCompanyKeyCache(&latest); err != nil {
				return err
			}
			permit, err := acquireTokenCacheFill(latest.Key)
			if err != nil || permit == "" {
				return err
			}
			_, err = cacheInitTokenWithPermit(latest, permit)
			if err != nil {
				releaseTokenCacheFill(latest.Key, permit)
			}
			return err
		})
		if cacheErr != nil {
			return cacheErr
		}
	}
	return err
}
