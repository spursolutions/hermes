package ginmw

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/spursolutions/hermes/tenancy"
	"github.com/spursolutions/hermes/usercontext"
)

// UserContext returns middleware that verifies the signed user context
// (usercontext.Header) for the tenant Tenant resolved, and puts the user's
// claims on the request (usercontext.FromContext). It must run after Tenant.
//
// It takes the same options as Tenant. The error handler receives
// usercontext.ErrMissing, a usercontext.ErrInvalid match, or
// tenancy.ErrMissing when Tenant did not run; by default all are answered
// 401 without detail, so a caller learns nothing about why a token failed.
//
// UserContext panics if verifier is nil: every request would fail.
func UserContext(verifier *usercontext.Verifier, opts ...Option) gin.HandlerFunc {
	if verifier == nil {
		panic("ginmw.UserContext: nil verifier")
	}
	cfg := config{onError: defaultUserContextErrorHandler}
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
		token := c.GetHeader(usercontext.Header)
		if token == "" {
			cfg.onError(c, usercontext.ErrMissing)
			c.Abort()
			return
		}
		user, err := verifier.Verify(token, tenantID)
		if err != nil {
			cfg.onError(c, err)
			c.Abort()
			return
		}
		c.Request = c.Request.WithContext(usercontext.WithUser(c.Request.Context(), user))
		c.Next()
	}
}

func defaultUserContextErrorHandler(c *gin.Context, _ error) {
	c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
}
