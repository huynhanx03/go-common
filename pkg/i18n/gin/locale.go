package gin

import (
	"net/http"
	"strings"

	ginframework "github.com/gin-gonic/gin"
	"github.com/huynhanx03/go-common/pkg/i18n"
	"golang.org/x/text/language"
)

// LocaleConfig defines the supported request locales and fallback locale.
type LocaleConfig struct {
	DefaultLocale    string
	SupportedLocales []string
}

// NewLocaleMiddleware negotiates Accept-Language once and stores the selected
// locale in the request context for downstream handlers and translators.
func NewLocaleMiddleware(config LocaleConfig) (ginframework.HandlerFunc, error) {
	supportedLocales := append([]string(nil), config.SupportedLocales...)
	supported := make([]language.Tag, 0, len(supportedLocales))
	seen := make(map[string]struct{}, len(supportedLocales))
	defaultSupported := false
	for _, locale := range supportedLocales {
		if locale == "" || len(locale) > i18n.MaxLocaleBytes {
			return nil, i18n.ErrInvalidConfig
		}
		tag, err := language.Parse(locale)
		if err != nil || tag == language.Und || tag.String() != locale {
			return nil, i18n.ErrInvalidConfig
		}
		if _, exists := seen[locale]; exists {
			return nil, i18n.ErrInvalidConfig
		}
		seen[locale] = struct{}{}
		supported = append(supported, tag)
		defaultSupported = defaultSupported || locale == config.DefaultLocale
	}
	if len(supported) == 0 || !defaultSupported {
		return nil, i18n.ErrInvalidConfig
	}
	matcher := language.NewMatcher(supported)

	return func(c *ginframework.Context) {
		addLocaleVary(c.Writer.Header())
		locale := negotiateLocale(c.GetHeader("Accept-Language"), matcher, supportedLocales, config.DefaultLocale)
		ctx := i18n.WithLocale(c.Request.Context(), locale)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}, nil
}

func negotiateLocale(header string, matcher language.Matcher, supported []string, defaultLocale string) string {
	if strings.TrimSpace(header) == "" {
		return defaultLocale
	}
	tags, qualities, err := language.ParseAcceptLanguage(header)
	if err != nil {
		return defaultLocale
	}
	for index, tag := range tags {
		if qualities[index] <= 0 {
			continue
		}
		_, supportedIndex, confidence := matcher.Match(tag)
		if confidence != language.Exact && confidence != language.High {
			continue
		}
		return supported[supportedIndex]
	}
	return defaultLocale
}

func addLocaleVary(header http.Header) {
	for _, value := range header.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Accept-Language") {
				return
			}
		}
	}
	header.Add("Vary", "Accept-Language")
}
