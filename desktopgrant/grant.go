// LOCAL-ONLY: desktopgrant 本地二开的桌面短时授权版本化契约 (2026-09-10)
// Package desktopgrant contains the versioned short-lived authorization
// contract used by the desktop AI direct-access path.  It intentionally does
// not expose NewAPI access tokens: a grant is scoped to one user/device/
// installation and must be checked again at the point of use.
package desktopgrant

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	SchemaVersion       = "desktop-ai-grant/v1"
	DefaultAudience     = "musedock-desktop-ai"
	DefaultClientType   = "desktop"
	DeviceProofSchema   = "desktop-device-proof/v1"
	DeviceProofIssuer   = "miaowu-desktop-control-plane"
	DeviceProofAudience = "new-api-desktop"
	DeviceProofTTL      = 2 * time.Minute
	DefaultTTL          = 2 * time.Minute
	MaxTTL              = 5 * time.Minute
	ScopeChat           = "ai:chat"
	ScopeStream         = "ai:stream"
	ScopeModels         = "ai:models"
	MaxScopeCount       = 8
	MaxOperationIDSize  = 160
)

// Error is the stable, non-sensitive error envelope used by the desktop API.
// Error() never includes a grant, prompt, API key, or database contents.
type Error struct {
	Code       string
	StatusCode int
	Message    string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code
}

func newError(code string, statusCode int, message string) *Error {
	return &Error{Code: code, StatusCode: statusCode, Message: message}
}

var (
	ErrInvalidGrant        = newError("DESKTOP_GRANT_INVALID", 401, "桌面 AI 授权无效，请重新登录。")
	ErrExpiredGrant        = newError("DESKTOP_GRANT_EXPIRED", 401, "桌面 AI 授权已过期，请重新申请。")
	ErrRevokedGrant        = newError("DESKTOP_GRANT_REVOKED", 403, "桌面设备授权已撤销，请重新登录。")
	ErrDeviceMismatch      = newError("DESKTOP_DEVICE_MISMATCH", 403, "桌面设备身份不匹配。")
	ErrAudienceMismatch    = newError("DESKTOP_AUDIENCE_MISMATCH", 403, "桌面 AI 授权目标不匹配。")
	ErrScopeDenied         = newError("DESKTOP_SCOPE_DENIED", 403, "当前桌面 AI 授权不包含此操作。")
	ErrEntitlement         = newError("DESKTOP_ENTITLEMENT_REQUIRED", 403, "当前账户没有可用的 AI 权益。")
	ErrQuotaExceeded       = newError("DESKTOP_QUOTA_EXCEEDED", 429, "AI 额度不足，请稍后重试或检查账户权益。")
	ErrRateLimited         = newError("DESKTOP_RATE_LIMITED", 429, "AI 请求过于频繁，请稍后重试。")
	ErrUpstreamUnavailable = newError("DESKTOP_UPSTREAM_UNAVAILABLE", 503, "AI 服务暂时不可用，请稍后重试。")
	ErrTimeout             = newError("DESKTOP_REQUEST_TIMEOUT", 504, "AI 请求超时，请稍后重试。")
	ErrCancelled           = newError("DESKTOP_REQUEST_CANCELLED", 499, "AI 请求已取消。")
	ErrIdempotencyConflict = newError("DESKTOP_IDEMPOTENCY_CONFLICT", 409, "相同请求标识对应的请求内容不一致。")
)

// QuotaWindow is a server-issued snapshot.  Remaining is informational only;
// Reserve must consult the authoritative NewAPI ledger again.
type QuotaWindow struct {
	ID        string `json:"id"`
	Limit     int64  `json:"limit"`
	Remaining int64  `json:"remaining"`
	ResetAt   int64  `json:"reset_at"`
}

// Claims is the signed desktop-ai-grant/v1 payload.
type Claims struct {
	SchemaVersion  string      `json:"schema_version"`
	UserID         string      `json:"user_id"`
	DeviceID       string      `json:"device_id"`
	InstallationID string      `json:"installation_id"`
	ClientType     string      `json:"client_type"`
	Scope          []string    `json:"scope"`
	ModelGroup     string      `json:"model_group"`
	QuotaWindow    QuotaWindow `json:"quota_window"`
	RequestID      string      `json:"request_id,omitempty"`
	jwt.RegisteredClaims
}

