package oidcidp

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func GetOIDCDiscoveryConfiguration(c *gin.Context) {
	if err := EnsureDefaultOIDCSigningKey(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":             "server_error",
			"error_description": "failed to initialize signing keys",
		})
		return
	}
	issuer := getOIDCIssuer(c)
	config := gin.H{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/oauth/authorize",
		"token_endpoint":                        issuer + "/oauth/token",
		"userinfo_endpoint":                     issuer + "/oauth/userinfo",
		"end_session_endpoint":                  issuer + "/oauth/logout",
		"revocation_endpoint":                   issuer + "/oauth/revoke",
		"introspection_endpoint":                issuer + "/oauth/introspect",
		"jwks_uri":                              issuer + "/.well-known/jwks.json",
		"scopes_supported":                      []string{"openid", "profile", "email", "offline_access"},
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post", "none"},
		"code_challenge_methods_supported":      []string{"S256", "plain"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	}
	c.JSON(http.StatusOK, config)
}

func HandleGetOIDCJWKS(c *gin.Context) {
	jwks, err := GetOIDCJWKS()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":             "server_error",
			"error_description": "failed to load jwks",
		})
		return
	}
	c.JSON(http.StatusOK, jwks)
}

type authorizeRequest struct {
	clientID            string
	redirectURI         string
	scope               string
	state               string
	nonce               string
	codeChallenge       string
	codeChallengeMethod string
}

func OIDCAuthorize(c *gin.Context) {
	req, ok := parseAuthorizeRequest(c)
	if !ok {
		return
	}
	userID := c.GetInt("id")
	if userID <= 0 {
		if isBrowserAuthorizeRequest(c) {
			target := (&url.URL{Path: c.Request.URL.Path, RawQuery: c.Request.URL.RawQuery}).RequestURI()
			location := "/sign-in?" + url.Values{"redirect": {target}}.Encode()
			c.Header("Cache-Control", "no-store")
			c.Header("Pragma", "no-cache")
			logOIDCAudit(c, "authorize", req.clientID, 0, "unauthorized", "redirected to sign-in")
			c.Redirect(http.StatusFound, location)
			return
		}
		logOIDCAudit(c, "authorize", req.clientID, 0, "unauthorized", "not logged in")
		writeOAuthError(c, http.StatusUnauthorized, "access_denied", "user is not authenticated")
		return
	}
	user, err := model.GetUserById(userID, false)
	if err != nil || user == nil {
		oauthAuthorizeError(c, req.redirectURI, req.state, "server_error", "user lookup failed")
		logOIDCAudit(c, "authorize", req.clientID, userID, "failed", "user lookup failed")
		return
	}
	if user.Status != common.UserStatusEnabled {
		oauthAuthorizeError(c, req.redirectURI, req.state, "access_denied", "user is disabled")
		logOIDCAudit(c, "authorize", req.clientID, userID, "denied", "disabled user")
		return
	}
	code, err := CreateAuthorizationCode(&CreateAuthorizationCodeInput{
		ClientID:            req.clientID,
		UserID:              userID,
		RedirectURI:         req.redirectURI,
		Scope:               req.scope,
		CodeChallenge:       req.codeChallenge,
		CodeChallengeMethod: req.codeChallengeMethod,
		Nonce:               req.nonce,
	})
	if err != nil {
		oauthAuthorizeError(c, req.redirectURI, req.state, "server_error", "failed to generate authorization code")
		logOIDCAudit(c, "authorize", req.clientID, userID, "failed", err.Error())
		return
	}
	callback, err := url.Parse(req.redirectURI)
	if err != nil {
		oauthAuthorizeError(c, "", req.state, "server_error", "invalid redirect uri")
		return
	}
	query := callback.Query()
	query.Set("code", code)
	query.Set("state", req.state)
	callback.RawQuery = query.Encode()
	logOIDCAudit(c, "authorize", req.clientID, userID, "success", "issued authorization code")
	c.Redirect(http.StatusFound, callback.String())
}

func isBrowserAuthorizeRequest(c *gin.Context) bool {
	if c.Request == nil || c.Request.Method != http.MethodGet {
		return false
	}
	return strings.Contains(strings.ToLower(c.GetHeader("Accept")), "text/html")
}

