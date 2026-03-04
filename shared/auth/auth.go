package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	firebase "firebase.google.com/go/v4"
	firebaseauth "firebase.google.com/go/v4/auth"
	"google.golang.org/api/option"
)

// Principal holds the verified identity for every request.
type Principal struct {
	UID         string   // Firebase UID or API token ID
	OrgID       string
	StoreID     string
	Role        string   // customer | staff | manager | admin | bot
	Permissions []string
	AuthMethod  string   // firebase_jwt | api_token
}

// HasPermission checks if the principal holds a specific permission.
func (p *Principal) HasPermission(perm string) bool {
	for _, pp := range p.Permissions {
		if pp == perm || pp == "*" {
			return true
		}
	}
	return false
}

// HasRole checks if the principal's role is at least the given role level.
func (p *Principal) HasRole(role string) bool {
	hierarchy := map[string]int{
		"customer": 0,
		"staff":    1,
		"manager":  2,
		"admin":    3,
		"bot":      1,
	}
	required, ok := hierarchy[role]
	if !ok {
		return false
	}
	current, ok := hierarchy[p.Role]
	if !ok {
		return false
	}
	return current >= required
}

// ─── Firebase Verifier ────────────────────────────────────────────────────────

// FirebaseVerifier wraps the Firebase Admin SDK auth client.
type FirebaseVerifier struct {
	client *firebaseauth.Client
}

// NewFirebaseVerifier initialises the Firebase Admin SDK.
func NewFirebaseVerifier(ctx context.Context, projectID, credentialsPath string) (*FirebaseVerifier, error) {
	opt := option.WithCredentialsFile(credentialsPath)
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: projectID}, opt)
	if err != nil {
		return nil, fmt.Errorf("init firebase app: %w", err)
	}
	client, err := app.Auth(ctx)
	if err != nil {
		return nil, fmt.Errorf("init firebase auth client: %w", err)
	}
	return &FirebaseVerifier{client: client}, nil
}

// Verify verifies the Firebase ID token and extracts custom claims.
// checkRevoked should be true for write operations, false for read-only.
func (v *FirebaseVerifier) Verify(ctx context.Context, idToken string, checkRevoked bool) (*Principal, error) {
	var token *firebaseauth.Token
	var err error

	if checkRevoked {
		token, err = v.client.VerifyIDTokenAndCheckRevoked(ctx, idToken)
	} else {
		token, err = v.client.VerifyIDToken(ctx, idToken)
	}
	if err != nil {
		// Never leak whether token is expired vs invalid — both return 401
		return nil, ErrUnauthorized
	}

	p := &Principal{
		UID:        token.UID,
		AuthMethod: "firebase_jwt",
	}

	// Extract custom claims set by Firebase Admin SDK
	if orgID, ok := token.Claims["org_id"].(string); ok {
		p.OrgID = orgID
	}
	if storeID, ok := token.Claims["store_id"].(string); ok {
		p.StoreID = storeID
	}
	if role, ok := token.Claims["role"].(string); ok {
		p.Role = role
	}
	if perms, ok := token.Claims["permissions"].([]interface{}); ok {
		for _, perm := range perms {
			if s, ok := perm.(string); ok {
				p.Permissions = append(p.Permissions, s)
			}
		}
	}

	return p, nil
}

// ─── API Token Verifier ────────────────────────────────────────────────────────

// APITokenRepository is implemented by each service's own DB layer.
type APITokenRepository interface {
	FindByHash(ctx context.Context, hash string) (*APIToken, error)
}

// APIToken represents a stored M2M token record.
type APIToken struct {
	ID          string
	OrgID       string
	StoreID     string
	Role        string
	Permissions []string
	ExpiresAt   *time.Time
	RevokedAt   *time.Time
}

// VerifyAPIToken looks up a raw token by its SHA-256 hash.
func VerifyAPIToken(ctx context.Context, rawToken string, repo APITokenRepository) (*Principal, error) {
	hash := sha256.Sum256([]byte(rawToken))
	hashStr := hex.EncodeToString(hash[:])

	token, err := repo.FindByHash(ctx, hashStr)
	if err != nil {
		return nil, ErrUnauthorized
	}
	if token.RevokedAt != nil {
		return nil, ErrUnauthorized
	}
	if token.ExpiresAt != nil && time.Now().After(*token.ExpiresAt) {
		return nil, ErrUnauthorized
	}

	return &Principal{
		UID:         token.ID,
		OrgID:       token.OrgID,
		StoreID:     token.StoreID,
		Role:        token.Role,
		Permissions: token.Permissions,
		AuthMethod:  "api_token",
	}, nil
}

// ─── HTTP Header Extraction ───────────────────────────────────────────────────

// ExtractBearerToken extracts the token from Authorization: Bearer <token>
func ExtractBearerToken(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", ErrUnauthorized
	}
	parts := strings.SplitN(h, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", ErrUnauthorized
	}
	return parts[1], nil
}

// ExtractAPIKey extracts the key from X-API-Key header
func ExtractAPIKey(r *http.Request) (string, bool) {
	key := r.Header.Get("X-API-Key")
	return key, key != ""
}

// ─── Context helpers ─────────────────────────────────────────────────────────

type contextKey string

const principalKey contextKey = "principal"

// WithPrincipal stores the Principal in the request context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

// FromContext retrieves the Principal from context. Returns nil if not present.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey).(*Principal)
	return p
}

// ─── Sentinel errors ─────────────────────────────────────────────────────────

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
)
