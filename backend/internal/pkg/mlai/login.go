package mlai

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	PKCEVerifierBytes = 32
	PKCEStateBytes    = 24
	MinAuthCodeLen    = 50
)

type PendingLogin struct {
	State     string
	Verifier  string
	Challenge string
	Label     string
	ExpiresAt time.Time
}

type Session struct {
	Token    string `json:"token"`
	Expires  int64  `json:"expires"`
	DeviceID string `json:"deviceId"`
	Surface  string `json:"surface"`
	Label    string `json:"label"`
	Protocol int    `json:"protocol"`
}

func (s *Session) ExpiresAt() time.Time {
	if s == nil || s.Expires <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(s.Expires)
}

func NewPendingLogin(label string, ttl time.Duration) (*PendingLogin, error) {
	verifier, err := randomBase64URL(PKCEVerifierBytes)
	if err != nil {
		return nil, err
	}
	state, err := randomBase64URL(PKCEStateBytes)
	if err != nil {
		return nil, err
	}
	challenge := pkceChallenge(verifier)
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &PendingLogin{
		State:     state,
		Verifier:  verifier,
		Challenge: challenge,
		Label:     label,
		ExpiresAt: time.Now().Add(ttl),
	}, nil
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomBase64URL(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (c *Client) ExchangeCode(ctx context.Context, code, verifier string) (*Session, error) {
	trimmedCode := strings.TrimSpace(code)
	if trimmedCode == "" {
		return nil, errors.New("mlai: authorization code is required")
	}
	result, err := c.do(ctx, clientsPath, requestOptions{
		payload: map[string]any{
			"action":   "exchange",
			"code":     trimmedCode,
			"verifier": strings.TrimSpace(verifier),
		},
	})
	if err != nil {
		return nil, err
	}
	session := &Session{
		Token:    result.Get("token").String(),
		Expires:  result.Get("expires").Int(),
		DeviceID: firstNonEmpty(result.Get("deviceId").String(), result.Get("device.id").String()),
		Surface:  result.Get("surface").String(),
		Label:    result.Get("label").String(),
		Protocol: int(result.Get("protocol").Int()),
	}
	if !strings.HasPrefix(session.Token, "mlaid_") {
		return nil, &Error{Status: http.StatusBadGateway, Code: "exchange_missing_token", Message: "exchange response has no device token"}
	}
	return session, nil
}

func ParseCallbackCode(input string) (string, string) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", ""
	}
	if strings.Contains(trimmed, "?") || strings.Contains(trimmed, "&") {
		if idx := strings.Index(trimmed, "?"); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
		values, err := url.ParseQuery(trimmed)
		if err == nil {
			return strings.TrimSpace(values.Get("code")), strings.TrimSpace(values.Get("state"))
		}
	}
	return trimmed, ""
}

func NewLoginID() string {
	value, err := uuid.NewV7()
	if err != nil {
		return uuid.NewString()
	}
	return value.String()
}

func ValidateState(expected, actual string) bool {
	expected = strings.TrimSpace(expected)
	actual = strings.TrimSpace(actual)
	if expected == "" {
		return true
	}
	return actual != "" && expected == actual
}
