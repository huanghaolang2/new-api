// Package companyacceptance contains the opt-in 10666 acceptance fixture.
// It is compiled as a test binary and is never linked into the gateway.
package companyacceptance

import (
	"errors"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

type fixtureKey struct {
	ID  int
	Key string
}
type fixtureRun struct {
	OwnerID         int
	Subject         string
	Name            string
	Target, Control fixtureKey
}

func TestCompany10666Fixture(t *testing.T) {
	action := os.Getenv("COMPANY_ACCEPT_ACTION")
	if action == "" {
		t.Skip("10666 fixture is opt-in")
	}
	require.Contains(t, []string{"prepare", "revoke"}, action)
	require.Equal(t, "new-api-local", os.Getenv("NODE_NAME"))
	require.Equal(t, "slave", os.Getenv("NODE_TYPE"))
	uid, err := strconv.Atoi(os.Getenv("COMPANY_ACCEPT_OWNER_ID"))
	require.NoError(t, err)
	require.Positive(t, uid)
	sub := os.Getenv("COMPANY_ACCEPT_SUB")
	require.NotEmpty(t, sub)
	common.InitEnv()
	require.False(t, common.IsMasterNode)
	require.NoError(t, model.InitDB())
	require.NoError(t, common.InitRedisClient())
	require.True(t, common.RedisEnabled)
	var site model.Option
	require.NoError(t, model.DB.Where("key = ?", "ServerAddress").Take(&site).Error)
	require.Equal(t, "http://localhost:10666", site.Value)
	binding, err := model.CompanyBindingForUser(model.DB, uid)
	require.NoError(t, err)
	require.NotNil(t, binding)
	require.True(t, binding.Enabled)
	require.Equal(t, sub, binding.ProviderUserId)
	owner, err := model.GetUserById(uid, false)
	require.NoError(t, err)
	require.Equal(t, common.UserStatusEnabled, owner.Status)
	path := filepath.Join("/qa", "keys.json")
	if action == "prepare" {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		require.NoError(t, err)
		defer file.Close()
		marker, err := common.GenerateRandomCharsKey(12)
		require.NoError(t, err)
		run := fixtureRun{OwnerID: uid, Subject: sub, Name: "qa-10666-" + marker}
		err = model.DB.Transaction(func(tx *gorm.DB) error {
			for _, dst := range []*fixtureKey{&run.Target, &run.Control} {
				key, err := common.GenerateKey()
				if err != nil {
					return err
				}
				row := model.Token{UserId: uid, Key: key, Status: common.TokenStatusEnabled, Name: run.Name, CreatedTime: time.Now().Unix(), ExpiredTime: time.Now().Add(time.Hour).Unix(), UnlimitedQuota: true}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				dst.ID = row.Id
				dst.Key = "sk-" + key
			}
			data, err := common.Marshal(run)
			if err != nil {
				return err
			}
			if _, err = file.Write(data); err != nil {
				return err
			}
			return file.Sync()
		})
		if err != nil {
			_ = os.Remove(path)
			t.Fatal("failed to prepare test keys")
		}
		t.Logf("prepared target ID %d and control ID %d for user %d", run.Target.ID, run.Control.ID, uid)
		return
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var run fixtureRun
	require.NoError(t, common.Unmarshal(data, &run))
	require.NoError(t, revokeFixture(uid, sub, run))
	t.Logf("revoked target ID %d, retained control ID %d", run.Target.ID, run.Control.ID)
}

func revokeFixture(uid int, sub string, run fixtureRun) error {
	if uid <= 0 || run.OwnerID != uid || run.Subject != sub || run.Target.ID <= 0 || run.Target.ID == run.Control.ID {
		return errors.New("fixture owner mismatch")
	}
	row, err := model.GetTokenForRevocation(run.Target.ID, uid)
	if err != nil {
		return err
	}
	if row.Name != run.Name || "sk-"+row.Key != run.Target.Key {
		return errors.New("fixture key mismatch")
	}
	if err := row.Delete(); err != nil {
		return err
	}
	_, err = model.GetTokenByIds(run.Target.ID, uid)
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("target key still present or query failed")
	}
	_, err = model.GetTokenByIds(run.Control.ID, uid)
	return err
}

func TestFixtureRevocationIsolation(t *testing.T) {
	priorDB, priorRedis, priorMaster, priorPath := model.DB, common.RedisEnabled, common.IsMasterNode, common.SQLitePath
	common.RedisEnabled, common.IsMasterNode, common.SQLitePath = false, false, filepath.Join(t.TempDir(), "fixture.db")
	t.Setenv("SQL_DSN", "local")
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitDB())
	db := model.DB
	t.Cleanup(func() {
		pool, e := db.DB()
		if e == nil {
			pool.Close()
		}
		model.DB, common.RedisEnabled, common.IsMasterNode, common.SQLitePath = priorDB, priorRedis, priorMaster, priorPath
	})
	require.NoError(t, db.AutoMigrate(&model.Token{}))
	a := model.Token{UserId: 1, Name: "qa-fixture", Key: "target-fixture"}
	b := model.Token{UserId: 1, Name: a.Name, Key: "control-fixture"}
	require.NoError(t, db.Create(&a).Error)
	require.NoError(t, db.Create(&b).Error)
	run := fixtureRun{OwnerID: 1, Subject: "100", Name: a.Name, Target: fixtureKey{a.Id, "sk-" + a.Key}, Control: fixtureKey{b.Id, "sk-" + b.Key}}
	require.Error(t, revokeFixture(2, "101", run))
	require.Error(t, revokeFixture(1, "101", run))
	_, err := model.GetTokenByIds(a.Id, 1)
	require.NoError(t, err)
	require.NoError(t, revokeFixture(1, "100", run))
}