// DeviceClaim is produced by the validated device-session middleware.  The
// issuer and verifier accept no user identity from a request body.
type DeviceClaim struct {
	UserID         string
	DeviceID       string
	InstallationID string
	ClientType     string
	Verified       bool
}

// DeviceSessionClaims is the compact, short-lived proof produced by the
// desktop auth/control-plane bridge. It is not a NewAPI access token.
type DeviceSessionClaims struct {
	SchemaVersion  string `json:"schema_version"`
	UserID         string `json:"user_id"`
	DeviceID       string `json:"device_id"`
	InstallationID string `json:"installation_id"`
	ClientType     string `json:"client_type"`
	jwt.RegisteredClaims
}

// DeviceProofClaims is a short-lived, control-plane-signed claim used to
// redeem a local desktop session at NewAPI. Its verifier only needs public
// keys; the signing private key remains in the cloud control plane and is
// never included in a desktop runtime artifact.
type DeviceProofClaims struct {
	SchemaVersion  string `json:"schema_version"`
	UserID         string `json:"user_id"`
	DeviceID       string `json:"device_id"`
	InstallationID string `json:"installation_id"`
	ClientType     string `json:"client_type"`
	jwt.RegisteredClaims
}

// DeviceProofPublicKeysFromEnv loads the public half of the control-plane
// signing key ring. A JSON map allows a bounded dual-key rotation window.
func DeviceProofPublicKeysFromEnv() (map[string]ed25519.PublicKey, error) {
	keys := make(map[string]ed25519.PublicKey)
	if rawMap := strings.TrimSpace(os.Getenv("DESKTOP_DEVICE_PROOF_PUBLIC_KEYS_JSON")); rawMap != "" {
		var values map[string]string
		if err := json.Unmarshal([]byte(rawMap), &values); err != nil {
			return nil, errors.New("DESKTOP_DEVICE_PROOF_PUBLIC_KEYS_JSON is invalid")
		}
		for rawKid, rawPEM := range values {
			kid := strings.TrimSpace(rawKid)
			if kid == "" || strings.TrimSpace(rawPEM) == "" {
				return nil, errors.New("desktop device proof public key map contains an empty entry")
			}
			public, err := ParsePublicKeyPEM(rawPEM)
			if err != nil {
				return nil, err
			}
			keys[kid] = public
		}
	}
	kid := strings.TrimSpace(os.Getenv("DESKTOP_DEVICE_PROOF_ACTIVE_KID"))
	if rawPEM := strings.TrimSpace(os.Getenv("DESKTOP_DEVICE_PROOF_PUBLIC_KEY_PEM")); rawPEM != "" {
		if kid == "" {
			return nil, errors.New("DESKTOP_DEVICE_PROOF_ACTIVE_KID is not configured")
		}
		public, err := ParsePublicKeyPEM(rawPEM)
		if err != nil {
			return nil, err
		}
		keys[kid] = public
	}
	if len(keys) == 0 {
		return nil, errors.New("desktop device proof public keys are not configured")
	}
	return keys, nil
}

// ParseDeviceProof verifies a control-plane-signed device claim. It rejects
// claims outside the short proof window and never accepts identity fields from
// the HTTP body or an unsigned header.
func ParseDeviceProof(raw string, publicKeys map[string]ed25519.PublicKey, now time.Time) (DeviceClaim, error) {
	if strings.TrimSpace(raw) == "" || len(strings.TrimSpace(raw)) > 8192 || len(publicKeys) == 0 {
		return DeviceClaim{}, ErrDeviceMismatch
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithIssuer(DeviceProofIssuer), jwt.WithAudience(DeviceProofAudience))
	var claims DeviceProofClaims
	token, err := parser.ParseWithClaims(strings.TrimSpace(raw), &claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || strings.TrimSpace(kid) == "" {
			return nil, ErrDeviceMismatch
		}
		key, ok := publicKeys[kid]
		if !ok || len(key) != ed25519.PublicKeySize {
			return nil, ErrDeviceMismatch
		}
		return key, nil
	})
	if err != nil || token == nil || !token.Valid {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return DeviceClaim{}, ErrExpiredGrant
		}
		return DeviceClaim{}, ErrDeviceMismatch
	}
	if claims.SchemaVersion != DeviceProofSchema || claims.UserID == "" || claims.DeviceID == "" || claims.InstallationID == "" || claims.ClientType != DefaultClientType || claims.ID == "" || claims.IssuedAt == nil || claims.ExpiresAt == nil {
		return DeviceClaim{}, ErrDeviceMismatch
	}
	now = now.UTC()
	if claims.ExpiresAt.Time.Before(now) || claims.ExpiresAt.Time.Equal(now) || claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time) > DeviceProofTTL+time.Second {
		return DeviceClaim{}, ErrExpiredGrant
	}
	return DeviceClaim{UserID: claims.UserID, DeviceID: claims.DeviceID, InstallationID: claims.InstallationID, ClientType: claims.ClientType, Verified: true}, nil
}

