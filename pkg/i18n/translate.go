package i18n

import (
	"encoding/base64"
	"errors"
	"math"
	"sort"

	sdk "github.com/nicksnyder/go-i18n/v2/i18n"
	sdktemplate "github.com/nicksnyder/go-i18n/v2/i18n/template"
	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
	"golang.org/x/text/message/catalog"
)

type compiledMessage struct {
	bundle        *sdk.Bundle
	parser        *compiledParser
	params        []string
	plural        bool
	defaultLocale string
}

func compileMessage(domain, key, defaultLocale string, entries []Entry) (*compiledMessage, error) {
	if len(entries) == 0 {
		return nil, ErrNotFound
	}
	defaultTag, err := parseLocale(defaultLocale)
	if err != nil {
		return nil, ErrInvalidConfig
	}
	formsByLocale := make(map[string]Forms)
	seen := make(map[string]struct{}, len(entries))
	parser := &compiledParser{parsed: make(map[string]sdktemplate.ParsedTemplate)}
	paramSet := make(map[string]struct{})
	plural := false
	for _, entry := range entries {
		if entry.Domain != domain || entry.Key != key || validateEntry(entry) != nil {
			return nil, ErrInvalidDefinition
		}
		identity := entry.Locale + "\x00" + string(entry.Form)
		if _, duplicate := seen[identity]; duplicate {
			return nil, ErrInvalidDefinition
		}
		seen[identity] = struct{}{}
		forms := formsByLocale[entry.Locale]
		if setForm(&forms, entry.Form, entry.Value) {
			return nil, ErrInvalidDefinition
		}
		formsByLocale[entry.Locale] = forms
		if entry.Form != FormOther {
			plural = true
		}
		if err := parser.add(entry.Value); err != nil {
			return nil, ErrInvalidDefinition
		}
		fields, err := templateFields(entry.Value)
		if err != nil {
			return nil, ErrInvalidDefinition
		}
		for _, field := range fields {
			if field == "PluralCount" {
				plural = true
			} else {
				paramSet[field] = struct{}{}
			}
		}
	}
	for locale, forms := range formsByLocale {
		tag, _ := parseLocale(locale)
		if forms.Other == "" || plural && !completePluralForms(tag, forms) {
			delete(formsByLocale, locale)
		}
	}
	if len(formsByLocale) == 0 {
		return nil, ErrNotFound
	}
	params := make([]string, 0, len(paramSet))
	for param := range paramSet {
		params = append(params, param)
	}
	sort.Strings(params)
	bundle := sdk.NewBundle(defaultTag)
	locales := make([]string, 0, len(formsByLocale))
	for locale := range formsByLocale {
		locales = append(locales, locale)
	}
	sort.Strings(locales)
	for _, locale := range locales {
		tag, _ := parseLocale(locale)
		forms := formsByLocale[locale]
		if err := bundle.AddMessages(tag, sdkMessage(key, forms)); err != nil {
			return nil, ErrInvalidDefinition
		}
	}
	return &compiledMessage{bundle: bundle, parser: parser, params: params, plural: plural, defaultLocale: defaultLocale}, nil
}

func setForm(forms *Forms, form Form, value string) bool {
	var target *string
	switch form {
	case FormZero:
		target = &forms.Zero
	case FormOne:
		target = &forms.One
	case FormTwo:
		target = &forms.Two
	case FormFew:
		target = &forms.Few
	case FormMany:
		target = &forms.Many
	case FormOther:
		target = &forms.Other
	default:
		return true
	}
	if *target != "" {
		return true
	}
	*target = value
	return false
}

func sdkMessage(key string, forms Forms) *sdk.Message {
	return &sdk.Message{ID: key, Zero: forms.Zero, One: forms.One, Two: forms.Two, Few: forms.Few, Many: forms.Many, Other: forms.Other}
}

