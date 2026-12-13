package ent

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/huynhanx03/go-common/pkg/i18n"
)

type Store struct{ driver dialect.Driver }

// NewStore borrows a PostgreSQL Ent driver. The service owns its connection
// and migrations.
func NewStore(driver dialect.Driver) (*Store, error) {
	if isNil(driver) || driver.Dialect() != dialect.Postgres {
		return nil, i18n.ErrInvalidConfig
	}
	return &Store{driver: driver}, nil
}

func (s *Store) LoadKey(ctx context.Context, domain, key string) ([]i18n.Entry, error) {
	if err := s.validate(ctx, domain); err != nil {
		return nil, err
	}
	if !validIdentifier(key) {
		return nil, i18n.ErrInvalidDefinition
	}
	var rows entsql.Rows
	query := `SELECT locale,form,value FROM ` + TableName + ` WHERE domain=$1 AND key=$2 ORDER BY locale,form`
	if err := s.driver.Query(ctx, query, []any{domain, key}, &rows); err != nil {
		return nil, storageFailure(err)
	}
	defer rows.Close()
	entries := make([]i18n.Entry, 0)
	for rows.Next() {
		var entry i18n.Entry
		entry.Domain, entry.Key = domain, key
		var form string
		if err := rows.Scan(&entry.Locale, &form, &entry.Value); err != nil {
			return nil, storageFailure(err)
		}
		entry.Form = i18n.Form(form)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, storageFailure(err)
	}
	if err := rows.Close(); err != nil {
		return nil, storageFailure(err)
	}
	if len(entries) == 0 {
		return nil, i18n.ErrNotFound
	}
	return entries, nil
}

func (s *Store) Put(ctx context.Context, entry i18n.Entry) error {
	if err := s.validate(ctx, entry.Domain); err != nil {
		return err
	}
	if err := i18n.ValidateEntry(entry); err != nil {
		return err
	}
	_, err := execResult(ctx, s.driver, `INSERT INTO `+TableName+` (domain,key,locale,form,value,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)
		ON CONFLICT (domain,key,locale,form) DO UPDATE SET value=EXCLUDED.value,updated_at=CURRENT_TIMESTAMP`,
		entry.Domain, entry.Key, entry.Locale, string(entry.Form), entry.Value)
	if err != nil {
		return storageFailure(err)
	}
	return nil
}

