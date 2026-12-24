# Hermes

Shared multi-tenancy for Go services: one shared app, one SQL Server database per tenant.

| Package | What it does | Depends on |
|---|---|---|
| `tenancy` | Tenant catalog, tenant ID on `context.Context`, header parsing, routing errors; each tenant's product and product on `context.Context` | stdlib only |
| `sqlpool` | Lazily-opened per-tenant `*sqlx.DB` pools with idle eviction; `TENANT_POOL_*` config | `tenancy`, sqlx, mssql |
| `ginmw` | Gin middleware that resolves and validates the tenant (and, optionally, its product) on every request | `tenancy`, gin |

Hermes answers which tenant a request is for, which product that tenant runs on and where its
data is. It doesn't know the user: who is behind a call between our services comes from
[usercontext](https://github.com/spursolutions/usercontext). Neither module depends on the other.

For example, when Tetris asks assignment-api to assign staff to an order, Hermes reads the tenant,
finds its product and opens its database; `usercontext` verifies which user Tetris acts for.

## Installing

```sh
go get github.com/spursolutions/hermes@latest
```

## Plugging it into a service

```go
catalog, err := tenancy.LoadCatalogFromEnv()   // tenant_<id>=<database> env vars
poolOpts, err := sqlpool.OptionsFromEnv()      // TENANT_POOL_* with defaults + validation

pool := sqlpool.New(catalog, sqlpool.BaseConnString(sharedConnStr), poolOpts)
pool.StartJanitor(ctx)
defer pool.Close()

api.Use(ginmw.Tenant(catalog, ginmw.WithErrorHandler(apperror.Respond)))
```

Repositories take a `sqlpool.DBProvider` and call `db.DB(ctx)` per query. In tests use
`sqlpool.Static(db)` and `tenancy.WithID(ctx, "acme")`.

## Products

When tenants of different products keep their data in databases with different schemas, a
service needs to know which product a tenant runs on. A tenant's database has one product's
schema, so the product is a fact of the tenant: it sits in the tenant catalog next to the
database, as `product_<tenantID>=<product>` beside `tenant_<tenantID>=<database>`, and is
resolved from the tenant on every request, whoever the caller is. Hermes defines no products:
each service passes the ones the deployment may hold.

```go
const (
    Retail    tenancy.Product = "retail"
    Wholesale tenancy.Product = "wholesale"
)

// tenant_acme=AcmeDB, product_acme=retail
catalog, err := tenancy.LoadCatalogFromEnv(tenancy.RequireProducts(Retail, Wholesale))

api.Use(ginmw.Tenant(catalog, ginmw.WithErrorHandler(apperror.Respond)))
api.Use(ginmw.Product(catalog)) // after Tenant

p, ok := tenancy.ProductFromContext(ctx) // equals Retail or Wholesale exactly
```

- With `RequireProducts`, a tenant without a product, a product without a tenant, or a product
  not passed to `RequireProducts` fails startup. Pass every product the shared catalog may
  hold, not only the ones the service serves, so another product's tenant can't stop it.
- Without `RequireProducts`, `product_` keys are ignored, so services that don't use products
  keep working with a catalog that has them.
- Product names match the known products regardless of case, and a resolved product is always
  the known value exactly as the service declared it.
- `ginmw.Product` must run after `ginmw.Tenant`. It panics at setup on a nil catalog or one
  without products. A request without a tenant on its context (`tenancy.ErrMissing`) or whose
  tenant has no product (`tenancy.ErrNoProduct`) is a server fault: 500 unless you pass
  `WithErrorHandler`.
- Services without Gin call `catalog.ProductFor(tenantID)` and `tenancy.WithProduct`
  themselves.
- What a service does with a product it doesn't serve (for example a 501) is the service's
  decision, not Hermes'.

## Errors

`sqlpool.Pool.DB` and `ginmw.Tenant` return `tenancy.ErrMissing` or a `tenancy.ErrUnknown`
match. They carry no HTTP status; map them in your service's error responder:

```go
if msg, ok := tenancy.ClientMessage(err); ok {
    c.JSON(http.StatusBadRequest, ErrorResponse{Error: msg})
    return
}
```

`ClientMessage` sees through `fmt.Errorf("...: %w", err)` wrapping, so errors bubbling up
from repositories still render as 400s.

`tenancy.ErrNoProduct` is a configuration fault, not a tenant routing error: `ClientMessage`
does not claim it. Map it to a 500.

## Configuration

| Env var | Default | Meaning |
|---|---|---|
| `tenant_<id>` | — | Tenant ID → database name. ID: lowercase alphanumeric, `_`, `-` |
| `TENANT_POOL_MAX_CONNS` | `5` | Max open connections per tenant |
| `TENANT_POOL_MAX_IDLE_CONNS` | `5` | Max idle connections per tenant (≤ max conns) |
| `TENANT_POOL_CONN_MAX_LIFETIME` | `5m` | Recycle individual connections after this long |
| `TENANT_POOL_IDLE_TTL` | `30m` | Close a tenant's whole pool after this much inactivity |
| `TENANT_POOL_SWEEP_INTERVAL` | `5m` | How often idle pools are checked |
| `product_<id>` | — | Tenant ID → product, next to `tenant_<id>`. Read only with `tenancy.RequireProducts` |

## Security

`ginmw.Tenant` trusts the `X-Authenticated-Userid` header (`tenant_id|user_id`) as-is; it does
no authentication of its own. Services using it **must only be reachable through a gateway**
that authenticates the caller, strips any client-supplied `X-Authenticated-Userid`, and sets
it itself, **or from trusted workloads inside the cluster** that pass on a tenant the gateway
authenticated. If anything else can reach a service, it can claim to be any tenant.

`ginmw.Product` reads nothing from the request: the product follows from the tenant.

## License

Proprietary. Source is published for reference only; no license is granted to use, copy,
modify, or distribute it. See [LICENSE](LICENSE).
