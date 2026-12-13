package i18n

import "context"

type localeContextKey struct{}

// WithLocale returns a context carrying the locale selected for the request.
func WithLocale(ctx context.Context, locale string) context.Context {
	return context.WithValue(ctx, localeContextKey{}, locale)
}

// LocaleFromContext returns the selected request locale, or an empty string
// when no locale has been set.
func LocaleFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	locale, _ := ctx.Value(localeContextKey{}).(string)
	return locale
}
