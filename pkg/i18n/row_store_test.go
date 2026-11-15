package i18n

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/huynhanx03/go-common/pkg/common/cache"
	"github.com/huynhanx03/go-common/pkg/common/cache/ristretto"
	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/settings"
)

func TestClientTranslatesPluralFormsFallsBackAndCachesOnlyLoadedKey(t *testing.T) {
	repository := newMemoryRepository(
		Entry{Domain: "judgify", Key: "attempts", Locale: "vi", Form: FormOther, Value: "Bạn có {{.PluralCount}} lượt"},
		Entry{Domain: "judgify", Key: "attempts", Locale: "en", Form: FormOne, Value: "You have one attempt"},
		Entry{Domain: "judgify", Key: "attempts", Locale: "en", Form: FormOther, Value: "You have {{.PluralCount}} attempts"},
		Entry{Domain: "judgify", Key: "items", Locale: "vi", Form: FormOther, Value: "{{.PluralCount}} mục"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormZero, Value: "صفر"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormOne, Value: "واحد"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormTwo, Value: "اثنان"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormFew, Value: "قليل"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormMany, Value: "كثير"},
		Entry{Domain: "judgify", Key: "items", Locale: "ar", Form: FormOther, Value: "آخر"},
		Entry{Domain: "judgify", Key: "partial", Locale: "vi", Form: FormOther, Value: "Bạn có {{.PluralCount}} lượt"},
		Entry{Domain: "judgify", Key: "partial", Locale: "en", Form: FormOther, Value: "You have {{.PluralCount}} attempts"},
		Entry{Domain: "judgify", Key: "greeting", Locale: "vi", Form: FormOther, Value: "Xin chào {{.Name}}"},
	)
	shared := newI18nCache(t)
	client := newTestClient(t, repository, shared)

	for _, test := range []struct {
		count int
		want  string
	}{{1, "You have one attempt"}, {3, "You have 3 attempts"}} {
		got, err := client.Translate(context.Background(), "attempts", Options{Locale: "en", PluralCount: test.count})
		if err != nil || got.Text != test.want || got.Locale != "en" {
			t.Fatalf("Translate(attempts, %d) = %+v, %v; want %q", test.count, got, err, test.want)
		}
	}
	for _, test := range []struct {
		count int
		want  string
	}{{0, "صفر"}, {1, "واحد"}, {2, "اثنان"}, {3, "قليل"}, {11, "كثير"}, {100, "آخر"}} {
		got, err := client.Translate(context.Background(), "items", Options{Locale: "ar", PluralCount: test.count})
		if err != nil || got.Text != test.want || got.Locale != "ar" {
			t.Fatalf("Arabic plural Translate(items, %d) = %+v, %v; want %q", test.count, got, err, test.want)
		}
	}
	if repository.loadCount("judgify", "attempts") != 1 {
		t.Fatalf("plural calls loaded the same key %d times", repository.loadCount("judgify", "attempts"))
	}
	partial, err := client.Translate(context.Background(), "partial", Options{Locale: "en", PluralCount: 3})
	if err != nil || partial.Text != "Bạn có 3 lượt" || partial.Locale != "vi" {
		t.Fatalf("incomplete English plural did not fall back to Vietnamese: %+v, %v", partial, err)
	}

	fallback, err := client.Translate(context.Background(), "greeting", Options{Locale: "en", Params: map[string]any{"Name": "Linh"}})
	if err != nil || fallback.Text != "Xin chào Linh" || fallback.Locale != "vi" {
		t.Fatalf("default-locale fallback = %+v, %v", fallback, err)
	}
	if repository.loadCount("judgify", "greeting") != 1 || repository.loadCount("judgify", "unused") != 0 {
		t.Fatal("client loaded messages outside the requested keys")
	}
}

