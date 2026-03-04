package auth

import (
	"context"
	"fmt"
	"strings"

	firebase "firebase.google.com/go/v4"
	firebaseAuth "firebase.google.com/go/v4/auth"
	"github.com/laundryos/shared/config"
	"google.golang.org/api/option"
)

// Principal represents the authenticated actor on a request.
type Principal struct {
	UID     string // Firebase UID
	OrgID   string // from custom claim
	StoreID string // from custom claim
	Role    string // customer | staff | manager | admin | bot
	Email   string
	Phone   string
}

// HasPermission checks if the principal's role includes the given permission.
func (p *Principal) HasPermission(permission string) bool {
	perms, ok := rolePermissions[p.Role]
	if !ok {
		return false
	}
	for _, perm := range perms {
		if perm == permission || perm == "*" {
			return true
		}
	}
	return false
}

// IsAdmin returns true for admin and bot roles.
func (p *Principal) IsAdmin() bool {
	return p.Role == "admin" || p.Role == "bot"
}

// rolePermissions maps role → list of allowed permission strings.
var rolePermissions = map[string][]string{
	"admin": {"*"},
	"bot":   {"orders.read", "orders.status_update", "notifications.send"},
	"manager": {
		"orders.read", "orders.write", "orders.status_update", "orders.cancel",
		"payments.read", "payments.refund",
		"reports.read", "staff.read",
		"customers.read", "customers.write",
		"invoices.read", "invoices.void",
		"vendors.read",
	},
	"staff": {
		"orders.read", "orders.write", "orders.status_update",
		"payments.read", "payments.confirm_cash", "payments.confirm_upi",
		"customers.read", "customers.write",
		"invoices.read",
		"vendors.read",
	},
	"customer": {
		"orders.read.own", "invoices.read.own", "payments.read.own",
	},
}

// FirebaseClient wraps the Firebase Admin SDK.
type FirebaseClient struct {
	client *firebaseAuth.Client
}

// NewFirebaseClient initialises the Firebase Admin SDK from a service account file.
func NewFirebaseClient(ctx context.Context, cfg config.FirebaseConfig) (*FirebaseClient, error) {
	app, err := firebase.NewApp(ctx, &firebase.Config{
		ProjectID: cfg.ProjectID,
	}, option.WithCredentialsFile(cfg.CredentialsFile))
	if err != nil {
		return nil, fmt.Errorf("firebase app init: %w", err)
	}

	client, err := app.Auth(ctx)
	if err != nil {
		return nil, fmt.Errorf("firebase auth client: %w", err)
	}

	return &FirebaseClient{client: client}, nil
}

// VerifyToken verifies the Firebase ID token and extracts the Principal.
// For write/admin operations, pass checkRevoked=true (slower but safe).
// For read operations, pass checkRevoked=false (pure crypto, fast).
func (f *FirebaseClient) VerifyToken(ctx context.Context, idToken string, checkRevoked bool) (*Principal, error) {
	idToken = strings.TrimPrefix(idToken, "Bearer ")

	var (
		token *firebaseAuth.Token
		err   error
	)

	if checkRevoked {
		token, err = f.client.VerifyIDTokenAndCheckRevoked(ctx, idToken)
	} else {
		token, err = f.client.VerifyIDToken(ctx, idToken)
	}

	if err != nil {
		return nil, fmt.Errorf("invalid token: %w", err)
	}

	// Extract custom claims set server-side via Firebase Admin SDK.
	p := &Principal{
		UID:   token.UID,
		Email: getStringClaim(token.Claims, "email"),
		Phone: getStringClaim(token.Claims, "phone_number"),
		Role:  getStringClaim(token.Claims, "role"),
	}

	// Custom claims set by our backend on user creation/update
	if claims, ok := token.Claims["laundryos"].(map[string]interface{}); ok {
		p.OrgID = getStringFromMap(claims, "org_id")
		p.StoreID = getStringFromMap(claims, "store_id")
		if p.Role == "" {
			p.Role = getStringFromMap(claims, "role")
		}
	}

	if p.Role == "" {
		p.Role = "customer" // default role
	}

	return p, nil
}

// SetCustomClaims sets LaundryOS-specific custom claims on a Firebase user.
// Called when creating staff accounts or updating roles.
func (f *FirebaseClient) SetCustomClaims(ctx context.Context, uid, orgID, storeID, role string) error {
	claims := map[string]interface{}{
		"laundryos": map[string]interface{}{
			"org_id":   orgID,
			"store_id": storeID,
			"role":     role,
		},
	}
	return f.client.SetCustomUserClaims(ctx, uid, claims)
}

func getStringClaim(claims map[string]interface{}, key string) string {
	if v, ok := claims[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func getStringFromMap(m map[string]interface{}, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
