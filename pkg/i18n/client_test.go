package i18n

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestClientTranslateUsesPluralFormsFallbackAndPerKeyCache(t *testing.T) {
	repository := newMemoryRepository(
		Entry{Domain: "billing", Key: "items", Locale: "en", Form: FormOne, Value: "one item"},
		Entry{Domain: "billing", Key: "items", Locale: "en", Form: FormOther, Value: "{{.PluralCount}} items"},
		Entry{Domain: "billing", Key: "greeting", Locale: "en", Form: FormOther, Value: "Hello {{.Name}}"},
	)
	client := newI18nTestClient(t, repository, newI18nTestCache(t))

	for _, test := range []struct {
		count int
		want  string
	}{{count: 1, want: "one item"}, {count: 4, want: "4 items"}} {
		result, err := client.Translate(context.Background(), "items", Options{Locale: "en", PluralCount: test.count})
		if err != nil || result != (Result{Text: test.want, Locale: "en"}) {
			t.Fatalf("Translate(items, %d) = %+v, %v; want %q in en", test.count, result, err, test.want)
		}
	}
	if got := repository.loadCount("billing", "items"); got != 1 {
		t.Fatalf("plural requests loaded the same key %d times, want one cache fill", got)
	}

	fallback, err := client.Translate(context.Background(), "greeting", Options{
		Locale: "fr", Params: map[string]any{"Name": "Linh"},
	})
	if err != nil || fallback != (Result{Text: "Hello Linh", Locale: "en"}) {
		t.Fatalf("Translate(greeting, fr) = %+v, %v; want default-locale fallback", fallback, err)
	}
	if got := repository.loadCount("billing", "greeting"); got != 1 {
		t.Fatalf("fallback request loaded greeting %d times, want one", got)
	}
	if got := repository.loadCount("billing", "unused"); got != 0 {
		t.Fatalf("client loaded an unrequested key %d times", got)
	}
}

func TestClientTranslateRejectsMissingTemplateValuesAndReturnsMissingKey(t *testing.T) {
	repository := newMemoryRepository(Entry{
		Domain: "billing", Key: "greeting", Locale: "en", Form: FormOther, Value: "Hello {{.Name}}",
	})
	client := newI18nTestClient(t, repository, newI18nTestCache(t))

	if _, err := client.Translate(context.Background(), "greeting", Options{Locale: "en"}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Translate() without required template value error = %v, want ErrInvalidParams", err)
	}
	if _, err := client.Translate(context.Background(), "greeting", Options{
		Locale: "en", Params: map[string]any{"Name": math.Inf(1)},
	}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("Translate() with non-finite parameter error = %v, want ErrInvalidParams", err)
	}
	missing, err := client.Translate(context.Background(), "missing", Options{Locale: "fr"})
	if !errors.Is(err, ErrNotFound) || missing != (Result{Text: "missing", Locale: "fr"}) {
		t.Fatalf("Translate(missing) = %+v, %v; want key fallback and ErrNotFound", missing, err)
	}
}

func TestClientTranslateWrapsSourceFailuresAndHonorsCanceledContext(t *testing.T) {
	sourceErr := errors.New("repository unavailable")
	repository := newMemoryRepository()
	repository.loadErr = sourceErr
	client := newI18nTestClient(t, repository, newI18nTestCache(t))

	if _, err := client.Translate(context.Background(), "welcome", Options{Locale: "en"}); !errors.Is(err, ErrSource) || !errors.Is(err, sourceErr) {
		t.Fatalf("Translate() source error = %v, want ErrSource wrapping repository failure", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Translate(ctx, "welcome", Options{Locale: "en"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Translate() canceled error = %v, want context.Canceled", err)
	}
	if got := repository.loadCount("billing", "welcome"); got != 1 {
		t.Fatalf("canceled call reached repository; load count = %d, want only the initial call", got)
	}
}