// ParseDeviceSession verifies an HMAC-protected device session. The normal
// production path may stamp DeviceClaim directly from B1's verifier; this
// helper keeps the NewAPI route independently fail-closed for deployments
// that forward the compact session header.
func ParseDeviceSession(raw string, secret []byte, now time.Time) (DeviceClaim, error) {
	if len(secret) < 32 || strings.TrimSpace(raw) == "" {
		return DeviceClaim{}, ErrDeviceMismatch
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithIssuer("musedock-device"))
	var claims DeviceSessionClaims
	token, err := parser.ParseWithClaims(strings.TrimSpace(raw), &claims, func(token *jwt.Token) (any, error) {
		return secret, nil
	})
	if err != nil || token == nil || !token.Valid || claims.SchemaVersion != "desktop-device-session/v1" || claims.UserID == "" || claims.DeviceID == "" || claims.InstallationID == "" || claims.ClientType != DefaultClientType {
		return DeviceClaim{}, ErrDeviceMismatch
	}
	if claims.ExpiresAt == nil || claims.ExpiresAt.Time.Before(now) || claims.ExpiresAt.Time.Equal(now) {
		return DeviceClaim{}, ErrExpiredGrant
	}
	return DeviceClaim{UserID: claims.UserID, DeviceID: claims.DeviceID, InstallationID: claims.InstallationID, ClientType: claims.ClientType, Verified: true}, nil
}

type IssueRequest struct {
	Scope      []string
	ModelGroup string
	Audience   string
	TTL        time.Duration
	RequestID  string
	Quota      QuotaWindow
}

type Envelope struct {
	Grant  string `json:"grant"`
	Claims Claims `json:"claims"`
}

// Keyring supports a current signing key and any still-trusted public keys.
// Keeping the key id in the protected JWS header permits a dual-key rotation
// window without putting private material in the desktop artifact.
type Keyring struct {
	ActiveKid string
	Private   ed25519.PrivateKey
	Public    map[string]ed25519.PublicKey
}

func (k Keyring) signer() (ed25519.PrivateKey, string, error) {
	if len(k.Private) != ed25519.PrivateKeySize || strings.TrimSpace(k.ActiveKid) == "" {
		return nil, "", errors.New("desktop grant signing key is not configured")
	}
	return k.Private, k.ActiveKid, nil
}

func (k Keyring) publicKey(kid string) (ed25519.PublicKey, bool) {
	key, ok := k.Public[kid]
	return key, ok && len(key) == ed25519.PublicKeySize
}

// RevocationStore is deliberately small so the production implementation can
// use the NewAPI database while tests can use MemoryRevocations.
type RevocationStore interface {
	IsGrantRevoked(ctx context.Context, jti string, now time.Time) (bool, error)
	IsDeviceRevoked(ctx context.Context, deviceID string, now time.Time) (bool, error)
	RevokeGrant(ctx context.Context, jti string, until time.Time, reason string) error
	RevokeDevice(ctx context.Context, deviceID string, until time.Time, reason string) error
}

type EntitlementChecker interface {
	HasAIEntitlement(ctx context.Context, userID, modelGroup string) (bool, error)
}

