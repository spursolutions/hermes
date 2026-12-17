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

func serveConsumer(r *gin.Engine, consumer string) *httptest.ResponseRecorder {
	return serveConsumerHeader(r, tenancy.ConsumerHeader, consumer)
}

func serveConsumerHeader(r *gin.Engine, header, consumer string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	if consumer != "" {
		req.Header.Set(header, consumer)
	}
	r.ServeHTTP(w, req)
	return w
}

func productCatalog(t *testing.T) *tenancy.ProductCatalog {
	t.Helper()
	c, err := tenancy.ParseProductCatalog("web=retail,partner=wholesale", "retail", "wholesale")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestProduct(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(Product(productCatalog(t)))
	r.GET("/probe", productProbe)

	tests := []struct {
		name     string
		consumer string
		wantCode int
		wantBody string
	}{
		{name: "web consumer", consumer: "web", wantCode: http.StatusOK,
			wantBody: `{"gin_product":"retail","product":"retail"}`},
		{name: "partner consumer", consumer: "partner", wantCode: http.StatusOK,
			wantBody: `{"gin_product":"wholesale","product":"wholesale"}`},
		{name: "missing consumer rejected", consumer: "", wantCode: http.StatusUnauthorized,
			wantBody: `{"error":"consumer identity is required"}`},
		{name: "unmapped consumer rejected", consumer: "other", wantCode: http.StatusForbidden,
			wantBody: `{"error":"consumer \"other\" is not mapped to a product"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := serveConsumer(r, tt.consumer)
			if w.Code != tt.wantCode {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.wantCode, w.Body)
			}
			if w.Body.String() != tt.wantBody {
				t.Fatalf("body = %s, want %s", w.Body, tt.wantBody)
			}
		})
	}
}

func TestProduct_WithErrorHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var got error

	r := gin.New()
	r.Use(Product(productCatalog(t), WithErrorHandler(func(c *gin.Context, err error) {
		got = err
		c.Status(http.StatusTeapot)
	})))
	r.GET("/probe", productProbe)

	if w := serveConsumer(r, "other"); w.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want custom handler's 418", w.Code)
	}
	var unknown *tenancy.UnknownConsumerError
	if !errors.As(got, &unknown) || unknown.Consumer != "other" {
		t.Fatalf("handler got %v, want *UnknownConsumerError for other", got)
	}
}

func TestProduct_WithOnResolved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var resolved string

	r := gin.New()
	r.Use(Product(productCatalog(t), WithOnResolved(func(_ *gin.Context, p string) { resolved = p })))
	r.GET("/probe", productProbe)

	if w := serveConsumer(r, "partner"); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if resolved != "wholesale" {
		t.Fatalf("hook got %q, want wholesale", resolved)
	}

	resolved = ""
	serveConsumer(r, "other")
	if resolved != "" {
		t.Fatal("hook must not run for rejected requests")
	}
}

func TestProduct_PanicsOnWiringMistakes(t *testing.T) {
	for name, build := range map[string]func(){
		"nil catalog":  func() { Product(nil) },
		"empty header": func() { Product(productCatalog(t), WithConsumerHeader(" ")) },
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

func TestProduct_WithConsumerHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(Product(productCatalog(t), WithConsumerHeader("X-Client-Name")))
	r.GET("/probe", productProbe)

	if w := serveConsumerHeader(r, "X-Client-Name", "web"); w.Code != http.StatusOK {
		t.Fatalf("custom header: status = %d, want 200 (body %s)", w.Code, w.Body)
	}
	if w := serveConsumer(r, "web"); w.Code != http.StatusUnauthorized {
		t.Fatalf("default header must be ignored: status = %d, want 401", w.Code)
	}
}
