// Package usercontext carries who is acting on a call between services that
// trust one orchestrator: the orchestrator signs the user's claims for each
// call, and the receiving service verifies them before acting for the user.
// The token is a JWT (EdDSA) holding the tenant and the user's claims as one
// JSON object; it lives only minutes, so it is signed afresh for every call
// and never stored.
package usercontext

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/spursolutions/hermes/tenancy"
)

// Header is the request header that carries the signed user context.
const Header = "X-User-Context"

// DefaultMaxSize is the largest token a Verifier accepts by default.
const DefaultMaxSize = 8 << 10

// DefaultLeeway absorbs clock skew between signer and verifier.
const DefaultLeeway = 30 * time.Second

// ErrMissing indicates that a call carried no user context.
var ErrMissing = errors.New("user context is required")

// ErrInvalid indicates a user context that failed verification: bad
// signature, unknown key, wrong issuer, audience or tenant, expired, or too
// large. Errors returned by Verify wrap it.
var ErrInvalid = errors.New("user context is not valid")

const signingAlg = "EdDSA"

type claims struct {
	jwt.RegisteredClaims
	Tenant string          `json:"tenant"`
	User   json.RawMessage `json:"user"`
}

// Signer signs user contexts with one Ed25519 key.
type Signer struct {
	issuer string
	keyID  string
	key    ed25519.PrivateKey
	ttl    time.Duration
	now    func() time.Time
}

// NewSigner returns a Signer that names itself issuer and signs with key,
// published to verifiers under keyID; each token lives ttl.
func NewSigner(issuer, keyID string, key ed25519.PrivateKey, ttl time.Duration) (*Signer, error) {
	switch {
	case strings.TrimSpace(issuer) == "":
		return nil, errors.New("usercontext: empty issuer")
	case strings.TrimSpace(keyID) == "":
		return nil, errors.New("usercontext: empty key id")
	case len(key) != ed25519.PrivateKeySize:
		return nil, errors.New("usercontext: signing key must be an Ed25519 private key")
	case ttl <= 0:
		return nil, errors.New("usercontext: ttl must be positive")
	}
	return &Signer{issuer: issuer, keyID: keyID, key: key, ttl: ttl, now: time.Now}, nil
}

// Sign returns a token for audience (the receiving service) carrying the
// tenant and user, a JSON object of the user's claims.
func (s *Signer) Sign(audience, tenantID string, user json.RawMessage) (string, error) {
	if strings.TrimSpace(audience) == "" || strings.TrimSpace(tenantID) == "" {
		return "", errors.New("usercontext: audience and tenant are required")
	}
	if !isObject(user) {
		return "", errors.New("usercontext: user must be a JSON object")
	}
	now := s.now()
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Audience:  jwt.ClaimStrings{audience},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)),
		},
		Tenant: tenancy.Normalize(tenantID),
		User:   user,
	})
	tok.Header["kid"] = s.keyID
	signed, err := tok.SignedString(s.key)
	if err != nil {
		return "", fmt.Errorf("usercontext: sign: %w", err)
	}
	return signed, nil
}

// Verifier checks user contexts against the signer's public keys.
type Verifier struct {
	issuer   string
	audience string
	keys     map[string]ed25519.PublicKey
	leeway   time.Duration
	maxSize  int
}

// VerifierOption customizes a Verifier.
type VerifierOption func(*Verifier)

// WithLeeway sets the clock skew allowed on iat and exp (DefaultLeeway).
func WithLeeway(d time.Duration) VerifierOption { return func(v *Verifier) { v.leeway = d } }

// WithMaxSize sets the largest token accepted, in bytes (DefaultMaxSize).
func WithMaxSize(n int) VerifierOption { return func(v *Verifier) { v.maxSize = n } }

// NewVerifier returns a Verifier that accepts tokens from issuer, for
// audience (this service), signed by one of keys (by key id). Several keys
// let a signer rotate its key without downtime.
func NewVerifier(issuer, audience string, keys map[string]ed25519.PublicKey, opts ...VerifierOption) (*Verifier, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(audience) == "" {
		return nil, errors.New("usercontext: issuer and audience are required")
	}
	if len(keys) == 0 {
		return nil, errors.New("usercontext: no verification keys")
	}
	for kid, k := range keys {
		if len(k) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("usercontext: key %q is not an Ed25519 public key", kid)
		}
	}
	v := &Verifier{issuer: issuer, audience: audience, keys: keys, leeway: DefaultLeeway, maxSize: DefaultMaxSize}
	for _, o := range opts {
		o(v)
	}
	return v, nil
}