type QuotaReservation struct {
	UserID         string
	OperationID    string
	DeviceID       string
	InstallationID string
	ClientType     string
	Units          int64
	AlreadyDone    bool
}

type QuotaLedger interface {
	Reserve(ctx context.Context, userID, grantJTI, operationID string, units int64) (QuotaReservation, error)
	Settle(ctx context.Context, reservation QuotaReservation, actualUnits int64) error
	Refund(ctx context.Context, reservation QuotaReservation) error
}

// ResizableQuotaLedger can compensate a streaming reservation extension while
// the operation is still reserved. The CAS must verify the reservation target
// observed by the caller so a concurrent extension is never rolled back.
type ResizableQuotaLedger interface {
	RollbackReserve(ctx context.Context, reservation QuotaReservation, targetUnits int64) (QuotaReservation, error)
}

// IdentityQuotaLedger is implemented by the authoritative database ledger.
// It keeps the device identity on the durable charge row instead of relying on
// a later best-effort audit update.
type IdentityQuotaLedger interface {
	ReserveWithIdentity(ctx context.Context, userID, grantJTI, operationID, deviceID, installationID, clientType string, units int64) (QuotaReservation, error)
}

type Service struct {
	Keyring       Keyring
	Audience      string
	Clock         func() time.Time
	Revocations   RevocationStore
	Entitlements  EntitlementChecker
	Quota         QuotaLedger
	DefaultWindow QuotaWindow
}

