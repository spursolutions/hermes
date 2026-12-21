package ginmw

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/spursolutions/hermes/tenancy"
)

func productProbe(c *gin.Context) {
	p, ok := tenancy.ProductFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no product in context"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"product": p, "gin_product": c.GetString(ProductContextKey)})
}

func serveTenant(r *gin.Engine, header string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	if header != "" {
		req.Header.Set(tenancy.HeaderName, header)
	}
	r.ServeHTTP(w, req)
	return w
}

func productCatalog(t *testing.T) *tenancy.Catalog {
	t.Helper()
	c, err := tenancy.NewCatalogWithProducts(
		map[string]string{"acme": "db_acme", "globex": "db_globex"},
		map[string]tenancy.Product{"acme": "retail", "globex": "wholesale"},
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// productRouter runs Tenant then Product, as services wire them.
func productRouter(c *tenancy.Catalog, opts ...Option) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Tenant(c), Product(c, opts...))
	r.GET("/probe", productProbe)
	return r
}

func TestProduct(t *testing.T) {
	r := productRouter(productCatalog(t))

	tests := []struct {
		name     string
		header   string
		wantCode int
		wantBody string
	}{
		{name: "tenant with product", header: "acme|u1", wantCode: http.StatusOK,
			wantBody: `{"gin_product":"retail","product":"retail"}`},
		{name: "service call, tenant only", header: "GLOBEX", wantCode: http.StatusOK,
			wantBody: `{"gin_product":"wholesale","product":"wholesale"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := serveTenant(r, tt.header)
			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.wantCode, w.Body)
			}
			if w.Body.String() != tt.wantBody {
				t.Fatalf("body = %s, want %s", w.Body, tt.wantBody)
			}
		})
	}
}

// Product needs Tenant before it: without a tenant on the context it fails
// closed with the tenant routing error.
func TestProduct_WithoutTenantOnContext(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Product(productCatalog(t)))
	r.GET("/probe", productProbe)

	if w := serveTenant(r, "acme"); w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body)
	}
}

// A tenant that the catalog knows but that has no product can only happen
// when two catalogs are wired; it is a server fault.
func TestProduct_TenantWithoutProduct(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var got error
	r := gin.New()
	r.Use(Tenant(tenancy.NewCatalog(map[string]string{"initech": "db"})), Product(productCatalog(t),
		WithErrorHandler(func(c *gin.Context, err error) {
			got = err
			c.Status(http.StatusTeapot)
		})))
	r.GET("/probe", productProbe)

	if w := serveTenant(r, "initech"); w.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want custom handler's 418", w.Code)
	}
	var missing *tenancy.NoProductError
	if !errors.As(got, &missing) || missing.TenantID != "initech" {
		t.Fatalf("handler got %v, want *NoProductError for initech", got)
	}
}

func TestProduct_WithOnResolved(t *testing.T) {
	var resolved string
	r := productRouter(productCatalog(t), WithOnResolved(func(_ *gin.Context, p string) { resolved = p }))

	if w := serveTenant(r, "globex"); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if resolved != "wholesale" {
		t.Fatalf("hook got %q, want wholesale", resolved)
	}
}

func TestProduct_PanicsOnWiringMistakes(t *testing.T) {
	for name, build := range map[string]func(){
		"nil catalog":              func() { Product(nil) },
		"catalog without products": func() { Product(tenancy.NewCatalog(map[string]string{"acme": "db"})) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected a panic at setup")
				}
			}()
			build()
		})
	}
}
