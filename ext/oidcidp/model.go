package oidcidp

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	oidcDefaultRSAKeyBits           = 2048
	oidcDefaultClientIDLen          = 24
	oidcDefaultClientSecretLen      = 48
	oidcDefaultAuthorizationCodeLen = 64
	oidcDefaultAccessTokenLen       = 48
	oidcDefaultRefreshTokenLen      = 64
	oidcClientIDPrefix              = "oidc_"
	oidcClientSecretPrefix          = "oidc_sec_"
	oidcAuthorizationCodePrefix     = "oidc_code_"
	oidcAccessTokenPrefix           = "oidc_at_"
	oidcRefreshTokenPrefix          = "oidc_rt_"
	oidcClientTypePublic            = "public"
	oidcClientTypeConfidential      = "confidential"
	oidcTokenTypeHintAccessToken    = "access_token"
	oidcTokenTypeHintRefreshToken   = "refresh_token"
	oidcDefaultScope                = "openid profile email"
)

var oidcScopePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9:._-]*$`)

// OIDCClient stores OAuth/OIDC clients.
// redirect_uris/scopes are JSON string arrays persisted in TEXT columns.
type OIDCClient struct {
	Id               int       `json:"id" gorm:"primaryKey"`
	ClientID         string    `json:"client_id" gorm:"type:varchar(128);not null;uniqueIndex"`
	ClientSecretHash string    `json:"-" gorm:"column:client_secret_hash;type:varchar(128);not null"`
	Name             string    `json:"name" gorm:"type:varchar(128);not null"`
	RedirectURIs     string    `json:"redirect_uris" gorm:"type:text;not null"`
	Scopes           string    `json:"scopes" gorm:"type:text;not null"`
	ClientType       string    `json:"client_type" gorm:"type:varchar(32);not null;default:'confidential';index"`
	Enabled          bool      `json:"enabled" gorm:"index"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (OIDCClient) TableName() string {
	return "oauth_clients"
}

// OIDCAuthorizationCode stores one-time authorization codes (hashed at rest).
type OIDCAuthorizationCode struct {
	Id                  int        `json:"id" gorm:"primaryKey"`
	CodeHash            string     `json:"-" gorm:"column:code_hash;type:varchar(128);not null;uniqueIndex"`
	ClientID            string     `json:"client_id" gorm:"type:varchar(128);not null;index"`
	UserID              int        `json:"user_id" gorm:"not null;index"`
	RedirectURI         string     `json:"redirect_uri" gorm:"type:text;not null"`
	Scope               string     `json:"scope" gorm:"type:text"`
	Nonce               string     `json:"nonce" gorm:"type:varchar(255);default:''"`
	CodeChallenge       string     `json:"code_challenge" gorm:"type:varchar(255);default:''"`
	CodeChallengeMethod string     `json:"code_challenge_method" gorm:"type:varchar(32);default:''"`
	ExpiresAt           time.Time  `json:"expires_at" gorm:"index"`
	ConsumedAt          *time.Time `json:"consumed_at,omitempty" gorm:"index"`
	CreatedAt           time.Time  `json:"created_at"`
}

func (OIDCAuthorizationCode) TableName() string {
	return "oauth_authorization_codes"
}

