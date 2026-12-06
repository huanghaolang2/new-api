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

// CompanyIssuedLogScope returns the token IDs issued by this company provider
// (optionally filtered by employee display name or username) and a map of
// owner_id -> display name for UI rendering.
func CompanyIssuedLogScope(ctx context.Context, providerID int, usernameFilter string) ([]int, map[int]string, error) {
	if providerID <= 0 {
		return nil, map[int]string{}, nil
	}
	q := DB.WithContext(ctx).Table("company_key_issues AS i").
		Joins("JOIN user_oauth_bindings AS b ON b.user_id = i.owner_id AND b.provider_user_id = i.subject").
		Joins("JOIN users AS u ON u.id = i.owner_id AND u.deleted_at IS NULL").
		Where("b.provider_id = ? AND u.role = ?", providerID, common.RoleCommonUser)
	if usernameFilter != "" {
		rawPattern := usernameFilter
		if !strings.Contains(rawPattern, "%") {
			rawPattern = "%" + rawPattern + "%"
		}
		pattern, err := sanitizeLikePattern(rawPattern)
		if err != nil {
			return nil, nil, err
		}
		q = q.Where("(u.display_name LIKE ? ESCAPE '!' OR u.username LIKE ? ESCAPE '!')", pattern, pattern)
	}
	var rows []struct {
		TokenID     int    `gorm:"column:token_id"`
		OwnerID     int    `gorm:"column:owner_id"`
		DisplayName string `gorm:"column:display_name"`
		Username    string `gorm:"column:username"`
	}
	if err := q.Select("DISTINCT i.token_id, i.owner_id, u.display_name, u.username").Scan(&rows).Error; err != nil {
		return nil, nil, err
	}
	tokenIDs := make([]int, 0, len(rows))
	displayNames := make(map[int]string, len(rows))
	for _, r := range rows {
		if r.TokenID > 0 {
			tokenIDs = append(tokenIDs, r.TokenID)
		}
		if r.OwnerID > 0 {
			name := strings.TrimSpace(r.DisplayName)
			if name == "" {
				name = r.Username
			}
			displayNames[r.OwnerID] = name
		}
	}
	return tokenIDs, displayNames, nil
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

// CompanyConsoleKey carries policy fields for managed rows. Only keys owned by
// the viewer are hydrated with the ordinary personal token details.
type CompanyConsoleKey struct {
	TokenID        int
	OwnerID        int
	RecipientName  string
	Name           string
	Status         int
	ModelLimits    string
	UnlimitedQuota bool
	RemainQuota    int
	Editable       bool
	OwnToken       *Token `gorm:"-"`
}

func ListCompanyConsoleKeys(ctx context.Context, providerID, viewerID int, keyword, credential string, offset, limit int) ([]CompanyConsoleKey, int64, error) {
	db := DB.WithContext(ctx)
	managed := companyManagedKeys(db, providerID).Select("DISTINCT i.token_id, u.display_name")
	q := db.Table("tokens AS k").
		Joins("LEFT JOIN (?) AS managed ON managed.token_id = k.id", managed).
		Where("k.deleted_at IS NULL AND (k.user_id = ? OR managed.token_id IS NOT NULL)", viewerID)
	if keyword != "" {
		pattern, err := sanitizeLikePattern(keyword)
		if err != nil {
			return nil, 0, err
		}
		q = q.Where("k.name LIKE ? ESCAPE '!'", pattern)
	}
	if credential != "" {
		pattern, err := sanitizeLikePattern(strings.TrimPrefix(credential, "sk-"))
		if err != nil {
			return nil, 0, err
		}
		// A credential search must never act as an oracle for another owner.
		q = q.Where("k.user_id = ? AND k."+commonKeyCol+" LIKE ? ESCAPE '!'", viewerID, pattern)
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []CompanyConsoleKey
	err := q.Select("k.id AS token_id, k.user_id AS owner_id, k.name, k.status, k.model_limits, k.unlimited_quota, k.remain_quota, managed.display_name AS recipient_name, CASE WHEN managed.token_id IS NULL THEN 0 ELSE 1 END AS editable").
		Order("k.id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	var ids []int
	for _, row := range rows {
		if row.OwnerID == viewerID {
			ids = append(ids, row.TokenID)
		}
	}
	if len(ids) > 0 {
		var owned []*Token
		if err := db.Where("user_id = ? AND id IN ?", viewerID, ids).Find(&owned).Error; err != nil {
			return nil, 0, err
		}
		byID := make(map[int]*Token, len(owned))
		for _, token := range owned {
			byID[token.Id] = token
		}
		for i := range rows {
			rows[i].OwnToken = byID[rows[i].TokenID]
		}
	}
	return rows, total, nil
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
