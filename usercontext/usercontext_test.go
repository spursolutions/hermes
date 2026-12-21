package usercontext

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	testIssuer   = "orchestrator"
	testAudience = "orders"
	testTenant   = "acme"
	testKeyID    = "k1"
)

var testUser = json.RawMessage(`{"sub":"u-1","role":"lender"}`)

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func newPair(t *testing.T) (*Signer, *Verifier) {
	t.Helper()
	pub, priv := newKey(t)
	s, err := NewSigner(testIssuer, testKeyID, priv, 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewVerifier(testIssuer, testAudience, map[string]ed25519.PublicKey{testKeyID: pub})
	if err != nil {
		t.Fatal(err)
	}
	return s, v
}

func TestSignVerify(t *testing.T) {
	s, v := newPair(t)
	token, err := s.Sign(testAudience, "ACME", testUser)
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Verify(token, testTenant)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if string(got) != string(testUser) {
		t.Errorf("user = %s, want %s", got, testUser)
	}
}

func TestVerify_Rejects(t *testing.T) {
	s, v := newPair(t)
	good, err := s.Sign(testAudience, testTenant, testUser)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey := newKey(t)
	other, _ := NewSigner(testIssuer, testKeyID, otherKey, time.Minute)
	forged, _ := other.Sign(testAudience, testTenant, testUser)
	wrongAud, _ := s.Sign("payments", testTenant, testUser)
	wrongIss, _ := mustSigner(t, "someone-else", s.key).Sign(testAudience, testTenant, testUser)
	unknownKid, _ := mustSignerKid(t, "k9", s.key).Sign(testAudience, testTenant, testUser)

	expiredSigner := mustSigner(t, testIssuer, s.key)
	expiredSigner.now = func() time.Time { return time.Now().Add(-time.Hour) }
	expired, _ := expiredSigner.Sign(testAudience, testTenant, testUser)

	tests := map[string]struct {
		token, tenant string
	}{
		"empty":          {"", testTenant},
		"garbage":        {"not.a.token", testTenant},
		"other key":      {forged, testTenant},
		"wrong audience": {wrongAud, testTenant},
		"wrong issuer":   {wrongIss, testTenant},
		"unknown key id": {unknownKid, testTenant},
		"expired":        {expired, testTenant},
		"other tenant":   {good, "globex"},
		"too large":      {good + strings.Repeat("x", DefaultMaxSize), testTenant},
		"alg none":       {noneToken(t), testTenant},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := v.Verify(tt.token, tt.tenant); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Verify err = %v, want ErrInvalid", err)
			}
		})
	}
}

// A token signed a little in the future (clock skew between pods) passes
// within the leeway.
func TestVerify_Leeway(t *testing.T) {
	s, v := newPair(t)
	s.now = func() time.Time { return time.Now().Add(10 * time.Second) }
	token, _ := s.Sign(testAudience, testTenant, testUser)
	if _, err := v.Verify(token, testTenant); err != nil {
		t.Fatalf("within leeway: %v", err)
	}
}

func TestSign_Rejects(t *testing.T) {
	s, _ := newPair(t)
	for name, user := range map[string]json.RawMessage{
		"no user":     nil,
		"not object":  json.RawMessage(`[1]`),
		"not json":    json.RawMessage(`{`),
		"null object": json.RawMessage(`null`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := s.Sign(testAudience, testTenant, user); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	if _, err := s.Sign("", testTenant, testUser); err == nil {
		t.Error("empty audience: want an error")
	}
	if _, err := s.Sign(testAudience, "", testUser); err == nil {
		t.Error("empty tenant: want an error")
	}
}

func TestNewSignerVerifier_Rejects(t *testing.T) {
	pub, priv := newKey(t)
	if _, err := NewSigner("", testKeyID, priv, time.Minute); err == nil {
		t.Error("empty issuer")
	}
	if _, err := NewSigner(testIssuer, "", priv, time.Minute); err == nil {
		t.Error("empty key id")
	}
	if _, err := NewSigner(testIssuer, testKeyID, nil, time.Minute); err == nil {
		t.Error("no key")
	}
	if _, err := NewSigner(testIssuer, testKeyID, priv, 0); err == nil {
		t.Error("no ttl")
	}
	if _, err := NewVerifier(testIssuer, testAudience, nil); err == nil {
		t.Error("no keys")
	}
	if _, err := NewVerifier(testIssuer, "", map[string]ed25519.PublicKey{testKeyID: pub}); err == nil {
		t.Error("empty audience")
	}
	if _, err := NewVerifier(testIssuer, testAudience, map[string]ed25519.PublicKey{testKeyID: pub[:5]}); err == nil {
		t.Error("short key")
	}
}

func TestKeyText_RoundTrip(t *testing.T) {
	pub, priv := newKey(t)
	kid, gotPriv, err := ParsePrivateKey(FormatPrivateKey("k1", priv))
	if err != nil || kid != "k1" || !gotPriv.Equal(priv) {
		t.Fatalf("private key round trip: %v", err)
	}
	pub2, _ := newKey(t)
	keys, err := ParsePublicKeys(FormatPublicKey("k1", pub) + ", " + FormatPublicKey("k2", pub2))
	if err != nil {
		t.Fatal(err)
	}
	if !keys["k1"].Equal(pub) || !keys["k2"].Equal(pub2) {
		t.Error("public keys don't round trip")
	}

	for name, s := range map[string]string{
		"no id":         "=" + strings.Split(FormatPublicKey("k1", pub), "=")[1],
		"not base64":    "k1=***",
		"wrong size":    "k1=AAAA",
		"duplicate kid": FormatPublicKey("k1", pub) + "," + FormatPublicKey("k1", pub2),
		"empty":         " ",
	} {
		if _, err := ParsePublicKeys(s); err == nil {
			t.Errorf("ParsePublicKeys %s: want an error", name)
		}
	}
	if _, _, err := ParsePrivateKey("k1=AAAA"); err == nil {
		t.Error("short private key: want an error")
	}
}

func TestContext(t *testing.T) {
	ctx := WithUser(context.Background(), testUser)
	if got, ok := FromContext(ctx); !ok || string(got) != string(testUser) {
		t.Fatalf("FromContext = %s, %v", got, ok)
	}
	if _, ok := FromContext(context.Background()); ok {
		t.Error("bare context must have no user")
	}
}

func mustSigner(t *testing.T, issuer string, key ed25519.PrivateKey) *Signer {
	return mustSignerFull(t, issuer, testKeyID, key)
}

func mustSignerKid(t *testing.T, kid string, key ed25519.PrivateKey) *Signer {
	return mustSignerFull(t, testIssuer, kid, key)
}

func mustSignerFull(t *testing.T, issuer, kid string, key ed25519.PrivateKey) *Signer {
	t.Helper()
	s, err := NewSigner(issuer, kid, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// noneToken is an unsigned token claiming alg "none".
func noneToken(t *testing.T) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{
		"iss": testIssuer, "aud": testAudience, "tenant": testTenant, "user": testUser,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
	})
	tok.Header["kid"] = testKeyID
	s, err := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