func (s *Service) now() time.Time {
	if s.Clock != nil {
		return s.Clock().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) audience() string {
	if strings.TrimSpace(s.Audience) != "" {
		return strings.TrimSpace(s.Audience)
	}
	return DefaultAudience
}

func (s *Service) Issue(ctx context.Context, device DeviceClaim, req IssueRequest) (Envelope, error) {
	if !device.Verified || strings.TrimSpace(device.UserID) == "" || strings.TrimSpace(device.DeviceID) == "" || strings.TrimSpace(device.InstallationID) == "" || device.ClientType != DefaultClientType {
		return Envelope{}, ErrDeviceMismatch
	}
	if s.Revocations != nil {
		revoked, err := s.Revocations.IsDeviceRevoked(ctx, device.DeviceID, s.now())
		if err != nil {
			return Envelope{}, err
		}
		if revoked {
			return Envelope{}, ErrRevokedGrant
		}
	}
	if strings.TrimSpace(req.Audience) == "" {
		req.Audience = s.audience()
	}
	if req.Audience != s.audience() {
		return Envelope{}, ErrAudienceMismatch
	}
	if err := validateScope(req.Scope); err != nil {
		return Envelope{}, err
	}
	if strings.TrimSpace(req.ModelGroup) == "" || len(req.ModelGroup) > 120 {
		return Envelope{}, ErrScopeDenied
	}
	if req.TTL <= 0 {
		req.TTL = DefaultTTL
	}
	if req.TTL > MaxTTL {
		req.TTL = MaxTTL
	}
	if req.RequestID != "" && len(req.RequestID) > MaxOperationIDSize {
		return Envelope{}, newError("DESKTOP_REQUEST_ID_INVALID", 400, "请求标识过长。")
	}
	if s.Entitlements != nil {
		allowed, err := s.Entitlements.HasAIEntitlement(ctx, device.UserID, req.ModelGroup)
		if err != nil {
			return Envelope{}, err
		}
		if !allowed {
			return Envelope{}, ErrEntitlement
		}
	}
	now := s.now()
	window := req.Quota
	if window.ID == "" {
		window = s.DefaultWindow
	}
	if window.ID == "" || window.Limit <= 0 || window.ResetAt <= now.Unix() {
		return Envelope{}, ErrQuotaExceeded
	}
	jti, err := randomID()
	if err != nil {
		return Envelope{}, err
	}
	claims := Claims{
		SchemaVersion:  SchemaVersion,
		UserID:         device.UserID,
		DeviceID:       device.DeviceID,
		InstallationID: device.InstallationID,
		ClientType:     device.ClientType,
		Scope:          append([]string(nil), req.Scope...),
		ModelGroup:     req.ModelGroup,
		QuotaWindow:    window,
		RequestID:      req.RequestID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "new-api",
			Subject:   device.UserID,
			Audience:  jwt.ClaimStrings{req.Audience},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
			ExpiresAt: jwt.NewNumericDate(now.Add(req.TTL)),
			ID:        jti,
		},
	}
	privateKey, kid, err := s.Keyring.signer()
	if err != nil {
		return Envelope{}, err
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	token.Header["kid"] = kid
	signed, err := token.SignedString(privateKey)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{Grant: signed, Claims: claims}, nil
}

func (s *Service) Verify(ctx context.Context, raw string, device DeviceClaim, requiredScope string) (Claims, error) {
	if !device.Verified {
		return Claims{}, ErrDeviceMismatch
	}
	parser := jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}), jwt.WithAudience(s.audience()), jwt.WithIssuer("new-api"))
	var claims Claims
	token, err := parser.ParseWithClaims(strings.TrimSpace(raw), &claims, func(token *jwt.Token) (any, error) {
		kid, ok := token.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, ErrInvalidGrant
		}
		key, ok := s.Keyring.publicKey(kid)
		if !ok {
			return nil, ErrInvalidGrant
		}
		return key, nil
	})
	if err != nil || token == nil || !token.Valid {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return Claims{}, ErrExpiredGrant
		}
		if err != nil {
			return Claims{}, fmt.Errorf("%w: %v", ErrInvalidGrant, err)
		}
		return Claims{}, ErrInvalidGrant
	}
	if err := validateClaims(claims, s.now()); err != nil {
		return Claims{}, err
	}
	if claims.UserID != device.UserID || claims.DeviceID != device.DeviceID || claims.InstallationID != device.InstallationID || claims.ClientType != device.ClientType {
		return Claims{}, ErrDeviceMismatch
	}
	if requiredScope != "" && !contains(claims.Scope, requiredScope) {
		return Claims{}, ErrScopeDenied
	}
	if s.Revocations != nil {
		revoked, err := s.Revocations.IsGrantRevoked(ctx, claims.ID, s.now())
		if err != nil {
			return Claims{}, err
		}
		if revoked {
			return Claims{}, ErrRevokedGrant
		}
		revoked, err = s.Revocations.IsDeviceRevoked(ctx, claims.DeviceID, s.now())
		if err != nil {
			return Claims{}, err
		}
		if revoked {
			return Claims{}, ErrRevokedGrant
		}
	}
	// Entitlements are authoritative server state, not a value cached in the
	// signed grant. Re-check them at point of use so a lease/plan revocation
	// takes effect for an already-issued short-lived grant.
	if s.Entitlements != nil {
		allowed, err := s.Entitlements.HasAIEntitlement(ctx, claims.UserID, claims.ModelGroup)
		if err != nil {
			return Claims{}, err
		}
		if !allowed {
			return Claims{}, ErrEntitlement
		}
	}
	return claims, nil
}

func (s *Service) Reserve(ctx context.Context, claims Claims, operationID string, units int64) (QuotaReservation, error) {
	if s.Quota == nil || strings.TrimSpace(operationID) == "" || len(operationID) > MaxOperationIDSize || units <= 0 {
		return QuotaReservation{}, ErrInvalidGrant
	}
	if err := validateClaims(claims, s.now()); err != nil {
		return QuotaReservation{}, err
	}
	if s.Revocations != nil {
		revoked, err := s.Revocations.IsGrantRevoked(ctx, claims.ID, s.now())
		if err != nil {
			return QuotaReservation{}, err
		}
		if revoked {
			return QuotaReservation{}, ErrRevokedGrant
		}
		revoked, err = s.Revocations.IsDeviceRevoked(ctx, claims.DeviceID, s.now())
		if err != nil {
			return QuotaReservation{}, err
		}
		if revoked {
			return QuotaReservation{}, ErrRevokedGrant
		}
	}
	if s.Entitlements != nil {
		allowed, err := s.Entitlements.HasAIEntitlement(ctx, claims.UserID, claims.ModelGroup)
		if err != nil {
			return QuotaReservation{}, err
		}
		if !allowed {
			return QuotaReservation{}, ErrEntitlement
		}
	}
	var reservation QuotaReservation
	var err error
	if ledger, ok := s.Quota.(IdentityQuotaLedger); ok {
		reservation, err = ledger.ReserveWithIdentity(ctx, claims.UserID, claims.ID, operationID, claims.DeviceID, claims.InstallationID, claims.ClientType, units)
	} else {
		reservation, err = s.Quota.Reserve(ctx, claims.UserID, claims.ID, operationID, units)
	}
	if err != nil {
		if errors.Is(err, ErrQuotaExceeded) {
			return QuotaReservation{}, ErrQuotaExceeded
		}
		return QuotaReservation{}, err
	}
	reservation.UserID = claims.UserID
	reservation.OperationID = operationID
	reservation.DeviceID = claims.DeviceID
	reservation.InstallationID = claims.InstallationID
	reservation.ClientType = claims.ClientType
	return reservation, nil
}

