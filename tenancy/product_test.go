package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	retail    Product = "retail"
	wholesale Product = "wholesale"
)

func TestParseProductCatalog(t *testing.T) {
	c, err := ParseProductCatalog(" web=retail, partner= Wholesale ,", retail, wholesale)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for consumer, want := range map[string]Product{"web": retail, "partner": wholesale} {
		if got, ok := c.ProductFor(consumer); !ok || got != want {
			t.Errorf("ProductFor(%q) = %q, %v; want %q", consumer, got, ok, want)
		}
	}
	if c.Size() != 2 {
		t.Errorf("Size() = %d, want 2", c.Size())
	}
	if _, ok := c.ProductFor("WEB"); ok {
		t.Error("consumer names must match exactly, not case-insensitively")
	}
}

// A resolved product must equal the service's own constant, whatever case
// the constant or the configuration uses.
func TestParseProductCatalog_ReturnsTheKnownConstant(t *testing.T) {
	const mixed Product = "Retail"
	c, err := ParseProductCatalog("web=RETAIL,app=retail", mixed)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, consumer := range []string{"web", "app"} {
		if got, _ := c.ProductFor(consumer); got != mixed {
			t.Errorf("ProductFor(%q) = %q, want the constant %q", consumer, got, mixed)
		}
	}

	if _, err := ParseProductCatalog("web=retail", "Retail", "retail"); err == nil ||
		!strings.Contains(err.Error(), "differ only in case") {
		t.Errorf("case-only duplicate known products: error = %v", err)
	}
}

func TestParseProductCatalog_Errors(t *testing.T) {
	tests := map[string]string{
		"web":                   `"web" is not consumer=product`,
		"=retail":               `"=retail" is not consumer=product`,
		"web=other":             `unknown product "other"`,
		"web=retail,web=retail": `"web" is listed twice`,
	}
	for in, want := range tests {
		_, err := ParseProductCatalog(in, retail)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseProductCatalog(%q) error = %v, want it to contain %q", in, err, want)
		}
	}

	if _, err := ParseProductCatalog("web=retail"); err == nil || !strings.Contains(err.Error(), "no known products") {
		t.Errorf("no known products: error = %v", err)
	}
}

func TestLoadProductCatalogFromEnv(t *testing.T) {
	t.Setenv(ProductEnvVar, "web=retail,partner=wholesale")
	c, err := LoadProductCatalogFromEnv(retail, wholesale)
	if err != nil || c.Size() != 2 {
		t.Fatalf("LoadProductCatalogFromEnv() = %v, %v; want 2 consumers", c.Size(), err)
	}

	t.Setenv(ProductEnvVar, "")
	if _, err := LoadProductCatalogFromEnv(retail); err == nil || !strings.Contains(err.Error(), "product catalog is empty") {
		t.Errorf("empty env: error = %v", err)
	}

	t.Setenv(ProductEnvVar, "web=other")
	if _, err := LoadProductCatalogFromEnv(retail); err == nil || !strings.Contains(err.Error(), ProductEnvVar+": ") {
		t.Errorf("bad value: error = %v, want it prefixed with %s", err, ProductEnvVar)
	}
}

func TestProductCatalog_Resolve(t *testing.T) {
	c, _ := ParseProductCatalog("web=retail", retail)

	if p, err := c.Resolve(" web "); err != nil || p != retail {
		t.Errorf("Resolve(web) = %q, %v; want retail", p, err)
	}
	if _, err := c.Resolve(""); !errors.Is(err, ErrNoConsumer) {
		t.Errorf("Resolve(\"\") error = %v, want ErrNoConsumer", err)
	}
	_, err := c.Resolve("other")
	if !errors.Is(err, ErrUnknownConsumer) {
		t.Errorf("Resolve(other) error = %v, want ErrUnknownConsumer", err)
	}
	if !errors.Is(fmt.Errorf("wrapped: %w", err), ErrUnknownConsumer) {
		t.Error("a wrapped UnknownConsumer error must still match ErrUnknownConsumer")
	}
	if err.Error() != `consumer "other" is not mapped to a product` {
		t.Errorf("Error() = %q", err.Error())
	}

	var nilCatalog *ProductCatalog
	if _, err := nilCatalog.Resolve("web"); !errors.Is(err, ErrUnknownConsumer) {
		t.Errorf("nil catalog: error = %v, want ErrUnknownConsumer", err)
	}
}

func TestProductContext(t *testing.T) {
	if _, ok := ProductFromContext(context.Background()); ok {
		t.Error("empty context must carry no product")
	}
	ctx := WithProduct(context.Background(), retail)
	if p, ok := ProductFromContext(ctx); !ok || p != retail {
		t.Errorf("ProductFromContext = %q, %v; want retail", p, ok)
	}
}

func TestConsumerErrors_NotTenantRoutingErrors(t *testing.T) {
	// Consumer errors are authentication failures, not tenant routing
	// failures: ClientMessage (mapped to 400 by services) must not claim them.
	for _, err := range []error{ErrNoConsumer, UnknownConsumer("x")} {
		if _, ok := ClientMessage(err); ok {
			t.Errorf("ClientMessage(%v) claimed a consumer error", err)
		}
	}
}
