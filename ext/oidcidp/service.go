package oidcidp

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

var ErrRefreshTokenReuse = errors.New("refresh token reuse detected: token family revoked")

type OIDCCleanupResult struct {
	DeletedAuthorizationCodes int64 `json:"deleted_authorization_codes"`
	DeletedTokens             int64 `json:"deleted_tokens"`
}

func CreateAuthorizationCode(input *CreateAuthorizationCodeInput) (string, error) {
	if input == nil {
		return "", errors.New("create authorization code input is nil")
	}
	clientID := strings.TrimSpace(input.ClientID)
	if clientID == "" {
		return "", errors.New("client id is required")
	}
	if input.UserID <= 0 {
		return "", errors.New("user id is required")
	}
	redirectURI := strings.TrimSpace(input.RedirectURI)
	if err := validateOIDCRedirectURI(redirectURI); err != nil {
		return "", err
	}
	expiresAt, err := resolveAuthorizationCodeExpiry(input.ExpiresAt)
	if err != nil {
		return "", err
	}
	for range 3 {
		rawCode, genErr := generateOIDCAuthorizationCode()
		if genErr != nil {
			return "", genErr
		}
		record := &OIDCAuthorizationCode{
			CodeHash:            hashOIDCValue(rawCode),
			ClientID:            clientID,
			UserID:              input.UserID,
			RedirectURI:         redirectURI,
			Scope:               strings.TrimSpace(input.Scope),
			Nonce:               strings.TrimSpace(input.Nonce),
			CodeChallenge:       strings.TrimSpace(input.CodeChallenge),
			CodeChallengeMethod: strings.TrimSpace(input.CodeChallengeMethod),
			ExpiresAt:           expiresAt,
		}
		if err := modelDB().Create(record).Error; err != nil {
			continue
		}
		return rawCode, nil
	}
	return "", errors.New("failed to generate unique authorization code")
}

// ConsumeAuthorizationCode atomically consumes a one-time authorization code
// only when it is unconsumed, unexpired, and bound to the client and exact
// redirect URI presented at the token endpoint.
func ConsumeAuthorizationCode(code, clientID, redirectURI string) (*OIDCAuthorizationCode, error) {
	cleanCode := strings.TrimSpace(code)
	cleanClientID := strings.TrimSpace(clientID)
	cleanRedirectURI := strings.TrimSpace(redirectURI)
	if cleanCode == "" {
		return nil, errors.New("authorization code is required")
	}
	if cleanClientID == "" {
		return nil, errors.New("client id is required")
	}
	if cleanRedirectURI == "" {
		return nil, errors.New("redirect uri is required")
	}
	codeHash := hashOIDCValue(cleanCode)
	var consumed OIDCAuthorizationCode
	err := modelDB().Transaction(func(tx *gorm.DB) error {
		var record OIDCAuthorizationCode
		if err := tx.Where("code_hash = ? AND client_id = ?", codeHash, cleanClientID).First(&record).Error; err != nil {
			return err
		}
		if record.RedirectURI != cleanRedirectURI {
			return errors.New("redirect uri mismatch")
		}
		if record.ConsumedAt != nil {
			return errors.New("authorization code already consumed")
		}
		now := time.Now()
		if now.After(record.ExpiresAt) {
			return errors.New("authorization code expired")
		}
		result := tx.Model(&OIDCAuthorizationCode{}).
			Where("id = ? AND consumed_at IS NULL AND expires_at > ?", record.Id, now).
			Update("consumed_at", now)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("authorization code already consumed")
		}
		record.ConsumedAt = &now
		consumed = record
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &consumed, nil
}

func CreateOIDCToken(input *CreateOIDCTokenInput) (*OIDCToken, string, string, error) {
	if input == nil {
		return nil, "", "", errors.New("create oidc token input is nil")
	}
	clientID := strings.TrimSpace(input.ClientID)
	if clientID == "" {
		return nil, "", "", errors.New("client id is required")
	}
	if input.UserID <= 0 {
		return nil, "", "", errors.New("user id is required")
	}
	accessExpiresAt, err := resolveAccessTokenExpiry(input.AccessTokenExpiresAt)
	if err != nil {
		return nil, "", "", err
	}
	refreshExpiresAt, err := resolveRefreshTokenExpiry(input.RefreshTokenExpiresAt)
	if err != nil {
		return nil, "", "", err
	}
	scope := strings.TrimSpace(input.Scope)
	if scope != "" {
		if err := ValidateOIDCScopeItems(SplitOIDCScopeString(scope)); err != nil {
			return nil, "", "", err
		}
	}
	accessToken, err := generateOIDCAccessToken()
	if err != nil {
		return nil, "", "", err
	}
	refreshToken, err := generateOIDCRefreshToken()
	if err != nil {
		return nil, "", "", err
	}
	token := &OIDCToken{
		ClientID:              clientID,
		UserID:                input.UserID,
		Subject:               strings.TrimSpace(input.Subject),
		Scope:                 scope,
		AccessTokenHash:       hashOIDCValue(accessToken),
		RefreshTokenHash:      hashOIDCValue(refreshToken),
		AccessTokenExpiresAt:  accessExpiresAt,
		RefreshTokenExpiresAt: &refreshExpiresAt,
	}
	if err := modelDB().Create(token).Error; err != nil {
		return nil, "", "", err
	}
	return token, accessToken, refreshToken, nil
}

func GetOIDCTokenByAccessToken(accessToken string) (*OIDCToken, error) {
	clean := strings.TrimSpace(accessToken)
	if clean == "" {
		return nil, errors.New("access token is required")
	}
	var token OIDCToken
	if err := modelDB().Where("access_token_hash = ? AND revoked_at IS NULL", hashOIDCValue(clean)).First(&token).Error; err != nil {
		return nil, err
	}
	if time.Now().After(token.AccessTokenExpiresAt) {
		return nil, errors.New("access token expired")
	}
	return &token, nil
}

func GetOIDCTokenByRefreshToken(refreshToken string) (*OIDCToken, error) {
	clean := strings.TrimSpace(refreshToken)
	if clean == "" {
		return nil, errors.New("refresh token is required")
	}
	tokenHash := hashOIDCValue(clean)
	var token OIDCToken
	if err := modelDB().Where("refresh_token_hash = ? AND revoked_at IS NULL", tokenHash).First(&token).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			var reused OIDCToken
			if reuseErr := modelDB().Where("previous_refresh_token_hash = ? AND revoked_at IS NULL", tokenHash).First(&reused).Error; reuseErr == nil {
				_ = revokeTokenFamily(modelDB(), reused.ClientID, reused.UserID, time.Now())
				return nil, ErrRefreshTokenReuse
			}
		}
		return nil, err
	}
	if token.RefreshTokenExpiresAt != nil && time.Now().After(*token.RefreshTokenExpiresAt) {
		return nil, errors.New("refresh token expired")
	}
	return &token, nil
}