func parseAuthorizeRequest(c *gin.Context) (*authorizeRequest, bool) {
	responseType := strings.TrimSpace(c.Query("response_type"))
	clientID := strings.TrimSpace(c.Query("client_id"))
	redirectURI := strings.TrimSpace(c.Query("redirect_uri"))
	scope := strings.TrimSpace(c.Query("scope"))
	state := strings.TrimSpace(c.Query("state"))
	nonce := strings.TrimSpace(c.Query("nonce"))
	codeChallenge := strings.TrimSpace(c.Query("code_challenge"))
	codeChallengeMethod := strings.ToUpper(strings.TrimSpace(c.Query("code_challenge_method")))
	if codeChallengeMethod == "" {
		codeChallengeMethod = "PLAIN"
	}
	if responseType != "code" {
		oauthAuthorizeError(c, "", state, "unsupported_response_type", "response_type must be code")
		return nil, false
	}
	if clientID == "" || redirectURI == "" {
		oauthAuthorizeError(c, "", state, "invalid_request", "client_id and redirect_uri are required")
		return nil, false
	}
	if state == "" {
		oauthAuthorizeError(c, "", "", "invalid_request", "state is required")
		return nil, false
	}
	client, err := GetOIDCClientByClientID(clientID)
	if err != nil {
		oauthAuthorizeError(c, "", state, "unauthorized_client", "unknown client")
		return nil, false
	}
	if err := ValidateOIDCClientRedirectURI(client, redirectURI); err != nil {
		oauthAuthorizeError(c, "", state, "invalid_request", "redirect_uri mismatch")
		return nil, false
	}
	if !client.Enabled {
		oauthAuthorizeError(c, redirectURI, state, "unauthorized_client", "client is disabled")
		return nil, false
	}
	normalizedScope, err := normalizeRequestedScope(scope, client.Scopes)
	if err != nil {
		oauthAuthorizeError(c, redirectURI, state, "invalid_scope", err.Error())
		return nil, false
	}
	if err := validateAuthorizePKCE(client, codeChallenge, codeChallengeMethod); err != nil {
		oauthAuthorizeError(c, redirectURI, state, "invalid_request", err.Error())
		return nil, false
	}
	return &authorizeRequest{
		clientID:            clientID,
		redirectURI:         redirectURI,
		scope:               normalizedScope,
		state:               state,
		nonce:               nonce,
		codeChallenge:       codeChallenge,
		codeChallengeMethod: codeChallengeMethod,
	}, true
}

func validateAuthorizePKCE(client *OIDCClient, codeChallenge, method string) error {
	if strings.EqualFold(strings.TrimSpace(client.ClientType), oidcClientTypePublic) {
		if codeChallenge == "" {
			return errors.New("public client must use PKCE")
		}
		if method != "S256" {
			return errors.New("public client only supports S256 code_challenge_method")
		}
		return nil
	}
	if codeChallenge != "" && method != "S256" && method != "PLAIN" {
		return errors.New("unsupported code_challenge_method")
	}
	return nil
}

func HandleOIDCToken(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "failed to parse form")
		return
	}
	grantType := strings.TrimSpace(c.PostForm("grant_type"))
	if grantType == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "grant_type is required")
		return
	}
	clientID, clientSecret, authMethod, err := parseOAuthClientCredentials(c)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		logOIDCAudit(c, "token", "", 0, "failed", "client credential parse failed")
		return
	}
	client, err := authenticateTokenClient(clientID, clientSecret, authMethod)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		logOIDCAudit(c, "token", clientID, 0, "failed", fmt.Sprintf("client auth failed (auth_method=%s): %s", authMethod, err.Error()))
		return
	}
	switch grantType {
	case "authorization_code":
		oidcTokenByAuthorizationCode(c, client)
	case "refresh_token":
		oidcTokenByRefreshToken(c, client)
	default:
		writeOAuthError(c, http.StatusBadRequest, "unsupported_grant_type", "grant_type not supported")
	}
}

func authenticateTokenClient(clientID, clientSecret, authMethod string) (*OIDCClient, error) {
	client, err := GetOIDCClientByClientID(clientID)
	if err != nil {
		return nil, errors.New("unknown client")
	}
	if !client.Enabled {
		return nil, errors.New("client is disabled")
	}
	if strings.EqualFold(strings.TrimSpace(client.ClientType), oidcClientTypePublic) {
		if authMethod != "none" && clientSecret != "" {
			return nil, errors.New("public client must not use client_secret")
		}
		return client, nil
	}
	if clientSecret == "" {
		return nil, errors.New("client authentication required")
	}
	if _, err := ValidateOIDCClientSecret(clientID, clientSecret); err != nil {
		return nil, errors.New("invalid client credentials")
	}
	return client, nil
}

