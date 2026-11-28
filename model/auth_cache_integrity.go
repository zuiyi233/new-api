package model

import (
	"crypto/hmac"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// authCacheMAC binds cache metadata to the cache key. Signing keys are derived
// from the server secret, so a cache entry can only be produced by a server
// that wrote a database snapshot or a server-created session state.
func authCacheMAC(key string, metadata any) (string, error) {
	payload, err := common.Marshal(metadata)
	if err != nil {
		return "", err
	}
	return common.GenerateHMACWithKey([]byte("auth-cache-v1:"+common.CryptoSecret), key+"\x00"+string(payload)), nil
}

func validAuthCacheMAC(expected string, actual string, expiresAt int64) bool {
	return expiresAt > time.Now().UnixMilli() && hmac.Equal([]byte(expected), []byte(actual))
}
