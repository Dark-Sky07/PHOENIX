package salesbot

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
)

const tokenKeyEnv = "PHOENIX_SALESBOT_KEY"

func deriveTokenKey(override string) [32]byte {
	secret := strings.TrimSpace(override)
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv(tokenKeyEnv))
	}
	if secret == "" {
		secret = "phoenix-salesbot-local-key-v1"
	}
	return sha256.Sum256([]byte(secret))
}

// EncryptBotToken encrypts a Telegram bot token with AES-256-GCM.
func EncryptBotToken(plaintext string, keyOverride string) (string, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return "", nil
	}
	key := deriveTokenKey(keyOverride)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptBotToken decrypts a base64-encoded AES-256-GCM bot token.
func DecryptBotToken(encoded string, keyOverride string) (string, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	key := deriveTokenKey(keyOverride)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// RedactBotToken replaces any occurrence of token in msg with [REDACTED].
func RedactBotToken(msg string, token string) string {
	if token == "" {
		return msg
	}
	return strings.ReplaceAll(msg, token, "[REDACTED]")
}
