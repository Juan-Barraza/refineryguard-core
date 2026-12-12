package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	CookieName       = "rg_session"
	SessionTTL       = 8 * time.Hour
	MaterialRead     = "materials:read"
	MaxPasswordBytes = 256
	hashParams       = "$argon2id$v=19$m=19456,t=2,p=1$"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func NormalizeUsername(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !usernamePattern.MatchString(s) {
		return ""
	}
	return s
}

func EmailKey(encoded string) ([]byte, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) < 32 {
		return nil, fmt.Errorf("AUTH_EMAIL_LOOKUP_KEY debe contener al menos 32 bytes en Base64")
	}
	return key, nil
}

func emailDigest(key []byte, email string) []byte {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(key) == 0 || len(email) > 254 || !strings.Contains(email, "@") {
		return nil
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return nil
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(email))
	return mac.Sum(nil)
}

func derivePassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

func hashPassword(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	raw := base64.RawStdEncoding
	return hashParams + raw.EncodeToString(salt[:]) + "$" + raw.EncodeToString(derivePassword(password, salt[:]))
}

func verifyPassword(password, hash string) bool {
	if !strings.HasPrefix(hash, hashParams) {
		return false
	}
	left, right, ok := strings.Cut(strings.TrimPrefix(hash, hashParams), "$")
	if !ok || len(left) != 22 || len(right) != 43 {
		return false
	}
	raw := base64.RawStdEncoding
	salt, saltErr := raw.DecodeString(left)
	expected, hashErr := raw.DecodeString(right)
	if saltErr != nil || hashErr != nil || len(salt) != 16 || len(expected) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(derivePassword(password, salt), expected) == 1
}

func tokenize() string {
	var raw [32]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func sessionDigest(value string) []byte {
	if len(value) != 43 {
		return nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) != 32 {
		return nil
	}
	hash := sha256.Sum256(raw)
	return hash[:]
}

func csrfToken(session string) string {
	mac := hmac.New(sha256.New, []byte(session))
	mac.Write([]byte("refineryguard/session-csrf/v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
