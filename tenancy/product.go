package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// Product names the product a tenant runs on, when tenants of different
// products keep their data in databases with different schemas. A tenant's
// database has one product's schema, so the product is a fact of the tenant
// and is read from the tenant catalog, never from the caller. Hermes does
// not define the products: each service passes the ones it knows to
// RequireProducts.
type Product string

// ProductEnvPrefix is the prefix of the env vars that give each tenant's
// product: "product_<tenantID>=<product>", next to "tenant_<tenantID>".
const ProductEnvPrefix = "product_"

// CatalogOption customizes LoadCatalogFromEnv.
type CatalogOption func(*catalogConfig)

type catalogConfig struct {
	requireProducts bool
	known           []Product
}

// RequireProducts makes the catalog load each tenant's product from
// "product_<tenantID>" and fail unless every tenant has exactly one of the
// known products. Product names match the known ones regardless of case, and
// a resolved product equals the service's own constant. Pass every product
// the deployment may hold, not only the ones the service supports, so a
// shared catalog never fails startup; refuse unsupported ones per request. A
// product whose tenant is not in the catalog is logged and ignored.
func RequireProducts(known ...Product) CatalogOption {
	return func(c *catalogConfig) {
		c.requireProducts = true
		c.known = known
	}
}

// NewCatalogWithProducts returns a Catalog with each tenant's database and
// product. Every tenant needs a non-empty product and every product a
// tenant, and tenant IDs must differ in more than case.
func NewCatalogWithProducts(dbs map[string]string, products map[string]Product) (*Catalog, error) {
	c := NewCatalog(dbs)
	if c.Size() != len(dbs) {
		return nil, errors.New("tenant IDs differ only in case or spaces")
	}
	normalized := make(map[string]Product, len(products))
	for tenantID, p := range products {
		id := Normalize(tenantID)
		if !c.Has(id) {
			return nil, fmt.Errorf("product for %q has no tenant", id)
		}
		if strings.TrimSpace(string(p)) == "" {
			return nil, fmt.Errorf("tenant %q has an empty product", id)
		}
		if _, dup := normalized[id]; dup {
			return nil, fmt.Errorf("tenant %q has two products", id)
		}
		normalized[id] = p
	}
	for id := range c.dbs {
		if _, ok := normalized[id]; !ok {
			return nil, fmt.Errorf("tenant %q has no product", id)
		}
	}
	c.products = normalized
	return c, nil
}

// ProductFor returns the tenant's product, or false if the tenant is not
// registered or the catalog was loaded without products.
func (c *Catalog) ProductFor(tenantID string) (Product, bool) {
	if c == nil {
		return "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.products[Normalize(tenantID)]
	return p, ok
}

// loadProducts gives every tenant in c its product, read from the
// "product_<tenantID>" keys and checked against the known products. It is
// for a catalog that is still being built: c is not locked.
func (c *Catalog) loadProducts(environ []string, known []Product) error {
	allowed, err := knownProducts(known)
	if err != nil {
		return err
	}

	raw := make(map[string]string)
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		tenantID, ok := idFromEnvKey(key, ProductEnvPrefix)
		if !ok {
			if strings.HasPrefix(key, ProductEnvPrefix) {
				slog.Warn("ignoring malformed tenant product env var", "env_key", key)
			}
			continue
		}
		if !c.Has(tenantID) {
			slog.Warn("ignoring product of a tenant that is not in the catalog", "env_key", key)
			continue
		}
		raw[tenantID] = strings.TrimSpace(value)
	}

	products := make(map[string]Product, len(raw))
	for _, tenantID := range c.IDs() {
		value := raw[tenantID]
		if value == "" {
			return fmt.Errorf("tenant %q has no %s%s", tenantID, ProductEnvPrefix, tenantID)
		}
		p, ok := allowed[strings.ToLower(value)]
		if !ok {
			return fmt.Errorf("tenant %q has unknown product %q (want one of %v)", tenantID, value, known)
		}
		products[tenantID] = p
	}
	c.products = products
	return nil
}

// knownProducts maps each known product's lower-case name to the product.
func knownProducts(known []Product) (map[string]Product, error) {
	if len(known) == 0 {
		return nil, errors.New("no known products given")
	}
	allowed := make(map[string]Product, len(known))
	for _, p := range known {
		key := strings.ToLower(string(p))
		if prev, dup := allowed[key]; dup && prev != p {
			return nil, fmt.Errorf("known products %q and %q differ only in case", prev, p)
		}
		allowed[key] = p
	}
	return allowed, nil
}

type productKey struct{}

// WithProduct returns a copy of ctx that carries the given product.
func WithProduct(ctx context.Context, p Product) context.Context {
	return context.WithValue(ctx, productKey{}, p)
}

// ProductFromContext returns the product stored in ctx and whether one was
// present. Callers that need it should fail closed when it is missing,
// never assume a default product.
func ProductFromContext(ctx context.Context) (Product, bool) {
	if ctx == nil {
		return "", false
	}
	p, ok := ctx.Value(productKey{}).(Product)
	return p, ok && p != ""
}
