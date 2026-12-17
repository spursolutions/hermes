package ginmw

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/spursolutions/hermes/tenancy"
)

// ProductContextKey is the Gin context key under which the resolved product
// is exposed for handlers and logging. Code that only sees context.Context
// should use tenancy.ProductFromContext instead.
const ProductContextKey = "product"

// WithConsumerHeader makes Product read the consumer from the named header
// instead of tenancy.ConsumerHeader. It has no effect on Tenant.
func WithConsumerHeader(name string) Option {
	return func(c *config) { c.consumerHeader = name }
}

// Product returns middleware that establishes the request's product from the
// gateway-injected consumer header (tenancy.ConsumerHeader unless
// WithConsumerHeader says otherwise). A request with no consumer, or whose
// consumer is not in the catalog, is rejected before any handler runs, so
// downstream code can assume a product is present and never has to guess
// one.
//
// It takes the same options as Tenant. The error handler receives
// tenancy.ErrNoConsumer or a tenancy.ErrUnknownConsumer match; by default
// they are answered 401 and 403. A ResolvedHook receives the product.
//
// On success the product is attached to the request's context.Context
// (tenancy.ProductFromContext) and set on the Gin context under
// ProductContextKey.
//
// Product panics if catalog is nil or the consumer header is empty: both
// are wiring mistakes that would otherwise reject every request at runtime.
func Product(catalog *tenancy.ProductCatalog, opts ...Option) gin.HandlerFunc {
	if catalog == nil {
		panic("ginmw.Product: nil product catalog")
	}
	cfg := config{onError: defaultProductErrorHandler, consumerHeader: tenancy.ConsumerHeader}
	for _, o := range opts {
		o(&cfg)
	}
	if strings.TrimSpace(cfg.consumerHeader) == "" {
		panic("ginmw.Product: empty consumer header name")
	}

	return func(c *gin.Context) {
		p, err := catalog.Resolve(c.GetHeader(cfg.consumerHeader))
		if err != nil {
			cfg.onError(c, err)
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

func defaultProductErrorHandler(c *gin.Context, err error) {
	status := http.StatusForbidden
	if errors.Is(err, tenancy.ErrNoConsumer) {
		status = http.StatusUnauthorized
	}
	c.JSON(status, gin.H{"error": err.Error()})
}