func validateScope(scope []string) error {
	if len(scope) == 0 || len(scope) > MaxScopeCount {
		return ErrScopeDenied
	}
	seen := make(map[string]struct{}, len(scope))
	for _, value := range scope {
		value = strings.TrimSpace(value)
		if value == "" || len(value) > 80 {
			return ErrScopeDenied
		}
		if _, ok := seen[value]; ok {
			return ErrScopeDenied
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validateClaims(claims Claims, now time.Time) error {
	if claims.SchemaVersion != SchemaVersion || claims.UserID == "" || claims.DeviceID == "" || claims.InstallationID == "" || claims.ClientType != DefaultClientType || claims.ID == "" || claims.ExpiresAt == nil || claims.IssuedAt == nil {
		return ErrInvalidGrant
	}
	if claims.ExpiresAt.Time.Before(now) || claims.ExpiresAt.Time.Equal(now) {
		return ErrExpiredGrant
	}
	if claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time) > MaxTTL+time.Second {
		return ErrInvalidGrant
	}
	if err := validateScope(claims.Scope); err != nil {
		return err
	}
	if claims.ModelGroup == "" || claims.QuotaWindow.ID == "" || claims.QuotaWindow.Limit <= 0 || claims.QuotaWindow.ResetAt <= now.Unix() {
		return ErrInvalidGrant
	}
	return nil
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func randomID() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ParsePrivateKeyPEM and ParsePublicKeyPEM are used by the environment-backed
// route configuration. They reject non-Ed25519 material before signing.
func ParsePrivateKeyPEM(raw string) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("desktop grant private key PEM is invalid")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("desktop grant private key PEM is invalid")
	}
	private, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("desktop grant private key must be Ed25519")
	}
	return private, nil
}

func ParsePublicKeyPEM(raw string) (ed25519.PublicKey, error) {
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("desktop grant public key PEM is invalid")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("desktop grant public key PEM is invalid")
	}
	public, ok := key.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("desktop grant public key must be Ed25519")
	}
	return public, nil
}

func NewKeyringFromEnv() (Keyring, error) {
	private, err := ParsePrivateKeyPEM(os.Getenv("DESKTOP_AI_GRANT_PRIVATE_KEY_PEM"))
	if err != nil {
		return Keyring{}, err
	}
	kid := strings.TrimSpace(os.Getenv("DESKTOP_AI_GRANT_ACTIVE_KID"))
	if kid == "" {
		return Keyring{}, errors.New("DESKTOP_AI_GRANT_ACTIVE_KID is not configured")
	}
	publicKeys := make(map[string]ed25519.PublicKey)
	// During a rotation window NewAPI may trust both the newly active key and
	// the previous verification key. The JSON map is server configuration only;
	// no private key is shipped to the desktop runtime.
	if rawMap := strings.TrimSpace(os.Getenv("DESKTOP_AI_GRANT_PUBLIC_KEYS_JSON")); rawMap != "" {
		var values map[string]string
		if err := json.Unmarshal([]byte(rawMap), &values); err != nil {
			return Keyring{}, errors.New("DESKTOP_AI_GRANT_PUBLIC_KEYS_JSON is invalid")
		}
		for rawKid, rawPEM := range values {
			keyID := strings.TrimSpace(rawKid)
			if keyID == "" || strings.TrimSpace(rawPEM) == "" {
				return Keyring{}, errors.New("desktop grant public key map contains an empty entry")
			}
			public, err := ParsePublicKeyPEM(rawPEM)
			if err != nil {
				return Keyring{}, err
			}
			publicKeys[keyID] = public
		}
	}
	// Keep the single-key variable as a backwards-compatible migration path.
	// It also makes it possible to activate a new key without changing the map
	// and then remove the old key after all grants have expired.
	if rawPEM := strings.TrimSpace(os.Getenv("DESKTOP_AI_GRANT_PUBLIC_KEY_PEM")); rawPEM != "" {
		public, err := ParsePublicKeyPEM(rawPEM)
		if err != nil {
			return Keyring{}, err
		}
		publicKeys[kid] = public
	}
	if len(publicKeys) == 0 {
		return Keyring{}, errors.New("desktop grant public keys are not configured")
	}
	if _, ok := publicKeys[kid]; !ok {
		return Keyring{}, errors.New("active desktop grant key is not trusted")
	}
	return Keyring{ActiveKid: kid, Private: private, Public: publicKeys}, nil
}