func completePluralForms(tag language.Tag, forms Forms) bool {
	values := []string{forms.Zero, forms.One, forms.Two, forms.Few, forms.Many, forms.Other}
	categories := []plural.Form{plural.Zero, plural.One, plural.Two, plural.Few, plural.Many, plural.Other}
	for index, category := range categories {
		builder := catalog.NewBuilder()
		if builder.Set(tag, "category", plural.Selectf(1, "", category, "x")) == nil && values[index] == "" {
			return false
		}
	}
	return true
}

func render(message *compiledMessage, localeName, key string, options Options) (Result, error) {
	if message == nil || message.bundle == nil {
		return Result{}, ErrInvalidDefinition
	}
	if len(options.Params) > MaxParams {
		return Result{}, ErrLimit
	}
	tag, err := parseLocale(localeName)
	if err != nil {
		return Result{}, ErrInvalidParams
	}
	values := make(map[string]any, len(options.Params)+1)
	for name, value := range options.Params {
		if !identifier(name) || name == "PluralCount" {
			return Result{}, ErrInvalidParams
		}
		converted, err := copyParam(tag, value)
		if err != nil {
			return Result{}, err
		}
		values[name] = converted
	}
	for _, name := range message.params {
		if _, exists := values[name]; !exists {
			return Result{}, ErrInvalidParams
		}
	}
	var count any
	if message.plural {
		count, err = pluralValue(options.PluralCount)
		if err != nil {
			return Result{}, ErrInvalidParams
		}
		values["PluralCount"] = count
	} else if options.PluralCount != nil {
		return Result{}, ErrInvalidParams
	}
	localizer := sdk.NewLocalizer(message.bundle, localeName, message.defaultLocale)
	text, actualTag, err := localizer.LocalizeWithTag(&sdk.LocalizeConfig{
		MessageID: key, TemplateData: values, PluralCount: count, TemplateParser: message.parser,
	})
	if err != nil {
		var missing *sdk.MessageNotFoundErr
		if errors.As(err, &missing) {
			return Result{Text: key, Locale: localeName}, ErrNotFound
		}
		return Result{}, ErrInvalidParams
	}
	actualLocale := actualTag.String()
	if actualTag == language.Und {
		actualLocale = localeName
	}
	return Result{Text: text, Locale: actualLocale}, nil
}

func copyParam(locale language.Tag, value any) (any, error) {
	switch value := value.(type) {
	case Money:
		unit, scale, err := currencyScale(value.Currency)
		if err != nil {
			return nil, err
		}
		format := newMoneyLocale(locale)
		return formatMoney(format, value, unit, scale), nil
	case string:
		if len(value) > MaxParamBytes {
			return nil, ErrLimit
		}
		return value, nil
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return value, nil
	case float32:
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return nil, ErrInvalidParams
		}
		return value, nil
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, ErrInvalidParams
		}
		return value, nil
	default:
		return nil, ErrInvalidParams
	}
}

func pluralValue(value any) (any, error) {
	switch value := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return value, nil
	case string:
		if value != "" && len(value) <= MaxParamBytes {
			return value, nil
		}
	}
	return nil, ErrInvalidParams
}

type compiledParser struct {
	parsed map[string]sdktemplate.ParsedTemplate
}

func (p *compiledParser) Cacheable() bool { return true }

func (p *compiledParser) Parse(source, _, _ string) (sdktemplate.ParsedTemplate, error) {
	parsed, ok := p.parsed[source]
	if !ok {
		return nil, ErrInvalidDefinition
	}
	return parsed, nil
}

func (p *compiledParser) add(source string) error {
	if _, exists := p.parsed[source]; exists {
		return nil
	}
	parsed, err := (&sdktemplate.TextParser{Option: strictTemplateOption}).Parse(source, "", "")
	if err == nil {
		p.parsed[source] = parsed
	}
	return err
}

func messageCacheKey(domain, key string) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(domain + "\x00" + key))
	return messageCachePrefix + encoded
}