func oidcTokenByAuthorizationCode(c *gin.Context, client *OIDCClient) {
	code := strings.TrimSpace(c.PostForm("code"))
	redirectURI := strings.TrimSpace(c.PostForm("redirect_uri"))
	codeVerifier := strings.TrimSpace(c.PostForm("code_verifier"))
	if code == "" || redirectURI == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "code and redirect_uri are required")
		return
	}
	authorizationCode, err := ConsumeAuthorizationCode(code, client.ClientID, redirectURI)
	if err != nil {
		writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid authorization code")
		logOIDCAudit(c, "token", client.ClientID, 0, "failed", fmt.Sprintf("invalid authorization code: %s", err.Error()))
		return
	}
	if authorizationCode.CodeChallenge != "" {
		if codeVerifier == "" {
			writeOAuthError(c, http.StatusBadRequest, "invalid_request", "code_verifier is required")
			return
		}
		if !verifyPKCE(authorizationCode.CodeChallenge, authorizationCode.CodeChallengeMethod, codeVerifier) {
			writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "pkce verification failed")
			return
		}
	} else if strings.EqualFold(strings.TrimSpace(client.ClientType), oidcClientTypePublic) {
		writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "public client requires PKCE")
		return
	}
	oauthToken, accessToken, refreshToken, err := CreateOIDCToken(&CreateOIDCTokenInput{
		ClientID: client.ClientID,
		UserID:   authorizationCode.UserID,
		Scope:    authorizationCode.Scope,
		Subject:  strconv.Itoa(authorizationCode.UserID),
	})
	if err != nil {
		writeOAuthError(c, http.StatusInternalServerError, "server_error", "failed to issue token")
		logOIDCAudit(c, "token", client.ClientID, authorizationCode.UserID, "failed", err.Error())
		return
	}
	if !writeOIDCTokenResponse(c, client.ClientID, authorizationCode.UserID, authorizationCode.Scope, authorizationCode.Nonce, oauthToken, accessToken, refreshToken) {
		return
	}
	logOIDCAudit(c, "token", client.ClientID, authorizationCode.UserID, "success", "issued access token")
}

func oidcTokenByRefreshToken(c *gin.Context, client *OIDCClient) {
	refreshToken := strings.TrimSpace(c.PostForm("refresh_token"))
	if refreshToken == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}
	existingToken, err := GetOIDCTokenByRefreshToken(refreshToken)
	if err != nil {
		if errors.Is(err, ErrRefreshTokenReuse) {
			writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "refresh token reuse detected")
			logOIDCAudit(c, "refresh_token", client.ClientID, 0, "failed", "refresh token reuse detected")
			return
		}
		writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid refresh_token")
		logOIDCAudit(c, "refresh_token", client.ClientID, 0, "failed", "invalid refresh_token")
		return
	}
	if existingToken.ClientID != client.ClientID {
		writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "refresh_token does not belong to client")
		return
	}
	scope, resolveErr := resolveRefreshTokenScope(strings.TrimSpace(c.PostForm("scope")), client.Scopes, existingToken.Scope)
	if resolveErr != nil {
		writeOAuthError(c, http.StatusBadRequest, "invalid_scope", resolveErr.Error())
		return
	}
	oauthToken, accessToken, rotatedRefreshToken, err := RotateRefreshToken(refreshToken, &CreateOIDCTokenInput{
		ClientID: existingToken.ClientID,
		UserID:   existingToken.UserID,
		Scope:    scope,
		Subject:  strconv.Itoa(existingToken.UserID),
	})
	if err != nil {
		if isRefreshRotationGrantError(err) {
			writeOAuthError(c, http.StatusBadRequest, "invalid_grant", "invalid refresh_token")
			logOIDCAudit(c, "refresh_token", client.ClientID, existingToken.UserID, "failed", err.Error())
			return
		}
		writeOAuthError(c, http.StatusInternalServerError, "server_error", "failed to rotate refresh_token")
		logOIDCAudit(c, "refresh_token", client.ClientID, existingToken.UserID, "failed", err.Error())
		return
	}
	if !writeOIDCTokenResponse(c, client.ClientID, existingToken.UserID, scope, "", oauthToken, accessToken, rotatedRefreshToken) {
		return
	}
	logOIDCAudit(c, "refresh_token", client.ClientID, existingToken.UserID, "success", "rotated refresh token")
}

func isRefreshRotationGrantError(err error) bool {
	if errors.Is(err, ErrRefreshTokenReuse) {
		return true
	}
	message := err.Error()
	return strings.Contains(message, "expired") || strings.Contains(message, "rotated") || strings.Contains(message, "conflict")
}