// MemoryRevocations is useful for unit tests and local development. Production
// routes use the database implementation so device revoke survives restart.
type MemoryRevocations struct {
	mu      sync.RWMutex
	grants  map[string]time.Time
	devices map[string]time.Time
}

func NewMemoryRevocations() *MemoryRevocations {
	return &MemoryRevocations{grants: map[string]time.Time{}, devices: map[string]time.Time{}}
}

func (m *MemoryRevocations) IsGrantRevoked(_ context.Context, jti string, now time.Time) (bool, error) {
	m.mu.RLock()
	until, ok := m.grants[jti]
	m.mu.RUnlock()
	return ok && until.After(now), nil
}

func (m *MemoryRevocations) IsDeviceRevoked(_ context.Context, deviceID string, now time.Time) (bool, error) {
	m.mu.RLock()
	until, ok := m.devices[deviceID]
	m.mu.RUnlock()
	return ok && until.After(now), nil
}

func (m *MemoryRevocations) RevokeGrant(_ context.Context, jti string, until time.Time, _ string) error {
	m.mu.Lock()
	m.grants[jti] = until
	m.mu.Unlock()
	return nil
}

func (m *MemoryRevocations) RevokeDevice(_ context.Context, deviceID string, until time.Time, _ string) error {
	m.mu.Lock()
	m.devices[deviceID] = until
	m.mu.Unlock()
	return nil
}

// MemoryQuotaLedger models atomic server-side reserve and idempotency for
// contract tests. It is not used by the production route unless explicitly
// injected by a test harness.
type MemoryQuotaLedger struct {
	mu       sync.Mutex
	balance  map[string]int64
	seen     map[string]QuotaReservation
	grantJTI map[string]string
	status   map[string]string
	actual   map[string]int64
}

func NewMemoryQuotaLedger(initial map[string]int64) *MemoryQuotaLedger {
	copyBalance := make(map[string]int64, len(initial))
	for userID, amount := range initial {
		copyBalance[userID] = amount
	}
	return &MemoryQuotaLedger{
		balance:  copyBalance,
		seen:     map[string]QuotaReservation{},
		grantJTI: map[string]string{},
		status:   map[string]string{},
		actual:   map[string]int64{},
	}
}

func (m *MemoryQuotaLedger) Reserve(ctx context.Context, userID, grantJTI, operationID string, units int64) (QuotaReservation, error) {
	return m.reserve(ctx, userID, grantJTI, operationID, "", "", "", units)
}

func (m *MemoryQuotaLedger) ReserveWithIdentity(ctx context.Context, userID, grantJTI, operationID, deviceID, installationID, clientType string, units int64) (QuotaReservation, error) {
	return m.reserve(ctx, userID, grantJTI, operationID, deviceID, installationID, clientType, units)
}

