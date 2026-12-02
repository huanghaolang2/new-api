// Package companysession keeps company login and refresh credentials on the
// server. Redis compare-and-swap transitions work across gateway processes.
package companysession

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

const (
	CookieName    = "new_api_company_round"
	roundLifetime = 30 * time.Minute
	refreshLease  = 30 * time.Second
	revoked       = "revoked"
)

// All keys for an atomic transition share a hash tag. A keyed digest hides
// browser handles, state, challenge tokens and SIDs from the Redis key space.
type Store struct {
	db     *redis.Client
	aead   cipher.AEAD
	macKey []byte
}

func NewStore(rdb *redis.Client, secret string) (*Store, error) {
	if rdb == nil || secret == "" {
		return nil, common.CompanyAuthUnavailable
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "new-api/company-session/v1", 64)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	return &Store{db: rdb, aead: aead, macKey: key[32:]}, nil
}

func BrowserCookie(value string, secure bool) *http.Cookie {
	return &http.Cookie{Name: CookieName, Value: value, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: int(roundLifetime.Seconds())}
}

func randomHandle() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (s *Store) key(purpose, id string) string {
	h := hmac.New(sha256.New, s.macKey)
	h.Write([]byte(purpose + "\x00" + id))
	return "new-api:{company-oidc}:v1:" + purpose + ":" + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func (s *Store) read(ctx context.Context, key string, value any) (string, error) {
	raw, err := s.db.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) || err == nil && raw == revoked {
		return "", common.CompanySessionInvalid
	}
	if err != nil {
		return "", common.CompanyAuthUnavailable
	}
	plain, err := s.aead.Open(nil, nil, []byte(raw), []byte(key))
	if err != nil || common.Unmarshal(plain, value) != nil {
		return "", common.CompanyAuthUnavailable
	}
	return raw, nil
}

// Test all old opaque values before changing any of them. In particular, an
// expired, cancelled or revoked entry can never be recreated by stale work.
var compareAndSwap = redis.NewScript(`
local now = tonumber(redis.call("TIME")[1])
for i,key in ipairs(KEYS) do
  local j=(i-1)*3
  if (redis.call("GET",key) or "") ~= ARGV[j+1] then return 0 end
  if ARGV[j+2] ~= "" and tonumber(ARGV[j+3]) <= now then return 0 end
end
for i,key in ipairs(KEYS) do
  local j=(i-1)*3
  if ARGV[j+2] == "" then redis.call("DEL",key)
  else redis.call("SET",key,ARGV[j+2],"EXAT",ARGV[j+3]) end
end
return 1`)

type change struct {
	key, old string
	next     any
	until    int64
}

type revokedFence struct{}

func (s *Store) update(ctx context.Context, changes ...change) (bool, error) {
	keys := make([]string, 0, len(changes))
	args := make([]any, 0, len(changes)*3)
	for _, v := range changes {
		var next []byte
		if _, fence := v.next.(revokedFence); fence {
			next = []byte(revoked)
		} else if v.next != nil {
			plain, err := common.Marshal(v.next)
			if err != nil {
				return false, common.CompanyAuthUnavailable
			}
			next = s.aead.Seal(nil, nil, plain, []byte(v.key))
		}
		keys = append(keys, v.key)
		args = append(args, v.old, string(next), strconv.FormatInt(v.until, 10))
	}
	ok, err := compareAndSwap.Run(ctx, s.db, keys, args...).Int()
	if err != nil {
		return false, common.CompanyAuthUnavailable
	}
	return ok == 1, nil
}

func (s *Store) commit(ctx context.Context, changes ...change) error {
	ok, err := s.update(ctx, changes...)
	if err != nil {
		return err
	}
	if !ok {
		return common.CompanySessionInvalid
	}
	return nil
}