func writeOIDCTokenResponse(c *gin.Context, clientID string, userID int, scope, nonce string, token *OIDCToken, accessToken, refreshToken string) bool {
	user, err := model.GetUserById(userID, false)
	if err != nil {
		writeOAuthError(c, http.StatusInternalServerError, "server_error", "failed to load user")
		return false
	}
	idToken, err := signOIDCIDToken(c, clientID, user, nonce)
	if err != nil {
		writeOAuthError(c, http.StatusInternalServerError, "server_error", "failed to sign id_token")
		return false
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, gin.H{
		"access_token":  accessToken,
		"token_type":    "Bearer",
		"expires_in":    int(time.Until(token.AccessTokenExpiresAt).Seconds()),
		"refresh_token": refreshToken,
		"id_token":      idToken,
		"scope":         scope,
	})
	return true
}

func OIDCUserInfo(c *gin.Context) {
	token := extractBearerToken(c.GetHeader("Authorization"))
	if token == "" {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_token", "missing bearer token")
		return
	}
	oauthToken, err := GetOIDCTokenByAccessToken(token)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_token", "invalid or expired access_token")
		return
	}
	if !slices.Contains(SplitOIDCScopeString(oauthToken.Scope), "openid") {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_token", "access_token missing openid scope")
		return
	}
	user, err := model.GetUserById(oauthToken.UserID, false)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_token", "user not found")
		return
	}
	if user.Status != common.UserStatusEnabled {
		writeOAuthError(c, http.StatusForbidden, "invalid_token", "user is disabled")
		return
	}
	c.JSON(http.StatusOK, buildOIDCUserInfo(user))
}

func OIDCRevokeToken(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "failed to parse form")
		return
	}
	authClientID, clientSecret, _, err := parseOAuthClientCredentials(c)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	clientID := strings.TrimSpace(authClientID)
	if clientID == "" {
		clientID = strings.TrimSpace(c.PostForm("client_id"))
	}
	if clientID == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "client_id is required")
		return
	}
	client, err := authenticateRevokeClient(clientID, clientSecret)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	token := strings.TrimSpace(c.PostForm("token"))
	if token == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "token is required")
		return
	}
	tokenTypeHint := strings.ToLower(strings.TrimSpace(c.PostForm("token_type_hint")))
	tokenRecord, resolvedTokenType := lookupOIDCTokenByHintFallback(token, tokenTypeHint)
	if tokenRecord == nil || tokenRecord.ClientID != client.ClientID {
		c.Status(http.StatusOK)
		return
	}
	switch resolvedTokenType {
	case "refresh_token":
		_ = RevokeOIDCTokenByRefreshToken(token)
	default:
		_ = RevokeOIDCTokenByAccessToken(token)
	}
	logOIDCAudit(c, "revoke", client.ClientID, tokenRecord.UserID, "success", "revoked "+resolvedTokenType)
	c.Status(http.StatusOK)
}

func authenticateRevokeClient(clientID, clientSecret string) (*OIDCClient, error) {
	client, err := GetOIDCClientByClientID(clientID)
	if err != nil {
		return nil, errors.New("unknown client")
	}
	if !client.Enabled {
		return nil, errors.New("client is disabled")
	}
	if strings.EqualFold(strings.TrimSpace(client.ClientType), oidcClientTypePublic) {
		return client, nil
	}
	if clientSecret == "" {
		return nil, errors.New("client authentication required")
	}
	if _, err := ValidateOIDCClientSecret(clientID, clientSecret); err != nil {
		return nil, errors.New("invalid client credentials")
	}
	return client, nil
}

func OIDCIntrospect(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "failed to parse form")
		return
	}
	token := strings.TrimSpace(c.PostForm("token"))
	if token == "" {
		writeOAuthError(c, http.StatusBadRequest, "invalid_request", "token is required")
		return
	}
	tokenTypeHint := strings.ToLower(strings.TrimSpace(c.PostForm("token_type_hint")))
	clientID, clientSecret, authMethod, err := parseOAuthClientCredentials(c)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	client, err := authenticateTokenClient(clientID, clientSecret, authMethod)
	if err != nil {
		writeOAuthError(c, http.StatusUnauthorized, "invalid_client", err.Error())
		return
	}
	oauthToken, resolvedTokenType := lookupOIDCTokenByHintFallback(token, tokenTypeHint)
	if oauthToken == nil || oauthToken.ClientID != client.ClientID {
		c.JSON(http.StatusOK, gin.H{"active": false})
		return
	}
	exp := oauthToken.AccessTokenExpiresAt.Unix()
	if resolvedTokenType == "refresh_token" && oauthToken.RefreshTokenExpiresAt != nil {
		exp = oauthToken.RefreshTokenExpiresAt.Unix()
	}
	c.JSON(http.StatusOK, gin.H{
		"active":     true,
		"client_id":  oauthToken.ClientID,
		"sub":        oauthToken.Subject,
		"scope":      oauthToken.Scope,
		"exp":        exp,
		"iat":        oauthToken.CreatedAt.Unix(),
		"token_type": resolvedTokenType,
	})
}

