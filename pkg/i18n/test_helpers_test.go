package i18n

import (
	"context"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/common/cache"
	"github.com/huynhanx03/go-common/pkg/common/cache/ristretto"
	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/settings"
	"go.uber.org/zap"
)

type memoryRepository struct {
	mu sync.Mutex

	entries       map[string]Entry
	loads         map[string]int
	putCalls      int
	deleteCalls   int
	listCalls     int
	domainsCalls  int
	coverageCalls int

	loadErr     error
	putErr      error
	deleteErr   error
	listErr     error
	domainsErr  error
	coverageErr error

	page        Page
	domains     []string
	coverage    []Coverage
	lastDomain  string
	lastQuery   Query
	lastLocales []string
}

func newMemoryRepository(entries ...Entry) *memoryRepository {
	repository := &memoryRepository{
		entries: make(map[string]Entry, len(entries)),
		loads:   make(map[string]int),
	}
	for _, entry := range entries {
		repository.entries[entryIdentity(entry)] = entry
	}
	return repository
}

func (repository *memoryRepository) LoadKey(ctx context.Context, domain, key string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.loads[domain+"\x00"+key]++
	if repository.loadErr != nil {
		return nil, repository.loadErr
	}
	entries := make([]Entry, 0)
	for _, entry := range repository.entries {
		if entry.Domain == domain && entry.Key == key {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil, ErrNotFound
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Locale != entries[j].Locale {
			return entries[i].Locale < entries[j].Locale
		}
		return entries[i].Form < entries[j].Form
	})
	return entries, nil
}

func (repository *memoryRepository) Put(ctx context.Context, entry Entry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.putCalls++
	if repository.putErr != nil {
		return repository.putErr
	}
	repository.entries[entryIdentity(entry)] = entry
	return nil
}

func (repository *memoryRepository) Delete(ctx context.Context, domain, key, locale string, form Form) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.deleteCalls++
	if repository.deleteErr != nil {
		return repository.deleteErr
	}
	identity := entryIdentity(Entry{Domain: domain, Key: key, Locale: locale, Form: form})
	if _, exists := repository.entries[identity]; !exists {
		return ErrNotFound
	}
	delete(repository.entries, identity)
	return nil
}

func (repository *memoryRepository) List(ctx context.Context, domain string, query Query) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.listCalls++
	repository.lastDomain = domain
	repository.lastQuery = query
	if repository.listErr != nil {
		return Page{}, repository.listErr
	}
	return clonePage(repository.page), nil
}

func (repository *memoryRepository) Domains(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.domainsCalls++
	if repository.domainsErr != nil {
		return nil, repository.domainsErr
	}
	return append([]string(nil), repository.domains...), nil
}

func (repository *memoryRepository) Coverage(ctx context.Context, domain string, locales []string) ([]Coverage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	repository.coverageCalls++
	repository.lastDomain = domain
	repository.lastLocales = append([]string(nil), locales...)
	if repository.coverageErr != nil {
		return nil, repository.coverageErr
	}
	return append([]Coverage(nil), repository.coverage...), nil
}

func (repository *memoryRepository) loadCount(domain, key string) int {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	return repository.loads[domain+"\x00"+key]
}

func (repository *memoryRepository) rowCount() int {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	return len(repository.entries)
}

func (repository *memoryRepository) rowsFor(domain, key string) []Entry {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	rows := make([]Entry, 0)
	for _, entry := range repository.entries {
		if entry.Domain == domain && entry.Key == key {
			rows = append(rows, entry)
		}
	}
	return rows
}

func entryIdentity(entry Entry) string {
	return entry.Domain + "\x00" + entry.Key + "\x00" + entry.Locale + "\x00" + string(entry.Form)
}

func clonePage(page Page) Page {
	return Page{Entries: append([]Entry(nil), page.Entries...), Next: page.Next}
}

func newI18nTestCache(t *testing.T) *cache.Cache {
	t.Helper()

	log := logger.Wrap(zap.NewNop())
	l1, err := ristretto.New[string, any](
		ristretto.WithNumCounters(1000),
		ristretto.WithMaxCost(1<<20),
		ristretto.WithMetrics(false),
	)
	if err != nil {
		t.Fatalf("create local cache tier: %v", err)
	}
	shared, err := cache.New(cache.Config{L1: l1, Logger: log})
	if err != nil {
		t.Fatalf("create shared cache: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := shared.Shutdown(ctx); err != nil {
			t.Errorf("shutdown shared cache: %v", err)
		}
		if err := log.Shutdown(ctx); err != nil {
			t.Errorf("shutdown test logger: %v", err)
		}
	})
	return shared
}

func newI18nTestClient(t *testing.T, repository Repository, shared *cache.Cache) *Client {
	t.Helper()
	client, err := New(context.Background(), settings.I18n{Domain: "billing", DefaultLocale: "en"}, ClientConfig{
		Repository: repository,
		Cache:      shared,
	})
	if err != nil {
		t.Fatalf("create translation client: %v", err)
	}
	return client
}
