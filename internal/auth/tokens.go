package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// NewInviteCode returns a fresh URL-safe secret to hand to a user.
// It is the ONLY time the plaintext exists; the server stores bcrypt(code).
func NewInviteCode() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "invite_" + base64.RawURLEncoding.EncodeToString(buf), nil
}

func HashInvite(code string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

func CheckInvite(code, hash string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(code)) == nil
}

// IssueBearer returns a token of shape "<userID>.<issuedAt>.<hmac>".
// No expiry: rotation is done by re-minting an invite for that user.
func IssueBearer(userID uuid.UUID, signingKey []byte) string {
	now := strconv.FormatInt(time.Now().Unix(), 10)
	payload := userID.String() + "." + now
	mac := hmacHex(payload, signingKey)
	return payload + "." + mac
}

func ParseBearer(token string, signingKey []byte) (uuid.UUID, error) {
	parts := strings.SplitN(token, ".", 3)
	if len(parts) != 3 {
		return uuid.Nil, fmt.Errorf("malformed token")
	}
	payload := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(hmacHex(payload, signingKey))) {
		return uuid.Nil, fmt.Errorf("bad signature")
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		return uuid.Nil, fmt.Errorf("bad user id: %w", err)
	}
	return id, nil
}

func hmacHex(payload string, key []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
