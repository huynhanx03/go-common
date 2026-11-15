package i18n

import (
	"context"
	"reflect"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"
	"unicode/utf8"

	"golang.org/x/text/language"
)

func isNil(value any) bool {
	if value == nil {
		return true
	}
	ref := reflect.ValueOf(value)
	switch ref.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return ref.IsNil()
	default:
		return false
	}
}

func contextOK(ctx context.Context) error {
	if ctx == nil {
		return ErrInvalidConfig
	}
	return ctx.Err()
}

func identifier(value string) bool {
	if value == "" || value == "." || value == ".." || len(value) > MaxIdentifierBytes {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("._:-", char)) {
			return false
		}
	}
	return true
}

// ValidateDomain checks the service-owned translation namespace.
func ValidateDomain(domain string) error {
	if !identifier(domain) {
		return ErrInvalidDefinition
	}
	return nil
}

func parseLocale(name string) (language.Tag, error) {
	if name == "" || len(name) > MaxLocaleBytes {
		return language.Und, ErrInvalidDefinition
	}
	tag, err := language.Parse(name)
	if err != nil || tag == language.Und || tag.String() != name {
		return language.Und, ErrInvalidDefinition
	}
	return tag, nil
}

func validateEntry(entry Entry) error {
	if ValidateDomain(entry.Domain) != nil || !identifier(entry.Key) {
		return ErrInvalidDefinition
	}
	if _, err := parseLocale(entry.Locale); err != nil {
		return err
	}
	if !validForm(entry.Form) || entry.Value == "" || len(entry.Value) > MaxTemplateBytes || !utf8.ValidString(entry.Value) || strings.ContainsRune(entry.Value, '\x00') {
		return ErrInvalidDefinition
	}
	_, err := templateFields(entry.Value)
	return err
}

// ValidateEntry checks the key, locale, plural form, and template value before
// it is stored or rendered.
func ValidateEntry(entry Entry) error { return validateEntry(entry) }

func validForm(form Form) bool {
	switch form {
	case FormZero, FormOne, FormTwo, FormFew, FormMany, FormOther:
		return true
	default:
		return false
	}
}

func templateFields(source string) ([]string, error) {
	parsed, err := template.New("").Option(strictTemplateOption).Parse(source)
	if err != nil {
		return nil, ErrInvalidDefinition
	}
	seen := make(map[string]struct{})
	for _, node := range parsed.Tree.Root.Nodes {
		switch node := node.(type) {
		case *parse.TextNode:
		case *parse.ActionNode:
			pipe := node.Pipe
			if pipe == nil || len(pipe.Decl) != 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
				return nil, ErrInvalidDefinition
			}
			field, ok := pipe.Cmds[0].Args[0].(*parse.FieldNode)
			if !ok || len(field.Ident) != 1 || !identifier(field.Ident[0]) {
				return nil, ErrInvalidDefinition
			}
			seen[field.Ident[0]] = struct{}{}
		default:
			return nil, ErrInvalidDefinition
		}
	}
	if len(parsed.Templates()) != 1 || len(seen) > MaxParams {
		return nil, ErrInvalidDefinition
	}
	fields := make([]string, 0, len(seen))
	for field := range seen {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	return fields, nil
}
