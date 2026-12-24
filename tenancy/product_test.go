package tenancy

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
)

const (
	retail    Product = "retail"
	wholesale Product = "wholesale"
)

func TestLoadCatalog_RequireProducts(t *testing.T) {
	env := []string{
		"tenant_acme=db_acme",
		"product_acme=Wholesale",
		"tenant_globex=db_globex",
		"product_globex= retail ",
		"PATH=/usr/bin",
	}
	c, err := loadCatalog(env, RequireProducts(retail, wholesale))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for tenant, want := range map[string]Product{"acme": wholesale, "GLOBEX": retail} {
		if got, ok := c.ProductFor(tenant); !ok || got != want {
			t.Errorf("ProductFor(%q) = %q, %v; want %q", tenant, got, ok, want)
		}
	}
	if _, ok := c.ProductFor("initech"); ok {
		t.Error("an unregistered tenant must have no product")
	}
}

// A resolved product must equal the service's own constant, whatever case
// the constant or the configuration uses.
func TestLoadCatalog_RequireProducts_ReturnsTheKnownConstant(t *testing.T) {
	const mixed Product = "Retail"
	c, err := loadCatalog([]string{"tenant_acme=db", "product_acme=RETAIL"}, RequireProducts(mixed))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, _ := c.ProductFor("acme"); got != mixed {
		t.Errorf("ProductFor = %q, want the constant %q", got, mixed)
	}
}

func TestLoadCatalog_RequireProducts_Errors(t *testing.T) {
	tests := map[string]struct {
		env   []string
		known []Product
		want  string
	}{
		"tenant without product": {[]string{"tenant_acme=db", "tenant_globex=db2", "product_acme=retail"}, []Product{retail}, `tenant "globex" has no product_globex`},
		"malformed product key":  {[]string{"tenant_acme=db", "product_Acme=retail"}, []Product{retail}, `tenant "acme" has no product_acme`},
		"unknown product":        {[]string{"tenant_acme=db", "product_acme=other"}, []Product{retail, wholesale}, `tenant "acme" has unknown product "other"`},
		"empty product":          {[]string{"tenant_acme=db", "product_acme= "}, []Product{retail}, `tenant "acme" has no product_acme`},
		"no known products":      {[]string{"tenant_acme=db", "product_acme=retail"}, nil, "no known products given"},
		"case-only duplicates":   {[]string{"tenant_acme=db", "product_acme=retail"}, []Product{"Retail", "retail"}, "differ only in case"},
		"empty catalog":          {[]string{"product_acme=retail"}, []Product{retail}, "tenant catalog is empty"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := loadCatalog(tc.env, RequireProducts(tc.known...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// A product key that names no tenant can't affect a request, so it must not
// stop every service that shares the catalog; it is reported instead.
func TestLoadCatalog_RequireProducts_WarnsAboutStrayKeys(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	c, err := loadCatalog([]string{
		"tenant_acme=db", "product_acme=retail",
		"product_gone=retail",                    // the tenant was removed
		"tenant_blank= ", "product_blank=retail", // the tenant is skipped: no database
		"product_Acme=wholesale", // malformed
	}, RequireProducts(retail, wholesale))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, _ := c.ProductFor("acme"); got != retail {
		t.Errorf("ProductFor(acme) = %q, want retail", got)
	}
	for _, id := range []string{"gone", "blank"} {
		if _, ok := c.ProductFor(id); ok || c.Has(id) {
			t.Errorf("%s must not be in the catalog", id)
		}
	}
	for _, key := range []string{"product_gone", "product_blank", "product_Acme"} {
		if !strings.Contains(logged.String(), "env_key="+key) {
			t.Errorf("no warning about %s in:\n%s", key, &logged)
		}
	}
}

// Without RequireProducts, product keys are ignored, so a service that
// doesn't use products keeps working with a ConfigMap that has them.
func TestLoadCatalog_ProductsIgnoredUnlessRequired(t *testing.T) {
	c, err := loadCatalog([]string{"tenant_acme=db", "product_acme=anything", "product_ghost=retail"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := c.ProductFor("acme"); ok {
		t.Error("ProductFor must report no product when products were not required")
	}
	if db, _ := c.DatabaseFor("acme"); db != "db" {
		t.Errorf("DatabaseFor = %q, want db", db)
	}
}

func TestNewCatalogWithProducts(t *testing.T) {
	c, err := NewCatalogWithProducts(map[string]string{"Acme": "db"}, map[string]Product{"ACME": retail})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, ok := c.ProductFor("acme"); !ok || got != retail {
		t.Errorf("ProductFor = %q, %v; want retail", got, ok)
	}

	bad := map[string]map[string]Product{
		"tenant without product": nil,
		"product without tenant": {"acme": retail, "globex": retail},
		"empty product":          {"acme": ""},
	}
	for name, products := range bad {
		if _, err := NewCatalogWithProducts(map[string]string{"acme": "db"}, products); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// Tenant ids match regardless of case, so two that differ only in case would
// leave the choice between their entries to map order.
func TestNewCatalogWithProducts_RefusesIDsThatDifferOnlyInCase(t *testing.T) {
	if _, err := NewCatalogWithProducts(map[string]string{"acme": "db"},
		map[string]Product{"acme": retail, "ACME": wholesale}); err == nil {
		t.Error("products: want an error")
	}
	if _, err := NewCatalogWithProducts(map[string]string{"acme": "db1", "ACME": "db2"},
		map[string]Product{"acme": retail}); err == nil {
		t.Error("databases: want an error")
	}
}

func TestProductContext(t *testing.T) {
	ctx := WithProduct(context.Background(), retail)
	if p, ok := ProductFromContext(ctx); !ok || p != retail {
		t.Fatalf("ProductFromContext = %q, %v; want retail", p, ok)
	}
	if _, ok := ProductFromContext(context.Background()); ok {
		t.Error("expected no product on a bare context")
	}
	if _, ok := ProductFromContext(WithProduct(context.Background(), "")); ok {
		t.Error("an empty product must count as absent")
	}
}