func TestManagerWritesInvalidateTheCachedKeyAndDeleteOnlyRequestedForm(t *testing.T) {
	repository := newMemoryRepository(
		Entry{Domain: "judgify", Key: "attempts", Locale: "en", Form: FormOne, Value: "one"},
		Entry{Domain: "judgify", Key: "attempts", Locale: "en", Form: FormOther, Value: "old {{.PluralCount}}"},
	)
	shared := newI18nCache(t)
	client := newTestClient(t, repository, shared)
	manager, err := NewManager(repository, shared)
	if err != nil {
		t.Fatal(err)
	}

	first, err := client.Translate(context.Background(), "attempts", Options{Locale: "en", PluralCount: 2})
	if err != nil || first.Text != "old 2" {
		t.Fatalf("initial translation = %+v, %v", first, err)
	}
	updated := Entry{Domain: "judgify", Key: "attempts", Locale: "en", Form: FormOther, Value: "new {{.PluralCount}}"}
	if err := manager.Put(context.Background(), updated); err != nil {
		t.Fatal(err)
	}
	second, err := client.Translate(context.Background(), "attempts", Options{Locale: "en", PluralCount: 2})
	if err != nil || second.Text != "new 2" {
		t.Fatalf("translation after write = %+v, %v", second, err)
	}
	if err := manager.Delete(context.Background(), "judgify", "attempts", "en", FormOne); err != nil {
		t.Fatal(err)
	}
	rows, loadErr := repository.LoadKey(context.Background(), "judgify", "attempts")
	if loadErr != nil || len(rows) != 1 || rows[0].Form != FormOther || rows[0].Value != "new {{.PluralCount}}" {
		t.Fatalf("deleting one form removed its siblings: rows=%+v loadErr=%v", rows, loadErr)
	}
}

func TestClientRejectsMissingTemplateValuesAndUnknownKeys(t *testing.T) {
	repository := newMemoryRepository(Entry{Domain: "judgify", Key: "hello", Locale: "vi", Form: FormOther, Value: "Xin chào {{.Name}}"})
	client := newTestClient(t, repository, newI18nCache(t))
	if _, err := client.Translate(context.Background(), "hello", Options{Locale: "vi"}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("missing required template value error = %v", err)
	}
	if got, err := client.Translate(context.Background(), "missing", Options{Locale: "vi"}); !errors.Is(err, ErrNotFound) || got.Text != "missing" {
		t.Fatalf("missing key result = %+v, %v", got, err)
	}

	wrapped := newTestClient(t, wrappedNotFoundRepository{Repository: repository}, newI18nCache(t))
	if got, err := wrapped.Translate(context.Background(), "missing", Options{Locale: "vi"}); !errors.Is(err, ErrNotFound) || got.Text != "missing" {
		t.Fatalf("wrapped missing key result = %+v, %v", got, err)
	}
}

func TestClientFormatsMoneyNamedParametersWithoutFloatingPointConversion(t *testing.T) {
	repository := newMemoryRepository(Entry{
		Domain: "judgify", Key: "balance", Locale: "en", Form: FormOther,
		Value: "Balance: {{.Amount}}",
	})
	client := newTestClient(t, repository, newI18nCache(t))
	result, err := client.Translate(context.Background(), "balance", Options{
		Locale: "en", Params: map[string]any{"Amount": Money{MinorUnits: 123456, Currency: "USD"}},
	})
	if err != nil || result.Text != "Balance: 1,234.56 USD" {
		t.Fatalf("money translation = %+v, %v; want exact formatted minor units", result, err)
	}
}

