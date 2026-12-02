package model

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// CompanyKeyIssue is the committed, credential-free receipt. Its owner is
// independent of the issuing administrator; request IDs are per administrator.
type CompanyKeyIssue struct {
	ID            int    `gorm:"primaryKey" json:"-"`
	IssuerID      int    `gorm:"not null;uniqueIndex:ux_company_issue" json:"-"`
	OperationID   string `gorm:"type:varchar(36);not null;uniqueIndex:ux_company_issue" json:"-"`
	Subject       string `gorm:"type:varchar(256);not null" json:"recipient_id"`
	RecipientName string `gorm:"type:varchar(256)" json:"recipient_name"`
	OwnerID       int    `json:"owner_id"`
	TokenID       int    `json:"key_id"`
	Name          string `gorm:"type:varchar(50)" json:"name"`
	Models        string `gorm:"type:text" json:"-"`
	InitialQuota  *int   `json:"-"` // nil preserves the unlimited policy on pre-existing receipts.
	Revision      int64  `gorm:"not null;default:0" json:"-"`
	RequestID     string `gorm:"type:varchar(64)" json:"-"`
	CreatedAt     int64  `json:"created_at"`
}

var (
	ErrCompanyIssueConflict = errors.New("issuance request conflicts with an earlier request")
	ErrCompanyIssueModels   = errors.New("selected models are no longer available")
	ErrCompanyIssueLimit    = errors.New("maximum number of tokens reached")
	ErrCompanyIssueInput    = errors.New("invalid issuance request")
)

// CompanyIssueRecipient identifies an active employee verified by the server.
type CompanyIssueRecipient struct {
	ProviderID int
	Subject    string
	Name       string
}

func companyIssueModels(tx *gorm.DB, group string) ([]string, error) {
	var models []string
	err := tx.Model(&Ability{}).Distinct("model").Where(commonGroupCol+" = ? AND enabled = ?", group, true).Order("model").Pluck("model", &models).Error
	return slices.DeleteFunc(models, func(m string) bool { return m == "" || strings.Contains(m, ",") }), err
}

func (recipient CompanyIssueRecipient) Preview(ctx context.Context) (string, []string, error) {
	db := DB.WithContext(ctx)
	owner, _, err := companyRecipient(db, recipient.ProviderID, recipient.Subject, recipient.Name, false)
	if err != nil {
		return "", nil, err
	}
	models, err := companyIssueModels(db, owner.Group)
	return owner.Group, models, err
}

func (recipient CompanyIssueRecipient) Issue(ctx context.Context, issuer int, operationID, requestID, name string, selected []string) (*CompanyKeyIssue, error) {
	return recipient.IssueWithQuota(ctx, issuer, operationID, requestID, name, selected, nil)
}

