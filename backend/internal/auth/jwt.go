package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flow-analytics-backend/internal/model"

	"github.com/golang-jwt/jwt/v5"
)

var (
	jwtSecretMu sync.RWMutex
	jwtSecret   []byte
)

// InitJWTSecret loads the signing key from JWT_SECRET, or loads/generates a random key persisted with 0600 permissions.
func InitJWTSecret() {
	jwtSecretMu.Lock()
	defer jwtSecretMu.Unlock()

	if envSecret := strings.TrimSpace(os.Getenv("JWT_SECRET")); envSecret != "" {
		if len(envSecret) < 32 {
			log.Printf("[WARN] JWT_SECRET length (%d) is below recommended 32 characters", len(envSecret))
		}
		jwtSecret = []byte(envSecret)
		return
	}

	secretFile := strings.TrimSpace(os.Getenv("JWT_SECRET_FILE"))
	if secretFile == "" {
		if _, err := os.Stat("/opt/flow-backend"); err == nil {
			secretFile = "/opt/flow-backend/config/.jwt_secret"
		} else {
			secretFile = filepath.Join("config", ".jwt_secret")
		}
	}

	if data, err := os.ReadFile(secretFile); err == nil {
		if existing := strings.TrimSpace(string(data)); len(existing) >= 32 {
			jwtSecret = []byte(existing)
			return
		}
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		log.Fatalf("[FATAL] Failed to generate random JWT secret: %v", err)
	}
	generated := hex.EncodeToString(raw)
	jwtSecret = []byte(generated)

	if err := os.MkdirAll(filepath.Dir(secretFile), 0700); err == nil {
		if err := os.WriteFile(secretFile, []byte(generated+"\n"), 0600); err == nil {
			log.Printf("[*] Generated and persisted new random JWT secret to %s (0600)", secretFile)
			return
		}
	}
	log.Printf("[WARN] Generated in-memory random JWT secret (could not persist to %s; restarts will invalidate tokens)", secretFile)
}

func getJWTSecret() []byte {
	jwtSecretMu.RLock()
	secret := jwtSecret
	jwtSecretMu.RUnlock()
	if len(secret) == 0 {
		InitJWTSecret()
		jwtSecretMu.RLock()
		secret = jwtSecret
		jwtSecretMu.RUnlock()
	}
	return secret
}

// ResetJWTSecretForTest clears cached key state so tests can exercise env/file initialization paths cleanly.
func ResetJWTSecretForTest() {
	jwtSecretMu.Lock()
	defer jwtSecretMu.Unlock()
	jwtSecret = nil
}

type CustomClaims struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	AuthType    string `json:"auth_type"`
	jwt.RegisteredClaims
}

// GenerateToken generates a JWT token for a user with 24 hours validity
func GenerateToken(user *model.SystemUser) (string, int64, error) {
	expireTime := time.Now().Add(24 * time.Hour)
	claims := CustomClaims{
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Role:        user.Role,
		AuthType:    user.AuthType,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expireTime),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Issuer:    "NetFlow-Pro",
			Subject:   user.Username,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(getJWTSecret())
	if err != nil {
		return "", 0, err
	}
	return tokenString, expireTime.Unix(), nil
}

// ValidateToken parses and validates a JWT token string
func ValidateToken(tokenString string) (*CustomClaims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &CustomClaims{}, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return getJWTSecret(), nil
	})

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*CustomClaims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("invalid token")
}
