package auth

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateJWTExpired(t *testing.T) {
	userID := uuid.New()
	tokenSecret := "test-secret"
	expiresIn := -1 * time.Minute // Token expired 1 minute ago

	tokenString, err := MakeJWT(userID, tokenSecret, expiresIn)
	if err != nil {
		t.Fatalf("Failed to create JWT: %v", err)
	}

	_, err = ValidateJWT(tokenString, tokenSecret)
	if err == nil {
		t.Fatalf("Expected error for expired token, got nil")
	}

}

func TestBearerTokenMissing(t *testing.T) {
	headers := make(map[string][]string)
	_, err := GetBearerToken(headers)
	if err == nil {
		t.Fatalf("Expected error for missing Authorization header, got nil")
	}
}