type refreshRotationValues struct {
	clientID         string
	userID           int
	subject          string
	scope            string
	accessExpiresAt  time.Time
	refreshExpiresAt time.Time
}

func resolveRefreshRotation(current *OIDCToken, input *CreateOIDCTokenInput) (refreshRotationValues, error) {
	values := refreshRotationValues{
		clientID: current.ClientID,
		userID:   current.UserID,
		subject:  current.Subject,
		scope:    current.Scope,
	}
	var accessExpiresAt, refreshExpiresAt *time.Time
	if input != nil {
		if clientID := strings.TrimSpace(input.ClientID); clientID != "" {
			if clientID != current.ClientID {
				return values, errors.New("client id mismatch for refresh token rotation")
			}
			values.clientID = clientID
		}
		if input.UserID > 0 {
			if input.UserID != current.UserID {
				return values, errors.New("user id mismatch for refresh token rotation")
			}
			values.userID = input.UserID
		}
		if subject := strings.TrimSpace(input.Subject); subject != "" {
			values.subject = subject
		}
		if scope := strings.TrimSpace(input.Scope); scope != "" {
			if err := ValidateOIDCScopeItems(SplitOIDCScopeString(scope)); err != nil {
				return values, err
			}
			values.scope = scope
		}
		accessExpiresAt = input.AccessTokenExpiresAt
		refreshExpiresAt = input.RefreshTokenExpiresAt
	}
	var err error
	values.accessExpiresAt, err = resolveAccessTokenExpiry(accessExpiresAt)
	if err != nil {
		return values, err
	}
	values.refreshExpiresAt, err = resolveRefreshTokenExpiry(refreshExpiresAt)
	if err != nil {
		return values, err
	}
	return values, nil
}