func parseOAuthClientCredentials(c *gin.Context) (clientID, clientSecret, method string, err error) {
	authHeader := strings.TrimSpace(c.GetHeader("Authorization"))
	if authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Basic") {
			return "", "", "", errors.New("unsupported authorization header")
		}
		decoded, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(parts[1]))
		if decodeErr != nil {
			return "", "", "", errors.New("malformed basic auth")
		}
		credentialParts := strings.SplitN(string(decoded), ":", 2)
		if len(credentialParts) != 2 {
			return "", "", "", errors.New("malformed basic auth")
		}
		return strings.TrimSpace(credentialParts[0]), credentialParts[1], "client_secret_basic", nil
	}
	clientID = strings.TrimSpace(c.PostForm("client_id"))
	clientSecret = c.PostForm("client_secret")
	if clientID == "" {
		return "", "", "", errors.New("client_id is required")
	}
	if clientSecret != "" {
		return clientID, clientSecret, "client_secret_post", nil
	}
	return clientID, "", "none", nil
}

func getOIDCIssuer(c *gin.Context) string {
	if configuredIssuer := normalizeIssuer(GetSetting().Issuer); configuredIssuer != "" {
		return configuredIssuer
	}
	scheme := c.Request.Header.Get("X-Forwarded-Proto")
	if scheme != "" {
		schemeParts := strings.Split(scheme, ",")
		scheme = strings.TrimSpace(schemeParts[0])
	}
	if scheme == "" {
		scheme = "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
	}
	host := strings.TrimSpace(c.Request.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = c.Request.Host
	}
	if host == "" {
		host = "localhost"
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

func buildOIDCUserInfo(user *model.User) gin.H {
	picture := ""
	remainQuota := max(user.Quota, 0)
	return gin.H{
		"sub":                strconv.Itoa(user.Id),
		"preferred_username": user.Username,
		"name":               user.DisplayName,
		"email":              user.Email,
		"picture":            picture,
		"id":                 strconv.Itoa(user.Id),
		"username":           user.Username,
		"avatar":             picture,
		"quota":              user.Quota,
		"used_quota":         user.UsedQuota,
		"remain_quota":       remainQuota,
		"balance":            remainQuota,
	}
}

func writeOAuthError(c *gin.Context, statusCode int, errCode string, errDesc string) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.JSON(statusCode, gin.H{
		"error":             errCode,
		"error_description": errDesc,
	})
}

func oauthAuthorizeError(c *gin.Context, redirectURI string, state string, errCode string, errDesc string) {
	if redirectURI != "" {
		if parsedURI, err := url.Parse(redirectURI); err == nil {
			query := parsedURI.Query()
			query.Set("error", errCode)
			query.Set("error_description", errDesc)
			if state != "" {
				query.Set("state", state)
			}
			parsedURI.RawQuery = query.Encode()
			c.Redirect(http.StatusFound, parsedURI.String())
			return
		}
	}
	writeOAuthError(c, http.StatusBadRequest, errCode, errDesc)
}

func normalizeScopeArray(scopes []string) []string {
	if len(scopes) == 0 {
		return SplitOIDCScopeString(oidcDefaultScope)
	}
	result := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, scope := range scopes {
		normalized := strings.TrimSpace(scope)
		if normalized == "" {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return SplitOIDCScopeString(oidcDefaultScope)
	}
	if !slices.Contains(result, "openid") {
		result = append([]string{"openid"}, result...)
	}
	return result
}

func normalizeURIArray(input []string) []string {
	result := make([]string, 0, len(input))
	seen := make(map[string]struct{}, len(input))
	for _, rawURI := range input {
		normalized := strings.TrimSpace(rawURI)
		if normalized == "" {
			continue
		}
		if _, err := url.Parse(normalized); err != nil {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	return result
}

func parseJSONArrString(raw string) []string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return []string{}
	}
	array := make([]string, 0)
	if err := common.UnmarshalJsonStr(value, &array); err != nil {
		return []string{}
	}
	return array
}

func logOIDCAudit(c *gin.Context, action string, clientID string, userID int, result string, detail string) {
	common.SysLog(common.LogText("[OIDC_AUDIT] action=%s client_id=%s user_id=%d ip=%s ua=%q result=%s detail=%q", action, clientID, userID, c.ClientIP(), c.Request.UserAgent(), result, detail))
}
