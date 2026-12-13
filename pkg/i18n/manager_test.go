package i18n

import (
	"context"
	"errors"
	"testing"
)

func TestManagerWritesInvalidateCachedMessageAndDeleteOnlyRequestedForm(t *testing.T) {
	repository := newMemoryRepository(
		Entry{Domain: "billing", Key: "items", Locale: "en", Form: FormOne, Value: "one item"},
		Entry{Domain: "billing", Key: "items", Locale: "en", Form: FormOther, Value: "old {{.PluralCount}} items"},
	)
	shared := newI18nTestCache(t)
	client := newI18nTestClient(t, repository, shared)
	manager, err := NewManager(repository, shared)
	if err != nil {
		t.Fatalf("create translation manager: %v", err)
	}

	initial, err := client.Translate(context.Background(), "items", Options{Locale: "en", PluralCount: 2})
	if err != nil || initial.Text != "old 2 items" {
		t.Fatalf("initial translation = %+v, %v", initial, err)
	}
	updated := Entry{Domain: "billing", Key: "items", Locale: "en", Form: FormOther, Value: "new {{.PluralCount}} items"}
	if err := manager.Put(context.Background(), updated); err != nil {
		t.Fatalf("Put() update: %v", err)
	}
	refreshed, err := client.Translate(context.Background(), "items", Options{Locale: "en", PluralCount: 2})
	if err != nil || refreshed.Text != "new 2 items" {
		t.Fatalf("translation after Put() = %+v, %v; cached value was not invalidated", refreshed, err)
	}

	if err := manager.Delete(context.Background(), "billing", "items", "en", FormOne); err != nil {
		t.Fatalf("Delete() one plural form: %v", err)
	}
	rows := repository.rowsFor("billing", "items")
	if len(rows) != 1 || rows[0].Form != FormOther || rows[0].Value != updated.Value {
		t.Fatalf("rows after deleting one form = %+v; want the updated other form only", rows)
	}
	missingPlural, err := client.Translate(context.Background(), "items", Options{Locale: "en", PluralCount: 2})
	if !errors.Is(err, ErrNotFound) || missingPlural.Text != "items" {
		t.Fatalf("translation after deleting required plural form = %+v, %v; want cache invalidation and ErrNotFound", missingPlural, err)
	}
}

func TestManagerRejectsInvalidRowsBeforeWriting(t *testing.T) {
	repository := newMemoryRepository()
	manager, err := NewManager(repository, newI18nTestCache(t))
	if err != nil {
		t.Fatalf("create translation manager: %v", err)
	}
	for _, entry := range []Entry{
		{Domain: "bad domain", Key: "welcome", Locale: "en", Form: FormOther, Value: "Hello"},
		{Domain: "billing", Key: "welcome", Locale: "en", Form: "other-ish", Value: "Hello"},
		{Domain: "billing", Key: "welcome", Locale: "en", Form: FormOther, Value: "{{call .Name}}"},
	} {
		if err := manager.Put(context.Background(), entry); !errors.Is(err, ErrInvalidDefinition) {
			t.Errorf("Put(%+v) error = %v, want ErrInvalidDefinition", entry, err)
		}
	}
	if repository.putCalls != 0 || repository.rowCount() != 0 {
		t.Fatalf("invalid Put() calls reached storage: calls=%d rows=%d", repository.putCalls, repository.rowCount())
	}
}

func TestManagerScopesListingAndValidatesCoverageAndPersistedRows(t *testing.T) {
	valid := Entry{Domain: "billing", Key: "welcome", Locale: "en", Form: FormOther, Value: "Welcome"}
	repository := newMemoryRepository(valid)
	repository.page = Page{Entries: []Entry{valid}, Next: "next-key"}
	repository.domains = []string{"billing", "catalog"}
	repository.coverage = []Coverage{
		{Locale: "en", Total: 1, Translated: 1},
		{Locale: "fr", Total: 1, Missing: []string{"welcome"}},
	}
	manager, err := NewManager(repository, newI18nTestCache(t))
	if err != nil {
		t.Fatalf("create translation manager: %v", err)
	}

	query := Query{Locale: "en", Search: "wel", Limit: 0}
	page, err := manager.List(context.Background(), "billing", query)
	if err != nil || len(page.Entries) != 1 || page.Next != "next-key" {
		t.Fatalf("List() = %+v, %v", page, err)
	}
	if repository.lastDomain != "billing" || repository.lastQuery != (Query{Locale: "en", Search: "wel", Limit: MaxPageSize}) {
		t.Fatalf("List() repository request = %q %+v", repository.lastDomain, repository.lastQuery)
	}

	domains, err := manager.Domains(context.Background())
	if err != nil || len(domains) != 2 || domains[0] != "billing" || domains[1] != "catalog" {
		t.Fatalf("Domains() = %v, %v", domains, err)
	}

	coverage, err := manager.Coverage(context.Background(), "billing", []string{"en", "fr"})
	if err != nil || len(coverage) != 2 || coverage[1].Missing[0] != "welcome" {
		t.Fatalf("Coverage() = %+v, %v", coverage, err)
	}
	if repository.lastDomain != "billing" || len(repository.lastLocales) != 2 ||
		repository.lastLocales[0] != "en" || repository.lastLocales[1] != "fr" {
		t.Fatalf("Coverage() repository request = %q %v", repository.lastDomain, repository.lastLocales)
	}
	if _, err := manager.Coverage(context.Background(), "billing", []string{"en", "en"}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("Coverage() duplicate locales error = %v, want ErrInvalidDefinition", err)
	}
	if repository.coverageCalls != 1 {
		t.Fatalf("invalid Coverage() request reached storage; calls=%d, want one", repository.coverageCalls)
	}

	repository.page = Page{Entries: []Entry{{Domain: "other", Key: "welcome", Locale: "en", Form: FormOther, Value: "Welcome"}}}
	if _, err := manager.List(context.Background(), "billing", Query{Limit: 1}); !errors.Is(err, ErrSource) {
		t.Fatalf("List() accepted persisted row from another domain: %v", err)
	}
}
