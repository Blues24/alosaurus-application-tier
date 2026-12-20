package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"alosaurus-backend-go/internal/domain"
	"alosaurus-backend-go/internal/repository"
)

var (
	// ErrInvalidToken is returned when a bearer token is malformed or expired.
	ErrInvalidToken = errors.New("invalid or expired token")
	// ErrIdentityMismatch: the bidder's email does not match the claimed one.
	ErrIdentityMismatch = errors.New("email does not match bidder record")
)

// AuthResult is returned from a successful login.
type AuthResult struct {
	Token  string         `json:"token"`
	Expiry time.Time      `json:"expiry"`
	Bidder *domain.Bidder `json:"bidder"`
}

// AuthService implements stateless HMAC tokens over a shared secret.
// The Java desktop client stores the token and presents it via the
// Authorization: Bearer header; middleware (handler package) resolves it
// back to a bidder ID via ParseToken.
type AuthService struct {
	bidders *repository.BidderRepo
	secret  []byte
	ttl     time.Duration
	log     *slog.Logger
}

func NewAuthService(b *repository.BidderRepo, secret string, ttl time.Duration, log *slog.Logger) *AuthService {
	if log == nil {
		log = slog.Default()
	}
	return &AuthService{bidders: b, secret: []byte(secret), ttl: ttl, log: log}
}

// Login authenticates a bidder by (id, email) pair and mints a token.
// The email check is the "password" in this schema: the bidder table
// has no credential column, so possession of both the account id and
// the registered email is the identity proof (matches the 500K dump
// where saldo and email are the only personal fields).
func (s *AuthService) Login(ctx context.Context, bidderID int, email string) (*AuthResult, error) {
	b, err := s.bidders.Get(ctx, bidderID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, fmt.Errorf("%w: %d", ErrIdentityMismatch, bidderID)
	}
	if err != nil {
		return nil, err
	}
	if b.Email != email {
		s.log.Warn("login: email mismatch", "bidder", bidderID)
		return nil, ErrIdentityMismatch
	}
	token, err := s.Issue(b.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return &AuthResult{
		Token:  token,
		Expiry: now.Add(s.ttl),
		Bidder: b,
	}, nil
}

type tokenPayload struct {
	BidderID int       `json:"b"`
	Exp      time.Time `json:"exp"`
}

// Issue mints a compact HMAC-signed token: base64url(json).base64url(hmac).
func (s *AuthService) Issue(bidderID int) (string, error) {
	pl := tokenPayload{BidderID: bidderID, Exp: time.Now().Add(s.ttl)}
	raw, err := json.Marshal(pl)
	if err != nil {
		return "", err
	}
	b64 := base64.RawURLEncoding.EncodeToString(raw)
	sig := s.sign(raw)
	return b64 + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ParseToken validates a token and returns the bidder ID it carries.
func (s *AuthService) ParseToken(token string) (int, error) {
	dot := lastByteIndex(token, '.')
	if dot < 0 {
		return 0, ErrInvalidToken
	}
	payloadB64, sigB64 := token[:dot], token[dot+1:]
	raw, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return 0, ErrInvalidToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return 0, ErrInvalidToken
	}
	if !hmac.Equal(sig, s.sign(raw)) {
		return 0, ErrInvalidToken
	}
	var pl tokenPayload
	if err := json.Unmarshal(raw, &pl); err != nil {
		return 0, ErrInvalidToken
	}
	if time.Now().After(pl.Exp) {
		return 0, ErrInvalidToken
	}
	return pl.BidderID, nil
}

func (s *AuthService) sign(raw []byte) []byte {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(raw)
	return mac.Sum(nil)
}

func lastByteIndex(s string, b byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == b {
			return i
		}
	}
	return -1
}