func (s *Store) Delete(ctx context.Context, domain, key, locale string, form i18n.Form) error {
	if err := s.validate(ctx, domain); err != nil {
		return err
	}
	if err := i18n.ValidateEntry(i18n.Entry{Domain: domain, Key: key, Locale: locale, Form: form, Value: "valid"}); err != nil {
		return err
	}
	result, err := execResult(ctx, s.driver, `DELETE FROM `+TableName+` WHERE domain=$1 AND key=$2 AND locale=$3 AND form=$4`, domain, key, locale, string(form))
	if err != nil {
		return storageFailure(err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return storageFailure(err)
	}
	if changed == 0 {
		return i18n.ErrNotFound
	}
	return nil
}

func (s *Store) List(ctx context.Context, domain string, query i18n.Query) (i18n.Page, error) {
	if err := s.validate(ctx, domain); err != nil {
		return i18n.Page{}, err
	}
	clauses := []string{"domain=$1"}
	args := []any{domain}
	if query.Locale != "" {
		args = append(args, query.Locale)
		clauses = append(clauses, fmt.Sprintf("locale=$%d", len(args)))
	}
	if query.Search != "" {
		args = append(args, "%"+query.Search+"%")
		clauses = append(clauses, fmt.Sprintf("key ILIKE $%d", len(args)))
	}
	if query.After != "" {
		key, locale, form, err := decodeCursor(query.After)
		if err != nil {
			return i18n.Page{}, i18n.ErrInvalidDefinition
		}
		args = append(args, key, locale, form)
		clauses = append(clauses, fmt.Sprintf("(key,locale,form)>($%d,$%d,$%d)", len(args)-2, len(args)-1, len(args)))
	}
	args = append(args, query.Limit+1)
	statement := `SELECT domain,key,locale,form,value FROM ` + TableName + ` WHERE ` + strings.Join(clauses, " AND ") + fmt.Sprintf(" ORDER BY key,locale,form LIMIT $%d", len(args))
	var rows entsql.Rows
	if err := s.driver.Query(ctx, statement, args, &rows); err != nil {
		return i18n.Page{}, storageFailure(err)
	}
	defer rows.Close()
	entries := make([]i18n.Entry, 0, query.Limit+1)
	for rows.Next() {
		var entry i18n.Entry
		var form string
		if err := rows.Scan(&entry.Domain, &entry.Key, &entry.Locale, &form, &entry.Value); err != nil {
			return i18n.Page{}, storageFailure(err)
		}
		entry.Form = i18n.Form(form)
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return i18n.Page{}, storageFailure(err)
	}
	if err := rows.Close(); err != nil {
		return i18n.Page{}, storageFailure(err)
	}
	page := i18n.Page{Entries: entries}
	if len(entries) > query.Limit {
		last := entries[query.Limit-1]
		page.Entries = entries[:query.Limit]
		page.Next = encodeCursor(last.Key, last.Locale, last.Form)
	}
	return page, nil
}

func (s *Store) Domains(ctx context.Context) ([]string, error) {
	if s == nil || isNil(s.driver) || ctx == nil {
		return nil, i18n.ErrInvalidConfig
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var rows entsql.Rows
	if err := s.driver.Query(ctx, `SELECT DISTINCT domain FROM `+TableName+` ORDER BY domain LIMIT $1`, []any{i18n.MaxDomains + 1}, &rows); err != nil {
		return nil, storageFailure(err)
	}
	defer rows.Close()
	domains := make([]string, 0)
	for rows.Next() {
		var domain string
		if err := rows.Scan(&domain); err != nil {
			return nil, storageFailure(err)
		}
		domains = append(domains, domain)
	}
	if err := rows.Err(); err != nil {
		return nil, storageFailure(err)
	}
	if err := rows.Close(); err != nil {
		return nil, storageFailure(err)
	}
	if len(domains) > i18n.MaxDomains {
		return nil, i18n.ErrLimit
	}
	return domains, nil
}

func (s *Store) Coverage(ctx context.Context, domain string, locales []string) ([]i18n.Coverage, error) {
	if err := s.validate(ctx, domain); err != nil {
		return nil, err
	}
	if len(locales) == 0 || len(locales) > i18n.MaxLocales {
		return nil, i18n.ErrInvalidDefinition
	}
	args := []any{domain}
	placeholders := make([]string, 0, len(locales))
	seen := make(map[string]struct{}, len(locales))
	for _, locale := range locales {
		if err := i18n.ValidateEntry(i18n.Entry{Domain: domain, Key: "coverage", Locale: locale, Form: i18n.FormOther, Value: "valid"}); err != nil {
			return nil, err
		}
		if _, exists := seen[locale]; exists {
			return nil, i18n.ErrInvalidDefinition
		}
		seen[locale] = struct{}{}
		args = append(args, locale)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
	}
	var rows entsql.Rows
	query := `SELECT DISTINCT key,locale FROM ` + TableName + ` WHERE domain=$1 AND locale IN (` + strings.Join(placeholders, ",") + `) ORDER BY key,locale`
	if err := s.driver.Query(ctx, query, args, &rows); err != nil {
		return nil, storageFailure(err)
	}
	defer rows.Close()
	keys := make(map[string]struct{})
	translated := make(map[string]map[string]struct{}, len(locales))
	for _, locale := range locales {
		translated[locale] = make(map[string]struct{})
	}
	for rows.Next() {
		var key, locale string
		if err := rows.Scan(&key, &locale); err != nil {
			return nil, storageFailure(err)
		}
		keys[key] = struct{}{}
		if set := translated[locale]; set != nil {
			set[key] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, storageFailure(err)
	}
	if err := rows.Close(); err != nil {
		return nil, storageFailure(err)
	}
	coverage := make([]i18n.Coverage, 0, len(locales))
	for _, locale := range locales {
		item := i18n.Coverage{Locale: locale, Total: len(keys), Missing: make([]string, 0)}
		for key := range keys {
			if _, exists := translated[locale][key]; exists {
				item.Translated++
			} else {
				item.Missing = append(item.Missing, key)
			}
		}
		sort.Strings(item.Missing)
		coverage = append(coverage, item)
	}
	return coverage, nil
}

func (s *Store) validate(ctx context.Context, domain string) error {
	if s == nil || isNil(s.driver) || ctx == nil {
		return i18n.ErrInvalidConfig
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return i18n.ValidateDomain(domain)
}

func encodeCursor(key, locale string, form i18n.Form) string {
	return base64.RawURLEncoding.EncodeToString([]byte(key + "\x00" + locale + "\x00" + string(form)))
}

func decodeCursor(value string) (key, locale string, form i18n.Form, err error) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", "", "", err
	}
	parts := strings.Split(string(decoded), "\x00")
	if len(parts) != 3 || !validIdentifier(parts[0]) || !validForm(i18n.Form(parts[2])) {
		return "", "", "", i18n.ErrInvalidDefinition
	}
	if err := i18n.ValidateEntry(i18n.Entry{Domain: "cursor", Key: parts[0], Locale: parts[1], Form: i18n.Form(parts[2]), Value: "valid"}); err != nil {
		return "", "", "", err
	}
	return parts[0], parts[1], i18n.Form(parts[2]), nil
}

func validIdentifier(value string) bool { return i18n.ValidateDomain(value) == nil }

func validForm(form i18n.Form) bool {
	switch form {
	case i18n.FormZero, i18n.FormOne, i18n.FormTwo, i18n.FormFew, i18n.FormMany, i18n.FormOther:
		return true
	default:
		return false
	}
}

func storageFailure(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", i18n.ErrSource, err)
}

func execResult(ctx context.Context, executor dialect.ExecQuerier, query string, args ...any) (sql.Result, error) {
	var result sql.Result
	if err := executor.Exec(ctx, query, args, &result); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, sql.ErrNoRows
	}
	return result, nil
}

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

var _ i18n.Repository = (*Store)(nil)
