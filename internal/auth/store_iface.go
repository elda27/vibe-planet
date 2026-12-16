package auth

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/elda27/vibe-planet/internal/store"
)

// AuthStore defines the persistence operations required by auth.Service.
// *store.Store satisfies this interface directly.
type AuthStore interface {
	GetSystemSetting(ctx context.Context, key string) (store.SystemSetting, error)
	PutSystemSetting(ctx context.Context, key string, valueJSON json.RawMessage, encryptedBlob []byte, updatedBy string) error
	DeleteSystemSetting(ctx context.Context, key string) error
	UpsertBootstrapAdmin(ctx context.Context, username, email, passwordHash string) (store.User, error)
	GetUserByID(ctx context.Context, id string) (store.User, error)
	GetUserByUsername(ctx context.Context, username string) (store.User, error)
	GetUserByOIDC(ctx context.Context, issuer, subject string) (store.User, error)
	UpsertOIDCUser(ctx context.Context, issuer, subject, username, email, displayName, role string) (store.User, error)
	CreateSession(ctx context.Context, sess store.Session) (store.Session, error)
	GetSessionByTokenHash(ctx context.Context, tokenHash string) (store.Session, store.User, error)
	DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error
	DeleteSessionByID(ctx context.Context, userID, sessionID string) error
	DeleteAllUserSessions(ctx context.Context, userID string) error
	CreateAuthFlow(ctx context.Context, kind, tokenHash, userID string, payload json.RawMessage, ttl time.Duration) error
	ConsumeAuthFlow(ctx context.Context, kind, tokenHash string) (store.AuthFlow, error)
	ListPasskeys(ctx context.Context, userID string) ([]store.PasskeyRecord, error)
	CreatePasskey(ctx context.Context, userID, name string, credID []byte, credJSON json.RawMessage) (store.PasskeyRecord, error)
	UpdatePasskeyCAS(ctx context.Context, userID string, credID []byte, prevJSON, nextJSON json.RawMessage) error
	VerifyPAT(ctx context.Context, tokenHash string) (store.PersonalAccessToken, store.User, error)
	RecordAudit(ctx context.Context, userID, actorType, action, resourceType, resourceID, ipAddr string, metadata any)
}

var _ AuthStore = (*store.Store)(nil)

func isNilAuthStore(st AuthStore) bool {
	if st == nil {
		return true
	}
	v := reflect.ValueOf(st)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	default:
		return false
	}
}