func TestManagerRejectsInvalidRowsBeforePersistence(t *testing.T) {
	repository := newMemoryRepository()
	manager, err := NewManager(repository, newI18nCache(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []Entry{
		{Domain: "bad domain", Key: "hello", Locale: "en", Form: FormOther, Value: "Hello"},
		{Domain: "judgify", Key: "hello", Locale: "en", Form: "many-ish", Value: "Hello"},
		{Domain: "judgify", Key: "hello", Locale: "en", Form: FormOther, Value: "{{call .Name}}"},
	} {
		if err := manager.Put(context.Background(), entry); !errors.Is(err, ErrInvalidDefinition) {
			t.Errorf("Put(%+v) error = %v", entry, err)
		}
	}
	if len(repository.entries) != 0 {
		t.Fatal("invalid rows were persisted")
	}
}

func TestManagerListsScopedEntriesAndReportsCoverage(t *testing.T) {
	repository := newMemoryRepository(
		Entry{Domain: "judgify", Key: "greeting", Locale: "en", Form: FormOther, Value: "Hello"},
	)
	repository.page = Page{Entries: []Entry{{Domain: "judgify", Key: "greeting", Locale: "en", Form: FormOther, Value: "Hello"}}}
	repository.domains = []string{"judgify", "payments"}
	repository.coverage = []Coverage{
		{Locale: "vi", Total: 1, Missing: []string{"greeting"}},
		{Locale: "en", Total: 1, Translated: 1, Missing: []string{}},
	}
	manager, err := NewManager(repository, newI18nCache(t))
	if err != nil {
		t.Fatal(err)
	}

	query := Query{Locale: "en", Search: "greet", Limit: 25}
	page, err := manager.List(context.Background(), "judgify", query)
	if err != nil || len(page.Entries) != 1 || repository.lastDomain != "judgify" || repository.lastQuery != query {
		t.Fatalf("List() = %+v, %v; query passed to repository = %q %+v", page, err, repository.lastDomain, repository.lastQuery)
	}
	if _, err := manager.List(context.Background(), "judgify", Query{Search: string([]byte{0xff}), Limit: 1}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("invalid UTF-8 search error = %v", err)
	}
	if _, err := manager.List(context.Background(), "judgify", Query{After: "bad cursor", Limit: 1}); !errors.Is(err, ErrInvalidDefinition) {
		t.Fatalf("invalid cursor error = %v", err)
	}

	domains, err := manager.Domains(context.Background())
	if err != nil || len(domains) != 2 || repository.domainsCalls != 1 {
		t.Fatalf("Domains() = %v, %v; repository calls = %d", domains, err, repository.domainsCalls)
	}

	coverage, err := manager.Coverage(context.Background(), "judgify", []string{"vi", "en"})
	if err != nil || len(coverage) != 2 || coverage[0].Missing[0] != "greeting" || coverage[1].Translated != 1 ||
		repository.lastDomain != "judgify" || len(repository.lastLocales) != 2 || repository.lastLocales[0] != "vi" || repository.lastLocales[1] != "en" {
		t.Fatalf("Coverage() = %+v, %v; repository received domain=%q locales=%v", coverage, err, repository.lastDomain, repository.lastLocales)
	}
	for _, locales := range [][]string{nil, {"en", "en"}, {"en_US"}} {
		if _, err := manager.Coverage(context.Background(), "judgify", locales); !errors.Is(err, ErrInvalidDefinition) {
			t.Errorf("Coverage(locales=%v) error = %v", locales, err)
		}
	}
}

func newTestClient(t *testing.T, repository Repository, shared *cache.Cache) *Client {
	t.Helper()
	client, err := New(context.Background(), settings.I18n{Domain: "judgify", DefaultLocale: "vi"}, ClientConfig{Repository: repository, Cache: shared})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func newI18nCache(t *testing.T) *cache.Cache {
	t.Helper()
	log, err := logger.NewLogger(logger.LoggerConfig{Level: "error"})
	if err != nil {
		t.Fatal(err)
	}
	l1, err := ristretto.New[string, any](ristretto.WithNumCounters(1000), ristretto.WithMaxCost(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	shared, err := cache.New(cache.Config{L1: l1, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(shared.Close)
	return shared
}

type memoryRepository struct {
	mu           sync.Mutex
	entries      map[string]Entry
	loads        map[string]int
	page         Page
	lastQuery    Query
	lastDomain   string
	lastLocales  []string
	domains      []string
	domainsCalls int
	coverage     []Coverage
}

type wrappedNotFoundRepository struct{ Repository }

func (r wrappedNotFoundRepository) LoadKey(ctx context.Context, domain, key string) ([]Entry, error) {
	entries, err := r.Repository.LoadKey(ctx, domain, key)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("repository read: %w", err)
	}
	return entries, err
}

func newMemoryRepository(entries ...Entry) *memoryRepository {
	repository := &memoryRepository{entries: make(map[string]Entry), loads: make(map[string]int)}
	for _, entry := range entries {
		repository.entries[entryIdentity(entry)] = entry
	}
	return repository
}

func (r *memoryRepository) LoadKey(_ context.Context, domain, key string) ([]Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loads[domain+"\x00"+key]++
	entries := make([]Entry, 0)
	for _, entry := range r.entries {
		if entry.Domain == domain && entry.Key == key {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil, ErrNotFound
	}
	return entries, nil
}

func (r *memoryRepository) Put(_ context.Context, entry Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[entryIdentity(entry)] = entry
	return nil
}

func (r *memoryRepository) Delete(_ context.Context, domain, key, locale string, form Form) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	identity := entryIdentity(Entry{Domain: domain, Key: key, Locale: locale, Form: form})
	if _, ok := r.entries[identity]; !ok {
		return ErrNotFound
	}
	delete(r.entries, identity)
	return nil
}

func (r *memoryRepository) List(_ context.Context, domain string, query Query) (Page, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastDomain, r.lastQuery = domain, query
	return r.page, nil
}

func (r *memoryRepository) Domains(context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.domainsCalls++
	return append([]string(nil), r.domains...), nil
}

func (r *memoryRepository) Coverage(_ context.Context, domain string, locales []string) ([]Coverage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastDomain = domain
	r.lastLocales = append([]string(nil), locales...)
	return append([]Coverage(nil), r.coverage...), nil
}

func (r *memoryRepository) loadCount(domain, key string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loads[domain+"\x00"+key]
}

func entryIdentity(entry Entry) string {
	return entry.Domain + "\x00" + entry.Key + "\x00" + entry.Locale + "\x00" + string(entry.Form)
}
