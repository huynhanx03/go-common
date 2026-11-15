# i18n

`pkg/i18n` provides domain-scoped translation lookup and management. Each row stores one `(domain, key, locale, form)` value. Messages are loaded only when requested and cached per key in the service's L1 cache.

## Storage

Each service owns its database and migrations. Add the shared Ent mixin to a service schema:

```go
import (
	"entgo.io/ent"
	i18nEnt "github.com/huynhanx03/go-common/pkg/i18n/ent"
)

type Translation struct{ ent.Schema }

func (Translation) Mixin() []ent.Mixin {
	return []ent.Mixin{i18nEnt.TranslationMixin{}}
}
```

For PostgreSQL, adapt the service's Ent SQL driver with `i18n/ent.NewStore`. Other databases can implement `i18n.Repository` with the same row shape.

## Read translations

```go
store, err := i18nEnt.NewStore(driver)
if err != nil {
	return err
}

client, err := i18n.New(ctx, settings.I18n{
	Domain:        "billing",
	DefaultLocale: "en",
}, i18n.ClientConfig{
	Repository: store,
	Cache:      sharedCache,
})
if err != nil {
	return err
}
defer client.Close()

result, err := client.Translate(ctx, "invoice.items", i18n.Options{
	Locale:      "fr",
	PluralCount: 3,
	Params:      map[string]any{"Customer": "Linh"},
})
```

Use `{{.Customer}}` for named parameters and `{{.PluralCount}}` with plural forms. `form` rows use CLDR categories: `zero`, `one`, `two`, `few`, `many`, and `other`. A locale missing a required plural form falls back to the configured default locale.

## Resolve request locale

For Gin APIs, install the shared middleware once at the router. It negotiates `Accept-Language`, adds `Vary: Accept-Language`, and puts the selected locale into the request context.

```go
import (
	"net/http"

	ginframework "github.com/gin-gonic/gin"
	"github.com/huynhanx03/go-common/pkg/i18n"
	i18ngin "github.com/huynhanx03/go-common/pkg/i18n/gin"
)

localeMiddleware, err := i18ngin.NewLocaleMiddleware(i18ngin.LocaleConfig{
	DefaultLocale:    "en",
	SupportedLocales: []string{"en", "fr"},
})
if err != nil {
	return err
}
router.Use(localeMiddleware)

router.GET("/invoice", func(c *ginframework.Context) {
	ctx := c.Request.Context()
	result, err := client.Translate(ctx, "invoice.items", i18n.Options{
		Locale: i18n.LocaleFromContext(ctx),
	})
	if err != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	c.String(http.StatusOK, result.Text)
})
```

The middleware only resolves the language. Response handlers still choose which fields to translate. Non-HTTP callers can set or read the locale with `i18n.WithLocale` and `i18n.LocaleFromContext`.

## Manage translations

Create a manager over the same repository and cache:

```go
manager, err := i18n.NewManager(store, sharedCache)
if err != nil {
	return err
}

for _, entry := range []i18n.Entry{
	{Domain: "billing", Key: "invoice.items", Locale: "en", Form: i18n.FormOne, Value: "one item"},
	{Domain: "billing", Key: "invoice.items", Locale: "en", Form: i18n.FormOther, Value: "{{.PluralCount}} items"},
} {
	if err := manager.Put(ctx, entry); err != nil {
		return err
	}
}
```

The optional Gin handler exposes domain listing, entry listing, row upsert/delete, and locale coverage under `/v1/i18n/domains`. Supply an `i18n/gin.Authorizer` that checks the requested domain on every operation. The handler uses `domain:read` for reads and `translation:write` for edits. Manager writes invalidate the affected key in the local cache; other service instances observe changes after their configured cache TTL.
