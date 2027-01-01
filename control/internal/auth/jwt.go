package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"blood-mqtt/control/internal/config"
)

var (
	ErrToken     = errors.New("invalid token")
	errForbidden = errors.New("the admin role is required")
)

// audience is a JWT aud claim: a string or a list of them.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*a = audience{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(a))
}

type Claims struct {
	Sub  string   `json:"sub"`
	Exp  *float64 `json:"exp"`
	Nbf  *float64 `json:"nbf"`
	Role string   `json:"role"`
	Iss  string   `json:"iss"`
	Aud  audience `json:"aud"`
}

// parseJWT checks the algorithm, the signature and the time window.
func parseJWT(token, alg string, verify func(signed, sig []byte) bool, now time.Time) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrToken
	}
	var dec [3][]byte
	for i, p := range parts {
		b, err := base64.RawURLEncoding.DecodeString(p)
		if err != nil {
			return nil, ErrToken
		}
		dec[i] = b
	}
	var header struct {
		Alg string `json:"alg"`
	}
	if json.Unmarshal(dec[0], &header) != nil || header.Alg != alg {
		return nil, ErrToken
	}
	if !verify([]byte(parts[0]+"."+parts[1]), dec[2]) {
		return nil, ErrToken
	}
	c := &Claims{}
	if json.Unmarshal(dec[1], c) != nil {
		return nil, ErrToken
	}
	at := float64(now.Unix())
	if c.Exp == nil || at >= *c.Exp || (c.Nbf != nil && at < *c.Nbf) {
		return nil, ErrToken
	}
	return c, nil
}

// verifyToken checks an HS256 token as the Blood core does: sub, exp and the
// configured issuer and audience.
func VerifyToken(token string, cfg *config.Config, now time.Time) (*Claims, error) {
	c, err := parseJWT(token, "HS256", func(signed, sig []byte) bool {
		m := hmac.New(sha256.New, []byte(cfg.JWT.Secret))
		m.Write(signed)
		return hmac.Equal(m.Sum(nil), sig)
	}, now)
	if err != nil || c.Sub == "" {
		return nil, ErrToken
	}
	if cfg.JWT.Issuer != "" && c.Iss != cfg.JWT.Issuer {
		return nil, ErrToken
	}
	if cfg.JWT.Audience != "" {
		if !slices.Contains(c.Aud, cfg.JWT.Audience) {
			return nil, ErrToken
		}
	} else if c.Aud != nil {
		return nil, ErrToken
	}
	return c, nil
}

// verifyAdmin additionally wants the admin role.
func verifyAdmin(token string, cfg *config.Config, now time.Time) error {
	c, err := VerifyToken(token, cfg, now)
	if err != nil {
		return err
	}
	if c.Role != "admin" {
		return errForbidden
	}
	return nil
}

// adminToken signs the short-lived token this process calls the core with.
func AdminToken(cfg *config.Config, now time.Time) string {
	claims := map[string]any{"sub": "control", "role": "admin", "exp": now.Add(time.Minute).Unix()}
	if cfg.JWT.Issuer != "" {
		claims["iss"] = cfg.JWT.Issuer
	}
	if cfg.JWT.Audience != "" {
		claims["aud"] = cfg.JWT.Audience
	}
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := part(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + part(claims)
	m := hmac.New(sha256.New, []byte(cfg.JWT.Secret))
	m.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// signToken makes an HS256 dashboard token.
func SignToken(cfg *config.Config, sub, role string, ttl time.Duration, now time.Time) string {
	claims := map[string]any{"sub": sub, "role": role, "iat": now.Unix(), "exp": now.Add(ttl).Unix()}
	if cfg.JWT.Issuer != "" {
		claims["iss"] = cfg.JWT.Issuer
	}
	if cfg.JWT.Audience != "" {
		claims["aud"] = cfg.JWT.Audience
	}
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := part(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + part(claims)
	m := hmac.New(sha256.New, []byte(cfg.JWT.Secret))
	m.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

const MaxTokenTTL = 30 * 24 * time.Hour
