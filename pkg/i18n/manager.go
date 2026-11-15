package i18n

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/huynhanx03/go-common/pkg/common/cache"
)

// Manager exposes row-level translation administration. It does not own the
// repository or cache; the service closes those dependencies.
type Manager struct {
	repository Repository
	cache      *cache.Cache
}

func NewManager(repository Repository, sharedCache *cache.Cache) (*Manager, error) {
	if isNil(repository) || sharedCache == nil || !sharedCache.HasL1() {
		return nil, ErrInvalidConfig
	}
	return &Manager{repository: repository, cache: sharedCache}, nil
}

func (m *Manager) Put(ctx context.Context, entry Entry) error {
	if err := m.validate(ctx, entry.Domain); err != nil {
		return err
	}
	if err := validateEntry(entry); err != nil {
		return err
	}
	if err := m.repository.Put(ctx, entry); err != nil {
		return storageError(err)
	}
	return m.invalidate(ctx, entry.Domain, entry.Key)
}

func (m *Manager) Delete(ctx context.Context, domain, key, locale string, form Form) error {
	if err := m.validate(ctx, domain); err != nil {
		return err
	}
	if !identifier(key) || !validForm(form) {
		return ErrInvalidDefinition
	}
	if _, err := parseLocale(locale); err != nil {
		return err
	}
	if err := m.repository.Delete(ctx, domain, key, locale, form); err != nil {
		return storageError(err)
	}
	return m.invalidate(ctx, domain, key)
}

func (m *Manager) List(ctx context.Context, domain string, query Query) (Page, error) {
	if err := m.validate(ctx, domain); err != nil {
		return Page{}, err
	}
	if query.Locale != "" {
		if _, err := parseLocale(query.Locale); err != nil {
			return Page{}, err
		}
	}
	if query.Search != "" && (len(query.Search) > MaxIdentifierBytes || !utf8Valid(query.Search)) {
		return Page{}, ErrInvalidDefinition
	}
	if query.After != "" && !identifier(query.After) {
		return Page{}, ErrInvalidDefinition
	}
	if query.Limit == 0 {
		query.Limit = MaxPageSize
	}
	if query.Limit < 1 || query.Limit > MaxPageSize {
		return Page{}, ErrLimit
	}
	page, err := m.repository.List(ctx, domain, query)
	if err != nil {
		return Page{}, storageError(err)
	}
	for _, entry := range page.Entries {
		if entry.Domain != domain || validateEntry(entry) != nil {
			return Page{}, fmt.Errorf("%w: invalid persisted translation row", ErrSource)
		}
	}
	return page, nil
}

func (m *Manager) Domains(ctx context.Context) ([]string, error) {
	if !m.valid() {
		return nil, ErrInvalidConfig
	}
	if err := contextOK(ctx); err != nil {
		return nil, err
	}
	domains, err := m.repository.Domains(ctx)
	if err != nil {
		return nil, storageError(err)
	}
	if len(domains) > MaxDomains {
		return nil, ErrLimit
	}
	for _, domain := range domains {
		if ValidateDomain(domain) != nil {
			return nil, ErrSource
		}
	}
	return domains, nil
}

func (m *Manager) Coverage(ctx context.Context, domain string, locales []string) ([]Coverage, error) {
	if err := m.validate(ctx, domain); err != nil {
		return nil, err
	}
	if len(locales) == 0 || len(locales) > MaxLocales {
		return nil, ErrInvalidDefinition
	}
	seen := make(map[string]struct{}, len(locales))
	for _, locale := range locales {
		if _, err := parseLocale(locale); err != nil {
			return nil, err
		}
		if _, exists := seen[locale]; exists {
			return nil, ErrInvalidDefinition
		}
		seen[locale] = struct{}{}
	}
	coverage, err := m.repository.Coverage(ctx, domain, locales)
	if err != nil {
		return nil, storageError(err)
	}
	return coverage, nil
}

func (m *Manager) validate(ctx context.Context, domain string) error {
	if !m.valid() {
		return ErrInvalidConfig
	}
	if err := contextOK(ctx); err != nil {
		return err
	}
	return ValidateDomain(domain)
}

func (m *Manager) valid() bool {
	return m != nil && !isNil(m.repository) && m.cache != nil
}

func (m *Manager) invalidate(ctx context.Context, domain, key string) error {
	invalidationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheInvalidationTimeout)
	defer cancel()
	if err := m.cache.Delete(invalidationCtx, messageCacheKey(domain, key)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidation, err)
	}
	return nil
}

func storageError(err error) error {
	if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalidDefinition) || errors.Is(err, ErrLimit) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrSource, err)
}

func utf8Valid(value string) bool { return utf8.ValidString(value) }