func applyRefreshRotation(token *OIDCToken, values refreshRotationValues, accessHash, refreshHash, previousRefreshHash string) {
	token.ClientID = values.clientID
	token.UserID = values.userID
	token.Subject = values.subject
	token.Scope = values.scope
	token.AccessTokenHash = accessHash
	token.RefreshTokenHash = refreshHash
	token.PreviousRefreshTokenHash = previousRefreshHash
	token.AccessTokenExpiresAt = values.accessExpiresAt
	token.RefreshTokenExpiresAt = &values.refreshExpiresAt
	token.UpdatedAt = time.Now()
}

func revokeTokenFamily(db *gorm.DB, clientID string, userID int, now time.Time) error {
	return db.Model(&OIDCToken{}).
		Where("client_id = ? AND user_id = ? AND revoked_at IS NULL", clientID, userID).
		Update("revoked_at", now).Error
}

func RotateRefreshToken(refreshToken string, input *CreateOIDCTokenInput) (*OIDCToken, string, string, error) {
	cleanRefresh := strings.TrimSpace(refreshToken)
	if cleanRefresh == "" {
		return nil, "", "", errors.New("refresh token is required")
	}
	current, err := GetOIDCTokenByRefreshToken(cleanRefresh)
	if err != nil {
		return nil, "", "", err
	}
	values, err := resolveRefreshRotation(current, input)
	if err != nil {
		return nil, "", "", err
	}
	newAccessToken, err := generateOIDCAccessToken()
	if err != nil {
		return nil, "", "", err
	}
	newRefreshToken, err := generateOIDCRefreshToken()
	if err != nil {
		return nil, "", "", err
	}
	currentRefreshHash := hashOIDCValue(cleanRefresh)
	newAccessHash := hashOIDCValue(newAccessToken)
	newRefreshHash := hashOIDCValue(newRefreshToken)
	var updated OIDCToken
	err = modelDB().Transaction(func(tx *gorm.DB) error {
		var latest OIDCToken
		if err := tx.Where("id = ? AND revoked_at IS NULL", current.Id).First(&latest).Error; err != nil {
			return err
		}
		if latest.RefreshTokenHash != currentRefreshHash {
			if err := revokeTokenFamily(tx, latest.ClientID, latest.UserID, time.Now()); err != nil {
				return err
			}
			return ErrRefreshTokenReuse
		}
		if latest.RefreshTokenExpiresAt != nil && time.Now().After(*latest.RefreshTokenExpiresAt) {
			return errors.New("refresh token expired")
		}
		updates := map[string]any{
			"client_id":                   values.clientID,
			"user_id":                     values.userID,
			"subject":                     values.subject,
			"scope":                       values.scope,
			"access_token_hash":           newAccessHash,
			"refresh_token_hash":          newRefreshHash,
			"previous_refresh_token_hash": currentRefreshHash,
			"access_token_expires_at":     values.accessExpiresAt,
			"refresh_token_expires_at":    values.refreshExpiresAt,
		}
		result := tx.Model(&OIDCToken{}).
			Where("id = ? AND refresh_token_hash = ? AND revoked_at IS NULL", latest.Id, currentRefreshHash).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("refresh token rotation conflict")
		}
		applyRefreshRotation(&latest, values, newAccessHash, newRefreshHash, currentRefreshHash)
		updated = latest
		return nil
	})
	if err != nil {
		return nil, "", "", err
	}
	return &updated, newAccessToken, newRefreshToken, nil
}

func RevokeOIDCTokenByAccessToken(accessToken string) error {
	clean := strings.TrimSpace(accessToken)
	if clean == "" {
		return errors.New("access token is required")
	}
	return modelDB().Model(&OIDCToken{}).
		Where("access_token_hash = ? AND revoked_at IS NULL", hashOIDCValue(clean)).
		Update("revoked_at", time.Now()).Error
}

func RevokeOIDCTokenByRefreshToken(refreshToken string) error {
	clean := strings.TrimSpace(refreshToken)
	if clean == "" {
		return errors.New("refresh token is required")
	}
	return modelDB().Model(&OIDCToken{}).
		Where("refresh_token_hash = ? AND revoked_at IS NULL", hashOIDCValue(clean)).
		Update("revoked_at", time.Now()).Error
}

