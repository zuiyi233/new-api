package oidcidp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

var signingKeyMu sync.Mutex

func EnsureDefaultOIDCSigningKey() error {
	_, err := ensureActiveSigningKey()
	return err
}

func GetActiveSigningKey() (*OIDCSigningKey, error) {
	return ensureActiveSigningKey()
}

func GetOIDCJWKS() (map[string]any, error) {
	if err := EnsureDefaultOIDCSigningKey(); err != nil {
		return nil, err
	}
	var keys []*OIDCSigningKey
	if err := modelDB().Where("active = ?", true).Order("id asc").Find(&keys).Error; err != nil {
		return nil, err
	}
	jwks := make([]any, 0, len(keys))
	for _, signingKey := range keys {
		var parsed map[string]any
		if err := common.UnmarshalJsonStr(signingKey.PublicJWK, &parsed); err != nil {
			return nil, err
		}
		jwks = append(jwks, parsed)
	}
	return map[string]any{"keys": jwks}, nil
}

func ListOIDCSigningKeys() ([]*OIDCSigningKey, error) {
	if err := EnsureDefaultOIDCSigningKey(); err != nil {
		return nil, err
	}
	var keys []*OIDCSigningKey
	if err := modelDB().Order("id desc").Find(&keys).Error; err != nil {
		return nil, err
	}
	return keys, nil
}

func RotateOIDCSigningKey() (*OIDCSigningKey, error) {
	signingKeyMu.Lock()
	defer signingKeyMu.Unlock()
	privatePEM, publicJWK, kid, err := generateOIDCSigningMaterial()
	if err != nil {
		return nil, err
	}
	created := &OIDCSigningKey{
		Kid:        kid,
		Alg:        "RS256",
		PrivateKey: privatePEM,
		PublicJWK:  publicJWK,
		Active:     true,
	}
	if err := modelDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&OIDCSigningKey{}).Where("active = ?", true).Update("active", false).Error; err != nil {
			return err
		}
		return tx.Create(created).Error
	}); err != nil {
		return nil, err
	}
	return created, nil
}

func ActivateOIDCSigningKey(kid string) (*OIDCSigningKey, error) {
	cleanKid := strings.TrimSpace(kid)
	if cleanKid == "" {
		return nil, errors.New("kid is required")
	}
	signingKeyMu.Lock()
	defer signingKeyMu.Unlock()
	var target OIDCSigningKey
	if err := modelDB().Where("kid = ?", cleanKid).First(&target).Error; err != nil {
		return nil, err
	}
	if err := modelDB().Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&OIDCSigningKey{}).Where("active = ?", true).Update("active", false).Error; err != nil {
			return err
		}
		return tx.Model(&OIDCSigningKey{}).Where("id = ?", target.Id).Update("active", true).Error
	}); err != nil {
		return nil, err
	}
	target.Active = true
	return &target, nil
}

func ensureActiveSigningKey() (*OIDCSigningKey, error) {
	signingKeyMu.Lock()
	defer signingKeyMu.Unlock()
	var key OIDCSigningKey
	err := modelDB().Where("active = ?", true).Order("id desc").First(&key).Error
	if err == nil {
		return &key, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	privatePEM, publicJWK, kid, err := generateOIDCSigningMaterial()
	if err != nil {
		return nil, err
	}
	created := &OIDCSigningKey{
		Kid:        kid,
		Alg:        "RS256",
		PrivateKey: privatePEM,
		PublicJWK:  publicJWK,
		Active:     true,
	}
	result := created
	err = modelDB().Transaction(func(tx *gorm.DB) error {
		var existing OIDCSigningKey
		findErr := tx.Where("active = ?", true).Order("id desc").First(&existing).Error
		if findErr == nil {
			result = &existing
			return nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		if err := tx.Model(&OIDCSigningKey{}).Where("active = ?", true).Update("active", false).Error; err != nil {
			return err
		}
		return tx.Create(created).Error
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func generateOIDCSigningMaterial() (privatePEM string, publicJWK string, kid string, err error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, oidcDefaultRSAKeyBits)
	if err != nil {
		return "", "", "", err
	}
	privateDER := x509.MarshalPKCS1PrivateKey(privateKey)
	privatePEMBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: privateDER,
	})
	if len(privatePEMBytes) == 0 {
		return "", "", "", errors.New("failed to encode private key")
	}
	n := base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.PublicKey.E)).Bytes())
	kid = buildOIDCKid(n, e)
	jwk := map[string]any{
		"kty": "RSA",
		"use": "sig",
		"kid": kid,
		"alg": "RS256",
		"n":   n,
		"e":   e,
	}
	jwkBytes, err := common.Marshal(jwk)
	if err != nil {
		return "", "", "", err
	}
	return string(privatePEMBytes), string(jwkBytes), kid, nil
}

func buildOIDCKid(n, e string) string {
	raw := fmt.Sprintf("%s.%s.%d", n, e, time.Now().UnixNano())
	digest := common.GenerateHMAC(raw)
	if len(digest) > 16 {
		digest = digest[:16]
	}
	return "oidc-" + digest
}

func parseRSAPrivateKey(privateKeyPEM string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, fmt.Errorf("invalid private key pem")
	}
	if privateKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return privateKey, nil
	}
	pkcs8Key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	privateKey, ok := pkcs8Key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return privateKey, nil
}

func signOIDCIDToken(c *gin.Context, clientID string, user *model.User, nonce string) (string, error) {
	signingKey, err := GetActiveSigningKey()
	if err != nil {
		return "", err
	}
	privateKey, err := parseRSAPrivateKey(signingKey.PrivateKey)
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iss":                getOIDCIssuer(c),
		"sub":                fmt.Sprintf("%d", user.Id),
		"aud":                clientID,
		"exp":                now.Add(GetSetting().accessTokenTTL()).Unix(),
		"iat":                now.Unix(),
		"preferred_username": user.Username,
		"name":               user.DisplayName,
		"email":              user.Email,
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = signingKey.Kid
	return token.SignedString(privateKey)
}