func (recipient CompanyIssueRecipient) IssueWithQuota(ctx context.Context, issuer int, operationID, requestID, name string, selected []string, quota *int) (*CompanyKeyIssue, error) {
	if quota != nil && (*quota < 0 || *quota > common.MaxWalletQuota) {
		return nil, ErrCompanyIssueInput
	}
	name = strings.TrimSpace(name)
	if issuer <= 0 || len(operationID) != 36 || len(name) == 0 || len(name) > 50 || len(selected) == 0 || recipient.ProviderID <= 0 || recipient.Subject == "" || recipient.Name == "" {
		return nil, ErrCompanyIssueInput
	}
	selected = slices.Clone(selected)
	slices.Sort(selected)
	selected = slices.Compact(selected)
	for _, m := range selected {
		if m == "" || strings.Contains(m, ",") {
			return nil, ErrCompanyIssueInput
		}
	}
	list := strings.Join(selected, ",")
	var receipt CompanyKeyIssue
	var newOwner *User
	err := withCompanyProviderTransaction(ctx, recipient.ProviderID, func(tx *gorm.DB) error {
		receipt = CompanyKeyIssue{}
		newOwner = nil
		owner, created, err := companyRecipient(tx, recipient.ProviderID, recipient.Subject, recipient.Name, true)
		if err != nil {
			return err
		}
		err = tx.Where("issuer_id = ? AND operation_id = ?", issuer, operationID).Take(&receipt).Error
		if err == nil {
			if receipt.OwnerID != owner.Id || receipt.Name != name || receipt.Models != list || (quota == nil) != (receipt.InitialQuota == nil) || (quota != nil && *quota != *receipt.InitialQuota) {
				return ErrCompanyIssueConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		available, err := companyIssueModels(tx, owner.Group)
		if err != nil {
			return err
		}
		allowed := make(map[string]bool, len(available))
		for _, m := range available {
			allowed[m] = true
		}
		for _, m := range selected {
			if !allowed[m] {
				return ErrCompanyIssueModels
			}
		}
		var count int64
		if err := tx.Model(&Token{}).Where("user_id = ?", owner.Id).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(operation_setting.GetMaxUserTokens()) {
			return ErrCompanyIssueLimit
		}
		key, err := common.GenerateKey()
		if err != nil {
			return err
		}
		now := common.GetTimestamp()
		token := Token{
			UserId: owner.Id, Name: name, Key: key, CreatedTime: now, AccessedTime: now,
			ExpiredTime: -1, UnlimitedQuota: true, ModelLimitsEnabled: true,
			ModelLimits: list, AllowUserQuotaQuery: true,
		}
		if quota != nil {
			token.UnlimitedQuota = false
			token.RemainQuota = *quota
		}
		// A debug SQL logger would interpolate the newly generated bearer key.
		if err := tx.Session(&gorm.Session{Logger: tx.Logger.LogMode(logger.Silent)}).Create(&token).Error; err != nil {
			return err
		}
		receipt = CompanyKeyIssue{
			IssuerID: issuer, OperationID: operationID, RequestID: requestID, InitialQuota: quota,
			Subject: recipient.Subject, RecipientName: recipient.Name, OwnerID: owner.Id,
			TokenID: token.Id, Name: name, Models: list, CreatedAt: now,
		}
		if created {
			newOwner = owner
		}
		return tx.Create(&receipt).Error
	})
	if err != nil {
		return nil, err
	}
	if newOwner != nil {
		newOwner.FinalizeOAuthUserCreation(0)
	}
	return &receipt, nil
}

// CompanyGroupPrices includes routable models even when their public catalog
// entry is hidden. Only pricing variants available in this group are offered.
func CompanyGroupPrices(ctx context.Context, group string) (map[string]Pricing, error) {
	var routes []struct {
		Model   string
		Type    int
		Setting *string
	}
	err := DB.WithContext(ctx).Table("abilities").Select("abilities.model, channels.type, channels.setting").
		Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where("abilities."+commonGroupCol+" = ? AND abilities.enabled = ? AND channels.status = ?", group, true, common.ChannelStatusEnabled).Scan(&routes).Error
	if err != nil {
		return nil, err
	}
	type availability struct {
		ordinary bool
		plugins  map[string]bool
	}
	byModel := map[string]*availability{}
	generation := jsplugin.DefaultRegistry.Generation()
	for _, route := range routes {
		available := byModel[route.Model]
		if available == nil {
			available = &availability{plugins: map[string]bool{}}
			byModel[route.Model] = available
		}
		var settings dto.ChannelSettings
		if route.Type == constant.ChannelTypeTaskPlugin && route.Setting != nil {
			if err := common.UnmarshalJsonStr(*route.Setting, &settings); err != nil {
				return nil, err
			}
		}
		claimed := false
		for _, plugin := range generation.PluginsByModel(route.Model) {
			if (route.Type == constant.ChannelTypeTaskPlugin && settings.BindsTaskPlugin(plugin.Meta.Key)) || slices.Contains(plugin.Meta.ChannelTypes, route.Type) {
				available.plugins[plugin.Meta.Key] = true
				claimed = true
			}
		}
		if route.Type != constant.ChannelTypeTaskPlugin && !claimed {
			available.ordinary = true
		}
	}
	prices := make(map[string]Pricing, len(byModel))
	for name, available := range byModel {
		providers := slices.DeleteFunc(generation.PluginsByModel(name), func(p *jsplugin.LoadedPlugin) bool { return !available.plugins[p.Meta.Key] })
		price := Pricing{ModelName: name, EnableGroup: []string{"current"}}
		if price.setModelPrices(generation, providers, available.ordinary) {
			prices[name] = price
		}
	}
	return prices, nil
}