// RevokeOIDCToken revokes OAuth tokens by token value and optional token type
// hint. Unknown or empty hints fall back to both access and refresh hashes.
func RevokeOIDCToken(tokenValue string, tokenTypeHint string) error {
	cleanToken := strings.TrimSpace(tokenValue)
	if cleanToken == "" {
		return errors.New("token is required")
	}
	now := time.Now()
	tokenHash := hashOIDCValue(cleanToken)
	switch strings.ToLower(strings.TrimSpace(tokenTypeHint)) {
	case oidcTokenTypeHintAccessToken:
		return modelDB().Model(&OIDCToken{}).
			Where("access_token_hash = ? AND revoked_at IS NULL", tokenHash).
			Update("revoked_at", now).Error
	case oidcTokenTypeHintRefreshToken:
		return modelDB().Model(&OIDCToken{}).
			Where("refresh_token_hash = ? AND revoked_at IS NULL", tokenHash).
			Update("revoked_at", now).Error
	default:
		return modelDB().Model(&OIDCToken{}).
			Where("revoked_at IS NULL AND (access_token_hash = ? OR refresh_token_hash = ?)", tokenHash, tokenHash).
			Update("revoked_at", now).Error
	}
}

// CleanupExpiredOIDCProviderData deletes expired/consumed authorization codes
// and expired/revoked tokens.
func CleanupExpiredOIDCProviderData(now time.Time) (*OIDCCleanupResult, error) {
	if model.DB == nil {
		return nil, errors.New("oidcidp cleanup: database is not initialized")
	}
	if now.IsZero() {
		now = time.Now()
	}
	result := &OIDCCleanupResult{}
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		codesDelete := tx.Where("expires_at < ? OR consumed_at IS NOT NULL", now).Delete(&OIDCAuthorizationCode{})
		if codesDelete.Error != nil {
			return codesDelete.Error
		}
		result.DeletedAuthorizationCodes = codesDelete.RowsAffected
		tokensDelete := tx.Where("revoked_at IS NOT NULL OR access_token_expires_at < ? OR (refresh_token_expires_at IS NOT NULL AND refresh_token_expires_at < ?)", now, now).Delete(&OIDCToken{})
		if tokensDelete.Error != nil {
			return tokensDelete.Error
		}
		result.DeletedTokens = tokensDelete.RowsAffected
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func resolveAuthorizationCodeExpiry(expiresAt *time.Time) (time.Time, error) {
	now := time.Now()
	if expiresAt == nil {
		return now.Add(GetSetting().authorizationCodeTTL()), nil
	}
	if !expiresAt.After(now) {
		return time.Time{}, errors.New("authorization code expiry must be in the future")
	}
	return *expiresAt, nil
}

func resolveAccessTokenExpiry(expiresAt *time.Time) (time.Time, error) {
	now := time.Now()
	if expiresAt == nil {
		return now.Add(GetSetting().accessTokenTTL()), nil
	}
	if !expiresAt.After(now) {
		return time.Time{}, errors.New("access token expiry must be in the future")
	}
	return *expiresAt, nil
}

func resolveRefreshTokenExpiry(expiresAt *time.Time) (time.Time, error) {
	now := time.Now()
	if expiresAt == nil {
		return now.Add(GetSetting().refreshTokenTTL()), nil
	}
	if !expiresAt.After(now) {
		return time.Time{}, errors.New("refresh token expiry must be in the future")
	}
	return *expiresAt, nil
}

func generateOIDCAuthorizationCode() (string, error) {
	code, err := common.GenerateRandomCharsKey(oidcDefaultAuthorizationCodeLen)
	if err != nil {
		return "", err
	}
	return oidcAuthorizationCodePrefix + code, nil
}

func generateOIDCAccessToken() (string, error) {
	token, err := common.GenerateRandomCharsKey(oidcDefaultAccessTokenLen)
	if err != nil {
		return "", err
	}
	return oidcAccessTokenPrefix + token, nil
}

func generateOIDCRefreshToken() (string, error) {
	token, err := common.GenerateRandomCharsKey(oidcDefaultRefreshTokenLen)
	if err != nil {
		return "", err
	}
	return oidcRefreshTokenPrefix + token, nil
}

func oidcLookupTokenKinds(tokenTypeHint string) []string {
	switch strings.ToLower(strings.TrimSpace(tokenTypeHint)) {
	case oidcTokenTypeHintRefreshToken:
		return []string{"refresh", "access"}
	default:
		return []string{"access", "refresh"}
	}
}

func resolveOIDCTokenByHint(tokenTypeHint string, lookupAccess func() (*OIDCToken, error), lookupRefresh func() (*OIDCToken, error)) (*OIDCToken, string) {
	for _, tokenKind := range oidcLookupTokenKinds(tokenTypeHint) {
		switch tokenKind {
		case "access":
			if lookupAccess == nil {
				continue
			}
			if accessToken, err := lookupAccess(); err == nil {
				return accessToken, "Bearer"
			}
		case "refresh":
			if lookupRefresh == nil {
				continue
			}
			if refreshToken, err := lookupRefresh(); err == nil {
				return refreshToken, "refresh_token"
			}
		}
	}
	return nil, "Bearer"
}

func lookupOIDCTokenByHintFallback(token string, tokenTypeHint string) (*OIDCToken, string) {
	return resolveOIDCTokenByHint(
		tokenTypeHint,
		func() (*OIDCToken, error) { return GetOIDCTokenByAccessToken(token) },
		func() (*OIDCToken, error) { return GetOIDCTokenByRefreshToken(token) },
	)
}

func parseAllowedScopeSource(source string) []string {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return []string{}
	}
	if strings.HasPrefix(trimmed, "[") {
		if parsed, err := ParseOIDCStringArray(trimmed); err == nil {
			return parsed
		}
	}
	return SplitOIDCScopeString(trimmed)
}