// Verify checks token for the tenant the call is for and returns the user's
// claims. Every failure wraps ErrInvalid.
func (v *Verifier) Verify(token, tenantID string) (json.RawMessage, error) {
	if token == "" || len(token) > v.maxSize {
		return nil, fmt.Errorf("%w: empty or larger than %d bytes", ErrInvalid, v.maxSize)
	}
	var c claims
	_, err := jwt.ParseWithClaims(token, &c, v.key,
		jwt.WithValidMethods([]string{signingAlg}),
		jwt.WithIssuer(v.issuer),
		jwt.WithAudience(v.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(v.leeway),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if c.IssuedAt == nil {
		return nil, fmt.Errorf("%w: no iat", ErrInvalid)
	}
	if c.Tenant == "" || c.Tenant != tenancy.Normalize(tenantID) {
		return nil, fmt.Errorf("%w: signed for another tenant", ErrInvalid)
	}
	if !isObject(c.User) {
		return nil, fmt.Errorf("%w: no user", ErrInvalid)
	}
	return c.User, nil
}

func (v *Verifier) key(t *jwt.Token) (any, error) {
	kid, _ := t.Header["kid"].(string)
	k, ok := v.keys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown key id %q", kid)
	}
	return k, nil
}

func isObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var obj map[string]json.RawMessage
	return json.Unmarshal(trimmed, &obj) == nil
}

// FormatPrivateKey renders a signing key as "<keyID>=<base64 seed>", the
// form ParsePrivateKey reads (an env var supplied as a secret).
func FormatPrivateKey(keyID string, key ed25519.PrivateKey) string {
	return keyID + "=" + base64.StdEncoding.EncodeToString(key.Seed())
}

// FormatPublicKey renders a verification key as "<keyID>=<base64 key>".
func FormatPublicKey(keyID string, key ed25519.PublicKey) string {
	return keyID + "=" + base64.StdEncoding.EncodeToString(key)
}

// ParsePrivateKey reads "<keyID>=<base64 seed>".
func ParsePrivateKey(s string) (string, ed25519.PrivateKey, error) {
	kid, raw, err := parseKeyText(s, ed25519.SeedSize)
	if err != nil {
		return "", nil, err
	}
	return kid, ed25519.NewKeyFromSeed(raw), nil
}

// ParsePublicKeys reads comma-separated "<keyID>=<base64 key>" pairs.
func ParsePublicKeys(s string) (map[string]ed25519.PublicKey, error) {
	keys := map[string]ed25519.PublicKey{}
	for _, pair := range strings.Split(s, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		kid, raw, err := parseKeyText(pair, ed25519.PublicKeySize)
		if err != nil {
			return nil, err
		}
		if _, dup := keys[kid]; dup {
			return nil, fmt.Errorf("usercontext: key id %q listed twice", kid)
		}
		keys[kid] = ed25519.PublicKey(raw)
	}
	if len(keys) == 0 {
		return nil, errors.New("usercontext: no keys")
	}
	return keys, nil
}

func parseKeyText(s string, size int) (string, []byte, error) {
	kid, b64, ok := strings.Cut(strings.TrimSpace(s), "=")
	kid = strings.TrimSpace(kid)
	if !ok || kid == "" {
		return "", nil, errors.New("usercontext: key must be <keyID>=<base64>")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != size {
		// The value may be secret: never echo it.
		return "", nil, fmt.Errorf("usercontext: key %q is not %d base64 bytes", kid, size)
	}
	return kid, raw, nil
}

type userKey struct{}

// WithUser returns ctx carrying the verified user's claims.
func WithUser(ctx context.Context, user json.RawMessage) context.Context {
	return context.WithValue(ctx, userKey{}, user)
}

// FromContext returns the verified user's claims stored in ctx.
func FromContext(ctx context.Context) (json.RawMessage, bool) {
	if ctx == nil {
		return nil, false
	}
	u, ok := ctx.Value(userKey{}).(json.RawMessage)
	return u, ok && len(u) > 0
}
