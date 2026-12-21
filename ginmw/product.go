package ginmw

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/spursolutions/hermes/tenancy"
)

// ProductContextKey is the Gin context key under which the resolved product
// is exposed for handlers and logging. Code that only sees context.Context
// should use tenancy.ProductFromContext instead.
const ProductContextKey = "product"

// Product returns middleware that puts the tenant's product on the request,
// read from the catalog for the tenant that Tenant resolved. It must run
// after Tenant. The product is a fact of the tenant, so it never comes from
// the caller, and every request of a tenant, from any caller, gets the same
// product.
//
// It takes the same options as Tenant. The error handler receives
// tenancy.ErrMissing when no tenant is on the context (Product wired before
// Tenant) or a tenancy.ErrNoProduct match; both are server faults and are
// answered 500 by default. A ResolvedHook receives the product.
//
// On success the product is attached to the request's context.Context
// (tenancy.ProductFromContext) and set on the Gin context under
// ProductContextKey.
//
// Product panics if catalog is nil or carries no products (it was loaded
// without tenancy.RequireProducts): both would fail every request.
func Product(catalog *tenancy.Catalog, opts ...Option) gin.HandlerFunc {
	if catalog == nil {
		panic("ginmw.Product: nil catalog")
	}
	if !catalog.HasProducts() {
		panic("ginmw.Product: catalog has no products; load it with tenancy.RequireProducts")
	}
	cfg := config{onError: defaultProductErrorHandler}
	for _, o := range opts {
		o(&cfg)
	}

	return func(c *gin.Context) {
		tenantID, ok := tenancy.IDFromContext(c.Request.Context())
		if !ok {
			cfg.onError(c, tenancy.ErrMissing)
			c.Abort()
			return
		}
		p, ok := catalog.ProductFor(tenantID)
		if !ok {
			cfg.onError(c, tenancy.NoProduct(tenantID))
			c.Abort()
			return
		}

		c.Set(ProductContextKey, string(p))
		c.Request = c.Request.WithContext(tenancy.WithProduct(c.Request.Context(), p))

		if cfg.onResolved != nil {
			cfg.onResolved(c, string(p))
		}

		c.Next()
	}
}

// defaultProductErrorHandler answers 500: a request reaching Product has
// passed Tenant, so a missing tenant or product is a wiring or catalog fault.
func defaultProductErrorHandler(c *gin.Context, _ error) {
	c.JSON(http.StatusInternalServerError, gin.H{"error": "tenant product is not configured"})
}