func normalizeRequestedScope(requestedScope string, allowedScopeSource string) (string, error) {
	allowedScopes := parseAllowedScopeSource(allowedScopeSource)
	if len(allowedScopes) == 0 {
		allowedScopes = SplitOIDCScopeString(oidcDefaultScope)
	}
	allowedSet := make(map[string]struct{}, len(allowedScopes))
	for _, scope := range allowedScopes {
		allowedSet[scope] = struct{}{}
	}
	scopeToUse := strings.TrimSpace(requestedScope)
	if scopeToUse == "" {
		scopeToUse = strings.Join(allowedScopes, " ")
	}
	requestedScopes := SplitOIDCScopeString(scopeToUse)
	if len(requestedScopes) == 0 {
		return "", errors.New("scope is required")
	}
	if !slices.Contains(requestedScopes, "openid") {
		return "", errors.New("scope must include openid")
	}
	normalized := make([]string, 0, len(requestedScopes))
	seen := make(map[string]struct{}, len(requestedScopes))
	for _, scope := range requestedScopes {
		if _, ok := allowedSet[scope]; !ok {
			return "", fmt.Errorf("scope %s is not allowed", scope)
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		normalized = append(normalized, scope)
	}
	return strings.Join(normalized, " "), nil
}

func resolveRefreshTokenScope(requestedScope string, clientAllowedScopeSource string, originalTokenScope string) (string, error) {
	clientAllowedScopes := parseAllowedScopeSource(clientAllowedScopeSource)
	if len(clientAllowedScopes) == 0 {
		clientAllowedScopes = SplitOIDCScopeString(oidcDefaultScope)
	}
	originalScopes := SplitOIDCScopeString(originalTokenScope)
	if len(originalScopes) == 0 {
		return "", errors.New("original refresh_token scope is empty")
	}
	clientAllowedSet := make(map[string]struct{}, len(clientAllowedScopes))
	for _, scope := range clientAllowedScopes {
		clientAllowedSet[scope] = struct{}{}
	}
	intersected := make([]string, 0, len(originalScopes))
	for _, scope := range originalScopes {
		if _, ok := clientAllowedSet[scope]; ok {
			intersected = append(intersected, scope)
		}
	}
	if len(intersected) == 0 {
		return "", errors.New("no scope can be granted for this refresh_token")
	}
	allowedSource := strings.Join(intersected, " ")
	if strings.TrimSpace(requestedScope) == "" {
		return normalizeRequestedScope(allowedSource, allowedSource)
	}
	return normalizeRequestedScope(requestedScope, allowedSource)
}

func verifyPKCE(codeChallenge string, codeChallengeMethod string, codeVerifier string) bool {
	method := strings.ToUpper(strings.TrimSpace(codeChallengeMethod))
	switch method {
	case "S256":
		digest := sha256.Sum256([]byte(codeVerifier))
		computed := base64.RawURLEncoding.EncodeToString(digest[:])
		return subtle.ConstantTimeCompare([]byte(computed), []byte(codeChallenge)) == 1
	case "", "PLAIN":
		return subtle.ConstantTimeCompare([]byte(codeVerifier), []byte(codeChallenge)) == 1
	default:
		return false
	}
}

func extractBearerToken(header string) string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return ""
	}
	parts := strings.SplitN(trimmed, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}
