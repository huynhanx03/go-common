package gin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	ginframework "github.com/gin-gonic/gin"
	"github.com/huynhanx03/go-common/pkg/common/cache"
	"github.com/huynhanx03/go-common/pkg/common/cache/ristretto"
	"github.com/huynhanx03/go-common/pkg/i18n"
	"github.com/huynhanx03/go-common/pkg/logger"
	"github.com/huynhanx03/go-common/pkg/settings"
)

func TestTranslationAPIListsWritesDeletesAndScopesEachDomain(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	repository := newAPITestRepository(
		i18n.Entry{Domain: "judgify", Key: "greeting", Locale: "vi", Form: i18n.FormOther, Value: "Xin chào"},
		i18n.Entry{Domain: "other", Key: "name", Locale: "en", Form: i18n.FormOther, Value: "Other"},
	)
	shared := newAPITestCache(t)
	manager, err := i18n.NewManager(repository, shared)
	if err != nil {
		t.Fatal(err)
	}
	var authorized []string
	authorizer := AuthorizerFunc(func(_ context.Context, domain, action string) error {
		authorized = append(authorized, domain+":"+action)
		if domain == "other" {
			return ErrForbidden
		}
		return nil
	})
	handler, err := New(manager, authorizer)
	if err != nil {
		t.Fatal(err)
	}
	router := ginframework.New()
	handler.RegisterRoutes(router)

	response := perform(router, http.MethodGet, basePath, "")
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `["judgify"]` {
		t.Fatalf("domain list response = %d %s", response.Code, response.Body.String())
	}
	response = perform(router, http.MethodGet, basePath+"/judgify/entries?locale=vi", "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Xin chào") {
		t.Fatalf("entry list response = %d %s", response.Code, response.Body.String())
	}
	response = perform(router, http.MethodPut, basePath+"/judgify/entries", `{"key":"greeting","locale":"en","form":"other","value":"Hello {{.Name}}"}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("put response = %d %s", response.Code, response.Body.String())
	}
	response = perform(router, http.MethodGet, basePath+"/judgify/coverage?locales=vi,en", "")
	if response.Code != http.StatusOK {
		t.Fatalf("coverage response = %d %s", response.Code, response.Body.String())
	}
	var coverage []i18n.Coverage
	if err := json.Unmarshal(response.Body.Bytes(), &coverage); err != nil || len(coverage) != 2 || coverage[0].Total != 1 || coverage[1].Translated != 1 {
		t.Fatalf("coverage payload = %+v, %v", coverage, err)
	}
	response = perform(router, http.MethodDelete, basePath+"/judgify/entries/greeting/en/other", "")
	if response.Code != http.StatusNoContent {
		t.Fatalf("delete response = %d %s", response.Code, response.Body.String())
	}
	response = perform(router, http.MethodGet, basePath+"/other/entries", "")
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-domain read response = %d %s", response.Code, response.Body.String())
	}
	if len(authorized) < 5 || authorized[len(authorized)-1] != "other:"+ActionDomainRead {
		t.Fatalf("authorization did not receive each domain/action: %v", authorized)
	}
}

func TestTranslationAPIRejectsMalformedInputAndMissingAuthorization(t *testing.T) {
	ginframework.SetMode(ginframework.TestMode)
	repository := newAPITestRepository()
	shared := newAPITestCache(t)
	manager, err := i18n.NewManager(repository, shared)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(manager, AuthorizerFunc(func(context.Context, string, string) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	router := ginframework.New()
	handler.RegisterRoutes(router)
	response := perform(router, http.MethodPut, basePath+"/judgify/entries", `{"key":"bad","locale":"en","form":"other","value":"{{.Name | printf}}"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid template response = %d %s", response.Code, response.Body.String())
	}
	response = perform(router, http.MethodGet, basePath+"/bad%20domain/entries", "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid domain response = %d %s", response.Code, response.Body.String())
	}
}

func perform(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func newAPITestCache(t *testing.T) *cache.Cache {
	t.Helper()
	log, err := logger.NewLogger(settings.Logger{Level: "error"})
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
	t.Cleanup(func() { _ = shared.Shutdown(context.Background()) })
	return shared
}

type apiTestRepository struct {
	mu      sync.Mutex
	entries map[string]i18n.Entry
}

func newAPITestRepository(entries ...i18n.Entry) *apiTestRepository {
	repository := &apiTestRepository{entries: make(map[string]i18n.Entry)}
	for _, entry := range entries {
		repository.entries[apiEntryKey(entry)] = entry
	}
	return repository
}

func (r *apiTestRepository) LoadKey(_ context.Context, domain, key string) ([]i18n.Entry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries := make([]i18n.Entry, 0)
	for _, entry := range r.entries {
		if entry.Domain == domain && entry.Key == key {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil, i18n.ErrNotFound
	}
	return entries, nil
}

func (r *apiTestRepository) Put(_ context.Context, entry i18n.Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[apiEntryKey(entry)] = entry
	return nil
}

func (r *apiTestRepository) Delete(_ context.Context, domain, key, locale string, form i18n.Form) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	identity := apiEntryKey(i18n.Entry{Domain: domain, Key: key, Locale: locale, Form: form})
	if _, ok := r.entries[identity]; !ok {
		return i18n.ErrNotFound
	}
	delete(r.entries, identity)
	return nil
}

func (r *apiTestRepository) List(_ context.Context, domain string, query i18n.Query) (i18n.Page, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	page := i18n.Page{Entries: make([]i18n.Entry, 0)}
	for _, entry := range r.entries {
		if entry.Domain != domain || query.Locale != "" && entry.Locale != query.Locale || query.Search != "" && !strings.Contains(entry.Key, query.Search) {
			continue
		}
		page.Entries = append(page.Entries, entry)
	}
	sort.Slice(page.Entries, func(i, j int) bool { return apiEntryKey(page.Entries[i]) < apiEntryKey(page.Entries[j]) })
	return page, nil
}

func (r *apiTestRepository) Domains(context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	set := make(map[string]struct{})
	for _, entry := range r.entries {
		set[entry.Domain] = struct{}{}
	}
	domains := make([]string, 0, len(set))
	for domain := range set {
		domains = append(domains, domain)
	}
	sort.Strings(domains)
	return domains, nil
}

func (r *apiTestRepository) Coverage(_ context.Context, domain string, locales []string) ([]i18n.Coverage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make(map[string]struct{})
	for _, entry := range r.entries {
		if entry.Domain == domain {
			keys[entry.Key] = struct{}{}
		}
	}
	result := make([]i18n.Coverage, 0, len(locales))
	for _, locale := range locales {
		item := i18n.Coverage{Locale: locale, Total: len(keys), Missing: make([]string, 0)}
		for key := range keys {
			if _, exists := r.entries[apiEntryKey(i18n.Entry{Domain: domain, Key: key, Locale: locale, Form: i18n.FormOther})]; exists {
				item.Translated++
			} else {
				item.Missing = append(item.Missing, key)
			}
		}
		result = append(result, item)
	}
	return result, nil
}

func apiEntryKey(entry i18n.Entry) string {
	return entry.Domain + "\x00" + entry.Key + "\x00" + entry.Locale + "\x00" + string(entry.Form)
}

var _ i18n.Repository = (*apiTestRepository)(nil)
