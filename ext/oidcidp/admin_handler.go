package oidcidp

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type oidcClientResponse struct {
	ClientID     string   `json:"client_id"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Scopes       []string `json:"scopes"`
	ClientType   string   `json:"client_type"`
	Enabled      bool     `json:"enabled"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}

type oidcClientCreateRequest struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Scopes       []string `json:"scopes"`
	ClientType   string   `json:"client_type"`
	Enabled      *bool    `json:"enabled"`
}

type oidcClientUpdateRequest struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	Scopes       []string `json:"scopes"`
	ClientType   string   `json:"client_type"`
	Enabled      *bool    `json:"enabled"`
}

type oidcSigningKeyResponse struct {
	Kid       string `json:"kid"`
	Alg       string `json:"alg"`
	PublicJWK string `json:"public_jwk"`
	Active    bool   `json:"active"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func AdminListOIDCClients(c *gin.Context) {
	clients, err := ListOIDCClients()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	response := make([]*oidcClientResponse, 0, len(clients))
	for _, client := range clients {
		response = append(response, toOIDCClientResponse(client))
	}
	common.ApiSuccess(c, response)
}

func AdminCreateOIDCClient(c *gin.Context) {
	request := &oidcClientCreateRequest{}
	if err := common.DecodeJson(c.Request.Body, request); err != nil {
		common.ApiErrorMsg(c, "invalid request body")
		return
	}
	if strings.TrimSpace(request.Name) == "" {
		common.ApiErrorMsg(c, "name is required")
		return
	}
	if len(request.RedirectURIs) == 0 {
		common.ApiErrorMsg(c, "redirect_uris is required")
		return
	}
	clientType, err := ValidateOIDCClientType(request.ClientType)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	createInput := &CreateOIDCClientInput{
		Name:         strings.TrimSpace(request.Name),
		RedirectURIs: request.RedirectURIs,
		Scopes:       normalizeScopeArray(request.Scopes),
		ClientType:   clientType,
		Enabled:      request.Enabled,
	}
	if createInput.Enabled == nil {
		defaultEnabled := true
		createInput.Enabled = &defaultEnabled
	}
	client, clientSecret, err := CreateOIDCClient(createInput)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_create_client", client.ClientID, c.GetInt("oidc_admin_user_id"), "success", "created oidc client")
	common.ApiSuccess(c, gin.H{
		"client":        toOIDCClientResponse(client),
		"client_secret": clientSecret,
	})
}

func AdminUpdateOIDCClient(c *gin.Context) {
	clientID := strings.TrimSpace(c.Param("client_id"))
	if clientID == "" {
		common.ApiErrorMsg(c, "client_id is required")
		return
	}
	client, err := GetOIDCClientByClientID(clientID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "client not found")
			return
		}
		common.ApiError(c, err)
		return
	}
	request := &oidcClientUpdateRequest{}
	if err = common.DecodeJson(c.Request.Body, request); err != nil {
		common.ApiErrorMsg(c, "invalid request body")
		return
	}
	if name := strings.TrimSpace(request.Name); name != "" {
		client.Name = name
	}
	if len(request.RedirectURIs) > 0 {
		urisBytes, marshalErr := common.Marshal(normalizeURIArray(request.RedirectURIs))
		if marshalErr != nil {
			common.ApiError(c, marshalErr)
			return
		}
		client.RedirectURIs = string(urisBytes)
	}
	if len(request.Scopes) > 0 {
		scopesBytes, marshalErr := common.Marshal(normalizeScopeArray(request.Scopes))
		if marshalErr != nil {
			common.ApiError(c, marshalErr)
			return
		}
		client.Scopes = string(scopesBytes)
	}
	if strings.TrimSpace(request.ClientType) != "" {
		clientType, typeErr := ValidateOIDCClientType(request.ClientType)
		if typeErr != nil {
			common.ApiError(c, typeErr)
			return
		}
		client.ClientType = clientType
	}
	if request.Enabled != nil {
		client.Enabled = *request.Enabled
	}
	if err = UpdateOIDCClient(client); err != nil {
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_update_client", client.ClientID, c.GetInt("oidc_admin_user_id"), "success", "updated oidc client")
	common.ApiSuccess(c, toOIDCClientResponse(client))
}

func AdminDisableOIDCClient(c *gin.Context) {
	setOIDCClientEnabledFromAdmin(c, false)
}

func AdminEnableOIDCClient(c *gin.Context) {
	setOIDCClientEnabledFromAdmin(c, true)
}

func setOIDCClientEnabledFromAdmin(c *gin.Context, enabled bool) {
	clientID := strings.TrimSpace(c.Param("client_id"))
	if clientID == "" {
		common.ApiErrorMsg(c, "client_id is required")
		return
	}
	if err := SetOIDCClientEnabled(clientID, enabled); err != nil {
		common.ApiError(c, err)
		return
	}
	action := "admin_disable_client"
	if enabled {
		action = "admin_enable_client"
	}
	logOIDCAudit(c, action, clientID, c.GetInt("oidc_admin_user_id"), "success", "updated oidc client enabled")
	common.ApiSuccess(c, gin.H{"client_id": clientID, "enabled": enabled})
}

func AdminRotateOIDCClientSecret(c *gin.Context) {
	clientID := strings.TrimSpace(c.Param("client_id"))
	if clientID == "" {
		common.ApiErrorMsg(c, "client_id is required")
		return
	}
	client, clientSecret, err := RotateOIDCClientSecret(clientID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "client not found")
			return
		}
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_rotate_client_secret", client.ClientID, c.GetInt("oidc_admin_user_id"), "success", "rotated oidc client secret")
	common.ApiSuccess(c, gin.H{
		"client":        toOIDCClientResponse(client),
		"client_secret": clientSecret,
	})
}

func AdminDeleteOIDCClient(c *gin.Context) {
	clientID := strings.TrimSpace(c.Param("client_id"))
	if clientID == "" {
		common.ApiErrorMsg(c, "client_id is required")
		return
	}
	if err := DeleteOIDCClient(clientID); err != nil {
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_delete_client", clientID, c.GetInt("oidc_admin_user_id"), "success", "deleted oidc client")
	common.ApiSuccess(c, gin.H{"client_id": clientID, "deleted": true})
}

func AdminListOIDCSigningKeys(c *gin.Context) {
	keys, err := ListOIDCSigningKeys()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	response := make([]*oidcSigningKeyResponse, 0, len(keys))
	for _, key := range keys {
		response = append(response, toOIDCSigningKeyResponse(key))
	}
	common.ApiSuccess(c, response)
}

func AdminRotateOIDCSigningKey(c *gin.Context) {
	key, err := RotateOIDCSigningKey()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_rotate_signing_key", key.Kid, c.GetInt("oidc_admin_user_id"), "success", "rotated oidc signing key")
	common.ApiSuccess(c, toOIDCSigningKeyResponse(key))
}

func AdminActivateOIDCSigningKey(c *gin.Context) {
	kid := strings.TrimSpace(c.Param("kid"))
	if kid == "" {
		common.ApiErrorMsg(c, "kid is required")
		return
	}
	key, err := ActivateOIDCSigningKey(kid)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorMsg(c, "signing key not found")
			return
		}
		common.ApiError(c, err)
		return
	}
	logOIDCAudit(c, "admin_activate_signing_key", key.Kid, c.GetInt("oidc_admin_user_id"), "success", "activated oidc signing key")
	common.ApiSuccess(c, toOIDCSigningKeyResponse(key))
}

func toOIDCClientResponse(client *OIDCClient) *oidcClientResponse {
	if client == nil {
		return nil
	}
	return &oidcClientResponse{
		ClientID:     client.ClientID,
		Name:         client.Name,
		RedirectURIs: parseJSONArrString(client.RedirectURIs),
		Scopes:       parseJSONArrString(client.Scopes),
		ClientType:   client.ClientType,
		Enabled:      client.Enabled,
		CreatedAt:    client.CreatedAt.Format(time.RFC3339),
		UpdatedAt:    client.UpdatedAt.Format(time.RFC3339),
	}
}

func toOIDCSigningKeyResponse(key *OIDCSigningKey) *oidcSigningKeyResponse {
	if key == nil {
		return nil
	}
	return &oidcSigningKeyResponse{
		Kid:       key.Kid,
		Alg:       key.Alg,
		PublicJWK: key.PublicJWK,
		Active:    key.Active,
		CreatedAt: key.CreatedAt.Format(time.RFC3339),
		UpdatedAt: key.UpdatedAt.Format(time.RFC3339),
	}
}
