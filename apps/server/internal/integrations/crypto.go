// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"

	"golang.org/x/crypto/scrypt"
)

var legacyScryptKeyCache sync.Map // map[[32]byte][]byte

func legacyScryptKey(secret []byte) ([]byte, error) {
	cacheKey := sha256.Sum256(secret)
	if cached, ok := legacyScryptKeyCache.Load(cacheKey); ok {
		return cached.([]byte), nil
	}
	key, err := scrypt.Key(secret, []byte("zakura-v1"), 16384, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	actual, _ := legacyScryptKeyCache.LoadOrStore(cacheKey, key)
	return actual.([]byte), nil
}

func encrypt(secret []byte, scope string, plain []byte) (string, error) {
	key, e := hkdf.Key(sha256.New, secret, []byte("zakura-v2"), scope, 32)
	if e != nil {
		return "", e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return "", e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return "", e
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, e = io.ReadFull(rand.Reader, nonce); e != nil {
		return "", e
	}
	sealed := gcm.Seal(nonce, nonce, plain, []byte(scope))
	return "v2:" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func decryptV2(secret []byte, scope, value string) ([]byte, error) {
	raw, e := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, "v2:"))
	if e != nil {
		return nil, e
	}
	key, e := hkdf.Key(sha256.New, secret, []byte("zakura-v2"), scope, 32)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("truncated encrypted value")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(scope))
}

func decrypt(secret []byte, scope, value string) ([]byte, error) {
	if strings.HasPrefix(value, "v2:") {
		return decryptV2(secret, scope, value)
	}
	if strings.HasPrefix(value, "v1.") {
		return decryptEarlyGo(secret, scope, value)
	}
	payload, e := base64.RawURLEncoding.DecodeString(value)
	if e != nil || len(payload) < 28 {
		return nil, errors.New("truncated encrypted value")
	}
	key, e := legacyScryptKey(secret)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	nonce, tag, ciphertext := payload[:12], payload[12:28], payload[28:]
	sealed := append(append([]byte{}, ciphertext...), tag...)
	plain, e := gcm.Open(nil, nonce, sealed, nil)
	if e != nil {
		return nil, e
	}
	var stringValue string
	if json.Unmarshal(plain, &stringValue) == nil {
		return []byte(stringValue), nil
	}
	return plain, nil
}

func decryptEarlyGo(secret []byte, scope, value string) ([]byte, error) {
	raw, e := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, "v1."))
	if e != nil {
		return nil, e
	}
	key := sha256.Sum256(append(append([]byte{}, secret...), []byte(scope)...))
	block, e := aes.NewCipher(key[:])
	if e != nil {
		return nil, e
	}
	gcm, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("truncated encrypted value")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(scope))
}
