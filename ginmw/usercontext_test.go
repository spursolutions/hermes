package ginmw

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/spursolutions/hermes/tenancy"
	"github.com/spursolutions/hermes/usercontext"
)

func userContextPair(t *testing.T) (*usercontext.Signer, *usercontext.Verifier) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := usercontext.NewSigner("orchestrator", "k1", priv, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	v, err := usercontext.NewVerifier("orchestrator", "orders", map[string]ed25519.PublicKey{"k1": pub})
	if err != nil {
		t.Fatal(err)
	}
	return s, v
}

func userRouter(c *tenancy.Catalog, v *usercontext.Verifier, opts ...Option) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Tenant(c), UserContext(v, opts...))
	r.GET("/probe", func(c *gin.Context) {
		u, ok := usercontext.FromContext(c.Request.Context())
		if !ok {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Data(http.StatusOK, "application/json", u)
	})
	return r
}

func serveUser(r *gin.Engine, tenantHeader, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set(tenancy.HeaderName, tenantHeader)
	if token != "" {
		req.Header.Set(usercontext.Header, token)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestUserContext(t *testing.T) {
	s, v := userContextPair(t)
	catalog := tenancy.NewCatalog(map[string]string{"acme": "db_acme", "globex": "db_globex"})
	r := userRouter(catalog, v)
	user := json.RawMessage(`{"sub":"u-1"}`)

	good, _ := s.Sign("orders", "acme", user)
	otherTenant, _ := s.Sign("orders", "globex", user)

	tests := []struct {
		name, header, token string
		want                int
	}{
		{"valid", "acme", good, http.StatusOK},
		{"missing", "acme", "", http.StatusUnauthorized},
		{"signed for another tenant", "acme", otherTenant, http.StatusUnauthorized},
		{"garbage", "acme", "x.y.z", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := serveUser(r, tt.header, tt.token)
			if w.Code != tt.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.want, w.Body)
			}
			if tt.want == http.StatusOK && w.Body.String() != string(user) {
				t.Fatalf("user = %s, want %s", w.Body, user)
			}
		})
	}
}

func TestUserContext_WithErrorHandler(t *testing.T) {
	_, v := userContextPair(t)
	var got error
	r := userRouter(tenancy.NewCatalog(map[string]string{"acme": "db"}), v, WithErrorHandler(func(c *gin.Context, err error) {
		got = err
		c.Status(http.StatusTeapot)
	}))
	if w := serveUser(r, "acme", ""); w.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want 418", w.Code)
	}
	if !errors.Is(got, usercontext.ErrMissing) {
		t.Fatalf("handler got %v, want ErrMissing", got)
	}
}

func TestUserContext_PanicsOnNilVerifier(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic at setup")
		}
	}()
	UserContext(nil)
}
