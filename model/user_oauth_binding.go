package model

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
)

// UserOAuthBinding stores the binding relationship between users and custom OAuth providers
type UserOAuthBinding struct {
	Id             int       `json:"id" gorm:"primaryKey"`
	UserId         int       `json:"user_id" gorm:"not null;uniqueIndex:ux_user_provider"`                                    // User ID - one binding per user per provider
	ProviderId     int       `json:"provider_id" gorm:"not null;uniqueIndex:ux_user_provider;uniqueIndex:ux_provider_userid"` // Custom OAuth provider ID
	ProviderUserId string    `json:"provider_user_id" gorm:"type:varchar(256);not null;uniqueIndex:ux_provider_userid"`       // User ID from OAuth provider - one OAuth account per provider
	CreatedAt      time.Time `json:"created_at"`
}

func (UserOAuthBinding) TableName() string {
	return "user_oauth_bindings"
}

// GetUserOAuthBindingsByUserId returns all OAuth bindings for a user
func GetUserOAuthBindingsByUserId(userId int) ([]*UserOAuthBinding, error) {
	var bindings []*UserOAuthBinding
	err := DB.Where("user_id = ?", userId).Find(&bindings).Error
	return bindings, err
}

// GetUserOAuthBinding returns a specific binding for a user and provider
func GetUserOAuthBinding(userId, providerId int) (*UserOAuthBinding, error) {
	var binding UserOAuthBinding
	err := DB.Where("user_id = ? AND provider_id = ?", userId, providerId).First(&binding).Error
	if err != nil {
		return nil, err
	}
	return &binding, nil
}

// GetUserByOAuthBinding finds a user by provider ID and provider user ID
func GetUserByOAuthBinding(providerId int, providerUserId string) (*User, error) {
	var binding UserOAuthBinding
	err := DB.Where("provider_id = ? AND provider_user_id = ?", providerId, providerUserId).First(&binding).Error
	if err != nil {
		return nil, err
	}

	var user User
	err = DB.First(&user, binding.UserId).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// IsProviderUserIdTaken checks if a provider user ID is already bound to any user
func IsProviderUserIdTaken(providerId int, providerUserId string) bool {
	var count int64
	DB.Model(&UserOAuthBinding{}).Where("provider_id = ? AND provider_user_id = ?", providerId, providerUserId).Count(&count)
	return count > 0
}

// CreateUserOAuthBinding creates a new OAuth binding
func CreateUserOAuthBinding(binding *UserOAuthBinding) error {
	if binding.UserId == 0 {
		return errors.New("user ID is required")
	}
	if binding.ProviderId == 0 {
		return errors.New("provider ID is required")
	}
	if binding.ProviderUserId == "" {
		return errors.New("provider user ID is required")
	}

	// Check if this provider user ID is already taken
	if IsProviderUserIdTaken(binding.ProviderId, binding.ProviderUserId) {
		return errors.New("this OAuth account is already bound to another user")
	}

	binding.CreatedAt = time.Now()
	return DB.Create(binding).Error
}

// CreateUserOAuthBindingWithTx creates a new OAuth binding within a transaction
func CreateUserOAuthBindingWithTx(tx *gorm.DB, binding *UserOAuthBinding) error {
	if binding.UserId == 0 {
		return errors.New("user ID is required")
	}
	if binding.ProviderId == 0 {
		return errors.New("provider ID is required")
	}
	if binding.ProviderUserId == "" {
		return errors.New("provider user ID is required")
	}

	// Check if this provider user ID is already taken (use tx to check within the same transaction)
	var count int64
	tx.Model(&UserOAuthBinding{}).Where("provider_id = ? AND provider_user_id = ?", binding.ProviderId, binding.ProviderUserId).Count(&count)
	if count > 0 {
		return errors.New("this OAuth account is already bound to another user")
	}

	binding.CreatedAt = time.Now()
	return tx.Create(binding).Error
}

// UpdateUserOAuthBinding updates an existing OAuth binding (e.g., rebind to different OAuth account)
func UpdateUserOAuthBinding(userId, providerId int, newProviderUserId string) error {
	// Check if the new provider user ID is already taken by another user
	var existingBinding UserOAuthBinding
	err := DB.Where("provider_id = ? AND provider_user_id = ?", providerId, newProviderUserId).First(&existingBinding).Error
	if err == nil && existingBinding.UserId != userId {
		return errors.New("this OAuth account is already bound to another user")
	}

	// Check if user already has a binding for this provider
	var binding UserOAuthBinding
	err = DB.Where("user_id = ? AND provider_id = ?", userId, providerId).First(&binding).Error
	if err != nil {
		// No existing binding, create new one
		return CreateUserOAuthBinding(&UserOAuthBinding{
			UserId:         userId,
			ProviderId:     providerId,
			ProviderUserId: newProviderUserId,
		})
	}

	// Update existing binding
	return DB.Model(&binding).Update("provider_user_id", newProviderUserId).Error
}

// DeleteUserOAuthBinding deletes an OAuth binding
func DeleteUserOAuthBinding(userId, providerId int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := requireMutableOAuthBinding(tx, providerId); err != nil {
			return err
		}
		return tx.Where("user_id = ? AND provider_id = ?", userId, providerId).Delete(&UserOAuthBinding{}).Error
	})
}

