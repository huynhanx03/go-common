// Package i18n provides database-backed, domain-scoped translations.
package i18n

import "context"

// Form identifies the plural category of one translation row.
type Form string

const (
	FormZero  Form = "zero"
	FormOne   Form = "one"
	FormTwo   Form = "two"
	FormFew   Form = "few"
	FormMany  Form = "many"
	FormOther Form = "other"
)

// Forms contains the plural variants for one locale and key.
type Forms struct {
	Zero  string `json:"zero,omitempty"`
	One   string `json:"one,omitempty"`
	Two   string `json:"two,omitempty"`
	Few   string `json:"few,omitempty"`
	Many  string `json:"many,omitempty"`
	Other string `json:"other,omitempty"`
}

// Entry is one persisted translation value. A key with plural variants has
// one row per locale and plural form.
type Entry struct {
	Domain string `json:"domain"`
	Key    string `json:"key"`
	Locale string `json:"locale"`
	Form   Form   `json:"form"`
	Value  string `json:"value"`
}

// Options supplies the requested locale and values used by message templates.
type Options struct {
	Locale      string
	Params      map[string]any
	PluralCount any
}

// Result is the rendered text and the locale selected after fallback.
type Result struct {
	Text   string `json:"text"`
	Locale string `json:"locale"`
}

type Query struct {
	Search string `form:"search"`
	Locale string `form:"locale"`
	After  string `form:"after"`
	Limit  int    `form:"limit"`
}

type Page struct {
	Entries []Entry `json:"entries"`
	Next    string  `json:"next,omitempty"`
}

type Coverage struct {
	Locale     string   `json:"locale"`
	Total      int      `json:"total"`
	Translated int      `json:"translated"`
	Missing    []string `json:"missing"`
}

// Repository persists rows and reads all locale variants for one requested
// key, allowing the formatter to apply locale fallback and plural rules.
type Repository interface {
	LoadKey(context.Context, string, string) ([]Entry, error)
	Put(context.Context, Entry) error
	Delete(context.Context, string, string, string, Form) error
	List(context.Context, string, Query) (Page, error)
	Domains(context.Context) ([]string, error)
	Coverage(context.Context, string, []string) ([]Coverage, error)
}

// Money carries an exact display amount; the package formats it without
// performing calculations or currency conversion.
type Money struct {
	MinorUnits int64  `json:"minor_units"`
	Currency   string `json:"currency"`
}
