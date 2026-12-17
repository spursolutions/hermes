package tenancy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Product names the product a request acts for, when tenants of different
// products keep their data in databases with different schemas. Hermes does
// not define the products: each service passes the ones it accepts to
// ParseProductCatalog or LoadProductCatalogFromEnv.
type Product string

// ConsumerHeader is the default gateway-injected request header naming the
// authenticated client (the gateway "consumer"). When each product signs in
// as its own client, the client decides the product.
const ConsumerHeader = "X-Consumer-Username"

// ProductEnvVar holds the consumer -> product map as comma-separated
// consumer=product pairs, e.g. "web=retail,partner=wholesale".
const ProductEnvVar = "CONSUMER_PRODUCTS"

// ErrNoConsumer indicates that no consumer was present on the request,
// i.e. it did not come through the gateway's authentication.
var ErrNoConsumer = errors.New("consumer identity is required")

// ErrUnknownConsumer indicates that the request's consumer is not mapped to
// a product. Errors for a specific consumer are *UnknownConsumerError and
// match ErrUnknownConsumer via errors.Is.
var ErrUnknownConsumer = errors.New("consumer is not mapped to a product")

// UnknownConsumerError names the consumer that failed product lookup.
type UnknownConsumerError struct {
	Consumer string
}

func (e *UnknownConsumerError) Error() string {
	return fmt.Sprintf("consumer %q is not mapped to a product", e.Consumer)
}

// Is makes errors.Is(err, ErrUnknownConsumer) true for any *UnknownConsumerError.
func (e *UnknownConsumerError) Is(target error) bool { return target == ErrUnknownConsumer }

// UnknownConsumer returns the error for a consumer that is not in the product catalog.
func UnknownConsumer(consumer string) error {
	return &UnknownConsumerError{Consumer: consumer}
}

// ProductCatalog maps a gateway consumer name to the product it acts for.
// Consumer names are matched exactly, as the gateway sends them. It is
// immutable once built and safe for concurrent use.
type ProductCatalog struct {
	products map[string]Product
}

// ParseProductCatalog reads "consumer=product,consumer=product". A product
// name in s matches one of known regardless of case, and the catalog stores
// that known value exactly as given, so a resolved product always equals the
// service's own constant. A consumer may appear once. At least one known
// product is required, so a typo in the configuration fails here instead of
// mapping a consumer to a product the service does not handle.
func ParseProductCatalog(s string, known ...Product) (*ProductCatalog, error) {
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

	products := make(map[string]Product)
	for _, pair := range strings.Split(s, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		consumer, value, ok := strings.Cut(pair, "=")
		consumer = strings.TrimSpace(consumer)
		if !ok || consumer == "" {
			return nil, fmt.Errorf("%q is not consumer=product", pair)
		}
		p, ok := allowed[strings.ToLower(strings.TrimSpace(value))]
		if !ok {
			return nil, fmt.Errorf("consumer %q maps to unknown product %q (want one of %v)", consumer, value, known)
		}
		if _, dup := products[consumer]; dup {
			return nil, fmt.Errorf("consumer %q is listed twice", consumer)
		}
		products[consumer] = p
	}
	return &ProductCatalog{products: products}, nil
}

// LoadProductCatalogFromEnv loads the product catalog from CONSUMER_PRODUCTS,
// accepting only the known products. An empty catalog is an error, like an
// empty tenant catalog: a service with no consumers would reject every request.
func LoadProductCatalogFromEnv(known ...Product) (*ProductCatalog, error) {
	c, err := ParseProductCatalog(os.Getenv(ProductEnvVar), known...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ProductEnvVar, err)
	}
	if c.Size() == 0 {
		return nil, fmt.Errorf("product catalog is empty: %s maps no consumers", ProductEnvVar)
	}
	return c, nil
}

// ProductFor returns the product of a consumer, or false if it is not mapped.
func (c *ProductCatalog) ProductFor(consumer string) (Product, bool) {
	if c == nil {
		return "", false
	}
	p, ok := c.products[consumer]
	return p, ok
}

// Resolve returns the product for a consumer header value: ErrNoConsumer
// when it is empty, an UnknownConsumer error when it is not mapped.
func (c *ProductCatalog) Resolve(consumer string) (Product, error) {
	consumer = strings.TrimSpace(consumer)
	if consumer == "" {
		return "", ErrNoConsumer
	}
	p, ok := c.ProductFor(consumer)
	if !ok {
		return "", UnknownConsumer(consumer)
	}
	return p, nil
}

// Size reports how many consumers are mapped.
func (c *ProductCatalog) Size() int {
	if c == nil {
		return 0
	}
	return len(c.products)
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
