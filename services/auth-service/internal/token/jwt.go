package token

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Claims is the JWT payload.
type Claims struct {
	UserID   string `json:"sub"`
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// Manager holds the RSA keypair and issues/verifies tokens.
type Manager struct {
	privateKey *rsa.PrivateKey
	publicKey  *rsa.PublicKey
	accessTTL  time.Duration
}

// NewManagerDev generates a fresh in-memory RSA-2048 keypair.
// Use this in dev/test so OpenBao is not required.
func NewManagerDev(accessTTL time.Duration) (*Manager, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Manager{
		privateKey: priv,
		publicKey:  &priv.PublicKey,
		accessTTL:  accessTTL,
	}, nil
}

// NewManagerFromFile reads an RSA private key PEM file from disk.
// Use this when OpenBao has written the key to a mounted secret volume.
func NewManagerFromFile(path string, accessTTL time.Duration) (*Manager, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("token: PEM decode failed")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		// Try PKCS1 fallback
		privKey, err2 := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err2 != nil {
			return nil, err
		}
		key = privKey
	}
	priv, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("token: key is not RSA")
	}
	return &Manager{
		privateKey: priv,
		publicKey:  &priv.PublicKey,
		accessTTL:  accessTTL,
	}, nil
}

// NewManagerFromKey builds a Manager from an already-loaded RSA key
// (used when OpenBao delivers the key via the vault SDK).
func NewManagerFromKey(priv *rsa.PrivateKey, accessTTL time.Duration) *Manager {
	return &Manager{
		privateKey: priv,
		publicKey:  &priv.PublicKey,
		accessTTL:  accessTTL,
	}
}

// IssueAccessToken signs a 15-minute RS256 JWT.
func (m *Manager) IssueAccessToken(userID, username string) (string, error) {
	claims := Claims{
		UserID:   userID,
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(m.accessTTL)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ID:        uuid.NewString(),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(m.privateKey)
}

// Verify parses and validates a JWT, returning its claims.
func (m *Manager) Verify(tokenStr string) (*Claims, error) {
	tok, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, errors.New("token: unexpected signing method")
		}
		return m.publicKey, nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := tok.Claims.(*Claims)
	if !ok || !tok.Valid {
		return nil, errors.New("token: invalid claims")
	}
	return claims, nil
}

// NewRefreshToken generates a cryptographically random UUID v4 string.
func NewRefreshToken() string { return uuid.NewString() }