func deleteUserOAuthBindingsByUserId(tx *gorm.DB, userId int) error {
	return tx.Where("user_id = ?", userId).Delete(&UserOAuthBinding{}).Error
}

// GetBindingCountByProviderId returns the number of bindings for a provider
func GetBindingCountByProviderId(providerId int) (int64, error) {
	var count int64
	err := DB.Model(&UserOAuthBinding{}).Where("provider_id = ?", providerId).Count(&count).Error
	return count, err
}

type CompanyBinding struct {
	UserOAuthBinding `gorm:"embedded"`
	Enabled          bool
	ClientID         string
	Slug             string
	WellKnown        string
}

// CompanyBindingForUser also finds disabled providers. A lookup failure never classifies a managed employee as a local account.
func CompanyBindingForUser(tx *gorm.DB, userID int) (*CompanyBinding, error) {
	var b CompanyBinding
	query := tx.Table("user_oauth_bindings AS b").Select("b.*, p.enabled, p.client_id, p.slug, p.well_known").
		Joins("JOIN custom_oauth_providers AS p ON p.id = b.provider_id").
		Where("b.user_id = ? AND p.auth_style = ?", userID, common.AuthStyleCompanyPublicPKCE).Limit(1).Find(&b)
	if query.Error != nil {
		return nil, query.Error
	}
	if query.RowsAffected == 0 {
		return nil, nil
	}
	if b.Slug != common.CompanyProviderSlug || b.ClientID != common.CompanyClientID || b.WellKnown != common.CompanyIssuer+"/.well-known/openid-configuration" {
		return nil, common.CompanyAuthUnavailable
	}
	return &b, nil
}

// companyProviderForUpdate serializes login and issuance for the same provider.
func companyProviderForUpdate(tx *gorm.DB, providerID int) error {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		// Reserve the SQLite writer before the first read; another connection
		// can then wait instead of trying to upgrade a stale read snapshot.
		if err := tx.Model(&CustomOAuthProvider{}).Where("id = ?", providerID).
			UpdateColumn("enabled", gorm.Expr("enabled")).Error; err != nil {
			return err
		}
	}
	var provider CustomOAuthProvider
	if err := lockForUpdate(tx).First(&provider, providerID).Error; err != nil {
		return err
	}
	if !provider.IsCompanyOIDC() || !provider.Enabled {
		return common.CompanyAccessDenied
	}
	return nil
}

// companyRecipient locates the bound local owner. Callers that create a user
// hold the provider lock and run post-creation hooks only after commit.
func companyRecipient(tx *gorm.DB, providerID int, subject, name string, create bool) (*User, bool, error) {
	var binding UserOAuthBinding
	err := tx.Where("provider_id = ? AND provider_user_id = ?", providerID, subject).Take(&binding).Error
	if err == nil {
		var user User
		lookup := tx
		if create {
			lookup = lockForUpdate(tx)
		}
		if err := lookup.Unscoped().First(&user, binding.UserId).Error; err != nil {
			return nil, false, err
		}
		if user.DeletedAt.Valid || user.Status != common.UserStatusEnabled || user.Role != common.RoleCommonUser {
			return nil, false, common.CompanyAccessDenied
		}
		return &user, false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	if !common.RegisterEnabled {
		return nil, false, common.CompanyAccessDenied
	}
	user := &User{DisplayName: name, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"}
	if !create {
		return user, false, nil
	}
	user.Username = "co_" + rand.Text()[:17]
	if err := user.InsertWithTx(tx, 0); err != nil {
		return nil, false, err
	}
	if err := CreateUserOAuthBindingWithTx(tx, &UserOAuthBinding{UserId: user.Id, ProviderId: providerID, ProviderUserId: subject}); err != nil {
		return nil, false, err
	}
	return user, true, nil
}

// withCompanyProviderTransaction retries only transient SQLite writer contention.
func withCompanyProviderTransaction(ctx context.Context, providerID int, work func(*gorm.DB) error) error {
	for attempt := 0; ; attempt++ {
		err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := companyProviderForUpdate(tx, providerID); err != nil {
				return err
			}
			return work(tx)
		})
		var sqliteError interface{ Code() int }
		if attempt >= 2 || !common.UsingMainDatabase(common.DatabaseTypeSQLite) || !errors.As(err, &sqliteError) {
			return err
		}
		// SQLite extended result codes keep BUSY (5) or LOCKED (6) in the low byte.
		code := sqliteError.Code() & 255
		if code != 5 && code != 6 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 10 * time.Millisecond):
		}
	}
}

func FindOrCreateCompanyUser(providerID int, subject common.CompanySubject) (*User, error) {
	if providerID <= 0 || len(subject.Sub) > 256 || len(subject.Capabilities()) == 0 {
		return nil, common.CompanyAccessDenied
	}
	var user *User
	var created bool
	err := withCompanyProviderTransaction(context.Background(), providerID, func(tx *gorm.DB) error {
		var err error
		user, created, err = companyRecipient(tx, providerID, subject.Sub, subject.Name, true)
		return err
	})
	if err != nil {
		return nil, err
	}
	if created {
		user.FinalizeOAuthUserCreation(0)
	}
	return user, nil
}
