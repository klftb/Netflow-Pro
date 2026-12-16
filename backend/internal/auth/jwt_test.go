package auth

import (
	"os"
	"path/filepath"
	"testing"

	"flow-analytics-backend/internal/model"
)

func TestInitJWTSecret_EnvVar(t *testing.T) {
	ResetJWTSecretForTest()
	t.Cleanup(ResetJWTSecretForTest)

	const customKey = "test-env-jwt-secret-key-at-least-32-bytes-long"
	t.Setenv("JWT_SECRET", customKey)

	InitJWTSecret()
	if got := string(getJWTSecret()); got != customKey {
		t.Fatalf("expected env JWT secret %q, got %q", customKey, got)
	}

	user := &model.SystemUser{Username: "alice", DisplayName: "Alice", Role: "admin", AuthType: "local"}
	tok, _, err := GenerateToken(user)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}
	claims, err := ValidateToken(tok)
	if err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if claims.Username != "alice" || claims.Role != "admin" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestInitJWTSecret_GeneratedAndPersisted(t *testing.T) {
	ResetJWTSecretForTest()
	t.Cleanup(ResetJWTSecretForTest)

	secretPath := filepath.Join(t.TempDir(), ".jwt_secret")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("JWT_SECRET_FILE", secretPath)

	InitJWTSecret()
	first := string(getJWTSecret())
	if len(first) < 32 {
		t.Fatalf("expected random secret len >= 32, got %d", len(first))
	}
	if first == "netflow-pro-secure-auth-jwt-token-secret-key-2026" {
		t.Fatal("JWT secret must not use legacy hardcoded value")
	}

	if _, err := os.Stat(secretPath); err != nil {
		t.Fatalf("expected persisted secret file at %s: %v", secretPath, err)
	}

	// Reset memory cache and verify it reloads identical key from disk
	ResetJWTSecretForTest()
	InitJWTSecret()
	second := string(getJWTSecret())
	if second != first {
		t.Fatalf("expected persisted JWT secret %q on reload, got %q", first, second)
	}
}