// OIDCToken stores hashed access/refresh tokens and their lifecycle.
type OIDCToken struct {
	Id                       int        `json:"id" gorm:"primaryKey"`
	ClientID                 string     `json:"client_id" gorm:"type:varchar(128);not null;index"`
	UserID                   int        `json:"user_id" gorm:"not null;index"`
	Subject                  string     `json:"subject" gorm:"type:varchar(128);default:''"`
	Scope                    string     `json:"scope" gorm:"type:text"`
	AccessTokenHash          string     `json:"-" gorm:"column:access_token_hash;type:varchar(128);not null;uniqueIndex"`
	RefreshTokenHash         string     `json:"-" gorm:"column:refresh_token_hash;type:varchar(128);index"`
	PreviousRefreshTokenHash string     `json:"-" gorm:"column:previous_refresh_token_hash;type:varchar(128)"`
	AccessTokenExpiresAt     time.Time  `json:"access_token_expires_at" gorm:"index"`
	RefreshTokenExpiresAt    *time.Time `json:"refresh_token_expires_at,omitempty" gorm:"index"`
	RevokedAt                *time.Time `json:"revoked_at,omitempty" gorm:"index"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

func (OIDCToken) TableName() string {
	return "oauth_tokens"
}

// OIDCSigningKey stores signing key material (private PEM + public JWK JSON).
type OIDCSigningKey struct {
	Id         int       `json:"id" gorm:"primaryKey"`
	Kid        string    `json:"kid" gorm:"type:varchar(128);not null;uniqueIndex"`
	Alg        string    `json:"alg" gorm:"type:varchar(32);not null;default:'RS256'"`
	PrivateKey string    `json:"-" gorm:"column:private_key;type:text;not null"`
	PublicJWK  string    `json:"public_jwk" gorm:"column:public_jwk;type:text;not null"`
	Active     bool      `json:"active" gorm:"index"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (OIDCSigningKey) TableName() string {
	return "oauth_signing_keys"
}

type CreateOIDCClientInput struct {
	ClientID     string   `json:"client_id"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Scopes       []string `json:"scopes"`
	ClientType   string   `json:"client_type"`
	Enabled      *bool    `json:"enabled"`
}

type CreateAuthorizationCodeInput struct {
	ClientID            string     `json:"client_id"`
	UserID              int        `json:"user_id"`
	RedirectURI         string     `json:"redirect_uri"`
	Scope               string     `json:"scope"`
	Nonce               string     `json:"nonce"`
	CodeChallenge       string     `json:"code_challenge"`
	CodeChallengeMethod string     `json:"code_challenge_method"`
	ExpiresAt           *time.Time `json:"expires_at"`
}

type CreateOIDCTokenInput struct {
	ClientID              string     `json:"client_id"`
	UserID                int        `json:"user_id"`
	Subject               string     `json:"subject"`
	Scope                 string     `json:"scope"`
	AccessTokenExpiresAt  *time.Time `json:"access_token_expires_at"`
	RefreshTokenExpiresAt *time.Time `json:"refresh_token_expires_at"`
}

func SerializeOIDCStringArray(items []string) (string, error) {
	normalized := normalizeOIDCStringArray(items)
	if len(normalized) == 0 {
		return "", errors.New("empty string list")
	}
	raw, err := common.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func ParseOIDCStringArray(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty json string")
	}
	var parsed []string
	if err := common.UnmarshalJsonStr(trimmed, &parsed); err != nil {
		return nil, err
	}
	normalized := normalizeOIDCStringArray(parsed)
	if len(normalized) == 0 {
		return nil, errors.New("empty string list")
	}
	return normalized, nil
}

func (c *OIDCClient) GetRedirectURIList() ([]string, error) {
	return ParseOIDCStringArray(c.RedirectURIs)
}

func (c *OIDCClient) SetRedirectURIList(redirectURIs []string) error {
	if err := ValidateOIDCRedirectURIs(redirectURIs); err != nil {
		return err
	}
	serialized, err := SerializeOIDCStringArray(redirectURIs)
	if err != nil {
		return err
	}
	c.RedirectURIs = serialized
	return nil
}

func (c *OIDCClient) GetScopeList() ([]string, error) {
	return ParseOIDCStringArray(c.Scopes)
}

func (c *OIDCClient) SetScopeList(scopes []string) error {
	if err := ValidateOIDCScopeItems(scopes); err != nil {
		return err
	}
	serialized, err := SerializeOIDCStringArray(scopes)
	if err != nil {
		return err
	}
	c.Scopes = serialized
	return nil
}

func normalizeOIDCStringArray(items []string) []string {
	result := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		clean := strings.TrimSpace(item)
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		result = append(result, clean)
	}
	return result
}

func NormalizeOIDCClientType(clientType string) string {
	switch strings.ToLower(strings.TrimSpace(clientType)) {
	case oidcClientTypePublic:
		return oidcClientTypePublic
	default:
		return oidcClientTypeConfidential
	}
}

func ValidateOIDCClientType(clientType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(clientType)) {
	case "":
		return oidcClientTypeConfidential, nil
	case oidcClientTypePublic:
		return oidcClientTypePublic, nil
	case oidcClientTypeConfidential:
		return oidcClientTypeConfidential, nil
	default:
		return "", fmt.Errorf("invalid client type: %s", strings.TrimSpace(clientType))
	}
}

func SplitOIDCScopeString(scope string) []string {
	return normalizeOIDCStringArray(strings.Fields(scope))
}

func ValidateOIDCRedirectURIs(redirectURIs []string) error {
	normalized := normalizeOIDCStringArray(redirectURIs)
	if len(normalized) == 0 {
		return errors.New("at least one redirect uri is required")
	}
	for _, redirectURI := range normalized {
		if err := validateOIDCRedirectURI(redirectURI); err != nil {
			return err
		}
	}
	return nil
}

func validateOIDCRedirectURI(redirectURI string) error {
	parsed, err := url.Parse(redirectURI)
	if err != nil {
		return fmt.Errorf("invalid redirect uri: %w", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("redirect uri must use http or https")
	}
	if parsed.Host == "" {
		return errors.New("redirect uri must be absolute")
	}
	if parsed.Fragment != "" {
		return errors.New("redirect uri must not contain fragment")
	}
	return nil
}

func IsRedirectURIExactMatch(registered []string, redirectURI string) bool {
	cleanTarget := strings.TrimSpace(redirectURI)
	if cleanTarget == "" {
		return false
	}
	for _, item := range normalizeOIDCStringArray(registered) {
		if item == cleanTarget {
			return true
		}
	}
	return false
}

func ValidateOIDCClientRedirectURI(client *OIDCClient, redirectURI string) error {
	if client == nil {
		return errors.New("oidc client is nil")
	}
	registered, err := client.GetRedirectURIList()
	if err != nil {
		return err
	}
	if !IsRedirectURIExactMatch(registered, redirectURI) {
		return errors.New("redirect uri mismatch")
	}
	return nil
}

func ValidateOIDCScopeItems(scopes []string) error {
	normalized := normalizeOIDCStringArray(scopes)
	if len(normalized) == 0 {
		return errors.New("at least one scope is required")
	}
	for _, scope := range normalized {
		if !oidcScopePattern.MatchString(scope) {
			return fmt.Errorf("invalid scope: %s", scope)
		}
	}
	return nil
}

func ValidateOIDCRequestedScopes(client *OIDCClient, requestedScopes []string) error {
	if client == nil {
		return errors.New("oidc client is nil")
	}
	allowed, err := client.GetScopeList()
	if err != nil {
		return err
	}
	if err := ValidateOIDCScopeItems(allowed); err != nil {
		return err
	}
	requested := normalizeOIDCStringArray(requestedScopes)
	if len(requested) == 0 {
		return errors.New("requested scopes are empty")
	}
	if err := ValidateOIDCScopeItems(requested); err != nil {
		return err
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, scope := range allowed {
		allowedSet[scope] = struct{}{}
	}
	for _, scope := range requested {
		if _, ok := allowedSet[scope]; !ok {
			return fmt.Errorf("scope not allowed: %s", scope)
		}
	}
	return nil
}

func CreateOIDCClient(input *CreateOIDCClientInput) (*OIDCClient, string, error) {
	if input == nil {
		return nil, "", errors.New("create oidc client input is nil")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, "", errors.New("client name is required")
	}
	if err := ValidateOIDCRedirectURIs(input.RedirectURIs); err != nil {
		return nil, "", err
	}
	if err := ValidateOIDCScopeItems(input.Scopes); err != nil {
		return nil, "", err
	}
	clientType, err := ValidateOIDCClientType(input.ClientType)
	if err != nil {
		return nil, "", err
	}
	clientID := strings.TrimSpace(input.ClientID)
	if clientID == "" {
		randomPart, genErr := common.GenerateRandomCharsKey(oidcDefaultClientIDLen)
		if genErr != nil {
			return nil, "", genErr
		}
		clientID = oidcClientIDPrefix + randomPart
	}
	plainSecret := ""
	secretHash := ""
	if clientType == oidcClientTypeConfidential {
		plainSecret, err = generateOIDCClientSecret()
		if err != nil {
			return nil, "", err
		}
		secretHash = hashOIDCValue(plainSecret)
	}
	redirectURIs, err := SerializeOIDCStringArray(input.RedirectURIs)
	if err != nil {
		return nil, "", err
	}
	scopes, err := SerializeOIDCStringArray(input.Scopes)
	if err != nil {
		return nil, "", err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	client := &OIDCClient{
		ClientID:         clientID,
		ClientSecretHash: secretHash,
		Name:             name,
		RedirectURIs:     redirectURIs,
		Scopes:           scopes,
		ClientType:       clientType,
		Enabled:          enabled,
	}
	if err := modelDB().Create(client).Error; err != nil {
		return nil, "", err
	}
	return client, plainSecret, nil
}

func ListOIDCClients() ([]*OIDCClient, error) {
	var clients []*OIDCClient
	if err := modelDB().Order("id asc").Find(&clients).Error; err != nil {
		return nil, err
	}
	return clients, nil
}

func GetOIDCClientByClientID(clientID string) (*OIDCClient, error) {
	cleanID := strings.TrimSpace(clientID)
	if cleanID == "" {
		return nil, errors.New("client id is required")
	}
	var client OIDCClient
	if err := modelDB().Where("client_id = ?", cleanID).First(&client).Error; err != nil {
		return nil, err
	}
	return &client, nil
}

// UpdateOIDCClient updates mutable client fields. client_id and
// client_secret_hash are never changed here; secrets rotate only through
// RotateOIDCClientSecret.
func UpdateOIDCClient(client *OIDCClient) error {
	if client == nil {
		return errors.New("oidc client is nil")
	}
	var existing OIDCClient
	switch {
	case client.Id > 0:
		if err := modelDB().Where("id = ?", client.Id).First(&existing).Error; err != nil {
			return err
		}
	case strings.TrimSpace(client.ClientID) != "":
		if err := modelDB().Where("client_id = ?", strings.TrimSpace(client.ClientID)).First(&existing).Error; err != nil {
			return err
		}
	default:
		return errors.New("client id or id is required")
	}
	cleanName := strings.TrimSpace(client.Name)
	if cleanName == "" {
		return errors.New("client name is required")
	}
	redirectURIs, err := ParseOIDCStringArray(client.RedirectURIs)
	if err != nil {
		return err
	}
	if err := ValidateOIDCRedirectURIs(redirectURIs); err != nil {
		return err
	}
	scopes, err := ParseOIDCStringArray(client.Scopes)
	if err != nil {
		return err
	}
	if err := ValidateOIDCScopeItems(scopes); err != nil {
		return err
	}
	clientType, err := ValidateOIDCClientType(client.ClientType)
	if err != nil {
		return err
	}
	updates := map[string]any{
		"name":          cleanName,
		"redirect_uris": client.RedirectURIs,
		"scopes":        client.Scopes,
		"client_type":   clientType,
		"enabled":       client.Enabled,
	}
	if err := modelDB().Model(&OIDCClient{}).Where("id = ?", existing.Id).Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

func DeleteOIDCClient(clientID string) error {
	cleanID := strings.TrimSpace(clientID)
	if cleanID == "" {
		return errors.New("client id is required")
	}
	return modelDB().Where("client_id = ?", cleanID).Delete(&OIDCClient{}).Error
}

func SetOIDCClientEnabled(clientID string, enabled bool) error {
	cleanID := strings.TrimSpace(clientID)
	if cleanID == "" {
		return errors.New("client id is required")
	}
	return modelDB().Model(&OIDCClient{}).Where("client_id = ?", cleanID).Update("enabled", enabled).Error
}

func DisableOIDCClient(clientID string) error {
	return SetOIDCClientEnabled(clientID, false)
}

func EnableOIDCClient(clientID string) error {
	return SetOIDCClientEnabled(clientID, true)
}

// ValidateOIDCClientSecret validates a confidential client secret with a
// constant-time hash comparison.
func ValidateOIDCClientSecret(clientID, secret string) (*OIDCClient, error) {
	computedHash := hashOIDCValue(secret)
	client, err := GetOIDCClientByClientID(clientID)
	if err != nil {
		return nil, err
	}
	if !client.Enabled {
		return nil, errors.New("oidc client is disabled")
	}
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("client secret is required")
	}
	if subtle.ConstantTimeCompare([]byte(client.ClientSecretHash), []byte(computedHash)) != 1 {
		return nil, errors.New("invalid client secret")
	}
	return client, nil
}

func RotateOIDCClientSecret(clientID string) (*OIDCClient, string, error) {
	cleanID := strings.TrimSpace(clientID)
	if cleanID == "" {
		return nil, "", errors.New("client id is required")
	}
	client, err := GetOIDCClientByClientID(cleanID)
	if err != nil {
		return nil, "", err
	}
	if strings.EqualFold(strings.TrimSpace(client.ClientType), oidcClientTypePublic) {
		return nil, "", errors.New("public client does not use client secret")
	}
	plainSecret, err := generateOIDCClientSecret()
	if err != nil {
		return nil, "", err
	}
	secretHash := hashOIDCValue(plainSecret)
	if err := modelDB().Model(&OIDCClient{}).Where("id = ?", client.Id).Update("client_secret_hash", secretHash).Error; err != nil {
		return nil, "", err
	}
	client.ClientSecretHash = secretHash
	return client, plainSecret, nil
}

func modelDB() *gorm.DB {
	return model.DB
}

func generateOIDCClientSecret() (string, error) {
	secret, err := common.GenerateRandomCharsKey(oidcDefaultClientSecretLen)
	if err != nil {
		return "", err
	}
	return oidcClientSecretPrefix + secret, nil
}

func hashOIDCValue(raw string) string {
	return common.GenerateHMAC("oidc:" + raw)
}
