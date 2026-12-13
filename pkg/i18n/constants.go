package i18n

import "time"

const (
	DefaultCacheTTLSeconds      = 300
	DefaultSourceTimeoutSeconds = 5
	MaxIdentifierBytes          = 128
	MaxTemplateBytes            = 8 << 10
	MaxParamBytes               = 8 << 10
	MaxParams                   = 64
	MaxPageSize                 = 200
	MaxDomains                  = 1000
	MaxLocales                  = 32
	MaxLocaleBytes              = 64
	strictTemplateOption        = "missingkey=error"
	messageCachePrefix          = "i18n:message:"
)

const cacheInvalidationTimeout = 3 * time.Second
