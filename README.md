# Hermes

Shared multi-tenancy for Go services: one shared app, one SQL Server database per tenant.

| Package | What it does | Depends on |
|---|---|---|
| `tenancy` | Tenant catalog, tenant ID on `context.Context`, header parsing, routing errors; consumer → product catalog and product on `context.Context` | stdlib only |
| `sqlpool` | Lazily-opened per-tenant `*sqlx.DB` pools with idle eviction; `TENANT_POOL_*` config | `tenancy`, sqlx, mssql |
| `ginmw` | Gin middleware that resolves and validates the tenant (and, optionally, the product) on every request | `tenancy`, gin |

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
service needs to know which product a request acts for. If each product signs in to the
gateway as its own client (consumer), and the gateway forwards that consumer on every
request, a consumer → product catalog turns it into a product. Hermes defines no products:
each service passes the ones it accepts.

```go
const (
    Retail    tenancy.Product = "retail"
    Wholesale tenancy.Product = "wholesale"
)

products, err := tenancy.LoadProductCatalogFromEnv(Retail, Wholesale) // CONSUMER_PRODUCTS=web=retail,partner=wholesale

api.Use(ginmw.Tenant(catalog, ginmw.WithErrorHandler(apperror.Respond)))
api.Use(ginmw.Product(products)) // 401 / 403 {"error": "..."}; see Errors to use your own format

p, ok := tenancy.ProductFromContext(ctx) // equals Retail or Wholesale exactly
```

If you pass `WithErrorHandler` to `ginmw.Product`, the handler must recognise the consumer
errors: `ClientMessage` does not, so a handler built only on it would answer them with an
empty 400. See [Errors](#errors).

- A product not passed to `LoadProductCatalogFromEnv`, a consumer listed twice or an empty
  `CONSUMER_PRODUCTS` fails startup.
- Consumer names match exactly, as the gateway sends them. Product names in
  `CONSUMER_PRODUCTS` match the known products regardless of case, and a resolved product is
  always the known value exactly as the service declared it.
- `ginmw.Product` panics at setup on a nil catalog or an empty header name.
- `ginmw.Product` reads `X-Consumer-Username` by default; pass `ginmw.WithConsumerHeader` if
  your gateway uses another header.
- A request with no consumer fails with `tenancy.ErrNoConsumer`; one whose consumer is not
  mapped fails with a `tenancy.ErrUnknownConsumer` match. Nothing defaults to a product.
  `ginmw.Product` answers them 401 and 403 unless you pass `WithErrorHandler`.
- Services without Gin call `catalog.Resolve(r.Header.Get(tenancy.ConsumerHeader))` and
  `tenancy.WithProduct` themselves.
- What a service does with a product it accepts but does not serve on some route (for
  example a 501) is the service's decision, not Hermes'.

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

Consumer errors are authentication failures, not tenant routing errors: `ClientMessage`
does not claim them. Map them yourself, typically to 401 and 403:

```go
switch {
case errors.Is(err, tenancy.ErrNoConsumer):
    c.JSON(http.StatusUnauthorized, ErrorResponse{Error: err.Error()})
case errors.Is(err, tenancy.ErrUnknownConsumer):
    c.JSON(http.StatusForbidden, ErrorResponse{Error: err.Error()})
}
```

## Configuration

| Env var | Default | Meaning |
|---|---|---|
| `tenant_<id>` | — | Tenant ID → database name. ID: lowercase alphanumeric, `_`, `-` |
| `TENANT_POOL_MAX_CONNS` | `5` | Max open connections per tenant |
| `TENANT_POOL_MAX_IDLE_CONNS` | `5` | Max idle connections per tenant (≤ max conns) |
| `TENANT_POOL_CONN_MAX_LIFETIME` | `5m` | Recycle individual connections after this long |
| `TENANT_POOL_IDLE_TTL` | `30m` | Close a tenant's whole pool after this much inactivity |
| `TENANT_POOL_SWEEP_INTERVAL` | `5m` | How often idle pools are checked |
| `CONSUMER_PRODUCTS` | — | Gateway consumer → product, e.g. `web=retail,partner=wholesale`. Only needed with `ginmw.Product` / `LoadProductCatalogFromEnv` |

## Security

`ginmw.Tenant` trusts the `X-Authenticated-Userid` header (`tenant_id|user_id`) as-is; it does
no authentication of its own. Services using it **must only be reachable through a gateway**
that authenticates the caller, strips any client-supplied `X-Authenticated-Userid`, and sets
it itself. If a service can be reached directly (bypassing the gateway), any caller can claim
to be any tenant.

The same holds for `ginmw.Product` and its consumer header: the gateway must set it and must
not pass through a client-supplied value, or a caller could pick its own product.

## License

Proprietary. Source is published for reference only; no license is granted to use, copy,
modify, or distribute it. See [LICENSE](LICENSE).