func (m *MemoryQuotaLedger) reserve(_ context.Context, userID, grantJTI, operationID, deviceID, installationID, clientType string, units int64) (QuotaReservation, error) {
	if units <= 0 || strings.TrimSpace(operationID) == "" || len(operationID) > MaxOperationIDSize {
		return QuotaReservation{}, ErrInvalidGrant
	}
	key := userID + "\x00" + operationID
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.seen[key]; ok {
		if existing.UserID != userID || m.grantJTI[key] != grantJTI {
			return QuotaReservation{}, ErrIdempotencyConflict
		}
		if (deviceID != "" && existing.DeviceID != deviceID) || (installationID != "" && existing.InstallationID != installationID) || (clientType != "" && existing.ClientType != clientType) {
			return QuotaReservation{}, ErrIdempotencyConflict
		}
		if m.status[key] != "reserved" {
			// Settled/refunded same units → AlreadyDone without double charge.
			if existing.Units == units {
				existing.AlreadyDone = true
				return existing, nil
			}
			return QuotaReservation{}, ErrIdempotencyConflict
		}
		switch {
		case existing.Units == units:
			// Reserved same units is an idempotent reuse; keep AlreadyDone false
			// so a later Settle can still mark the receipt settled.
			existing.AlreadyDone = false
			return existing, nil
		case units < existing.Units:
			return QuotaReservation{}, ErrIdempotencyConflict
		default:
			increment := units - existing.Units
			if m.balance[userID] < increment {
				return QuotaReservation{}, ErrQuotaExceeded
			}
			m.balance[userID] -= increment
			existing.Units = units
			existing.AlreadyDone = false
			m.seen[key] = existing
			return existing, nil
		}
	}
	if m.balance[userID] < units {
		return QuotaReservation{}, ErrQuotaExceeded
	}
	m.balance[userID] -= units
	reservation := QuotaReservation{UserID: userID, OperationID: operationID, DeviceID: deviceID, InstallationID: installationID, ClientType: clientType, Units: units}
	m.seen[key] = reservation
	m.grantJTI[key] = grantJTI
	m.status[key] = "reserved"
	return reservation, nil
}

func (m *MemoryQuotaLedger) Settle(_ context.Context, reservation QuotaReservation, actualUnits int64) error {
	if reservation.AlreadyDone {
		return nil
	}
	if actualUnits < 0 || actualUnits > reservation.Units {
		return ErrInvalidGrant
	}
	key := reservation.UserID + "\x00" + reservation.OperationID
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status[key] != "reserved" {
		return nil
	}
	if actualUnits < reservation.Units {
		m.balance[reservation.UserID] += reservation.Units - actualUnits
	}
	m.actual[key] = actualUnits
	m.status[key] = "settled"
	return nil
}

func (m *MemoryQuotaLedger) Refund(_ context.Context, reservation QuotaReservation) error {
	if reservation.AlreadyDone {
		return nil
	}
	key := reservation.UserID + "\x00" + reservation.OperationID
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status[key] != "reserved" {
		return nil
	}
	m.balance[reservation.UserID] += reservation.Units
	m.status[key] = "refunded"
	return nil
}

func (m *MemoryQuotaLedger) RollbackReserve(_ context.Context, reservation QuotaReservation, targetUnits int64) (QuotaReservation, error) {
	if reservation.AlreadyDone || targetUnits < 0 || targetUnits > reservation.Units {
		return QuotaReservation{}, ErrInvalidGrant
	}
	if targetUnits == reservation.Units {
		return reservation, nil
	}
	key := reservation.UserID + "\x00" + reservation.OperationID
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.seen[key]
	if !ok {
		return QuotaReservation{}, ErrInvalidGrant
	}
	if m.status[key] != "reserved" {
		if existing.Units == targetUnits {
			return existing, nil
		}
		return QuotaReservation{}, errChargeRace
	}
	if existing.Units != reservation.Units {
		return QuotaReservation{}, errChargeRace
	}
	m.balance[reservation.UserID] += existing.Units - targetUnits
	existing.Units = targetUnits
	existing.AlreadyDone = false
	m.seen[key] = existing
	return existing, nil
}

// ErrorForHTTP maps internal failures without exposing upstream details.
func ErrorForHTTP(err error) *Error {
	if err == nil {
		return nil
	}
	var grantErr *Error
	if errors.As(err, &grantErr) {
		return grantErr
	}
	return newError("DESKTOP_AI_UNAVAILABLE", 503, "AI 服务暂时不可用，请稍后重试。")
}
