//go:build integration

package ent_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/i18n"
	i18nent "github.com/huynhanx03/go-common/pkg/i18n/ent"
	enttest "github.com/huynhanx03/go-common/pkg/testutil/ent"
)

func TestPostgresRowStoreReadsUpsertsAndDeletesTranslationForms(t *testing.T) {
	db, driver := enttest.OpenPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	create := fmt.Sprintf(`CREATE TABLE %s (
		id BIGSERIAL PRIMARY KEY,
		domain VARCHAR(128) NOT NULL,
		key VARCHAR(128) NOT NULL,
		locale VARCHAR(64) NOT NULL,
		form VARCHAR(8) NOT NULL,
		value TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
		CONSTRAINT i18n_translation_unique UNIQUE (domain,key,locale,form)
	)`, i18nent.TableName)
	if _, err := db.ExecContext(ctx, create); err != nil {
		t.Fatal(err)
	}
	store, err := i18nent.NewStore(driver)
	if err != nil {
		t.Fatal(err)
	}
	entries := []i18n.Entry{
		{Domain: "billing", Key: "invoice.items", Locale: "en", Form: i18n.FormOne, Value: "one item"},
		{Domain: "billing", Key: "invoice.items", Locale: "en", Form: i18n.FormOther, Value: "many items"},
		{Domain: "billing", Key: "invoice.items", Locale: "vi", Form: i18n.FormOther, Value: "nhiều mục"},
	}
	for _, entry := range entries {
		if err := store.Put(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	updated := entries[1]
	updated.Value = "{{.PluralCount}} items"
	if err := store.Put(ctx, updated); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadKey(ctx, "billing", "invoice.items")
	if err != nil || len(loaded) != 3 || loaded[1].Value != "{{.PluralCount}} items" {
		t.Fatalf("LoadKey = %+v, %v", loaded, err)
	}
	page, err := store.List(ctx, "billing", i18n.Query{Limit: 2})
	if err != nil || len(page.Entries) != 2 || page.Next == "" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	nextPage, err := store.List(ctx, "billing", i18n.Query{Limit: 2, After: page.Next})
	if err != nil || len(nextPage.Entries) != 1 || nextPage.Entries[0].Locale != "vi" {
		t.Fatalf("next page = %+v, %v", nextPage, err)
	}
	domains, err := store.Domains(ctx)
	if err != nil || len(domains) != 1 || domains[0] != "billing" {
		t.Fatalf("Domains = %v, %v", domains, err)
	}
	coverage, err := store.Coverage(ctx, "billing", []string{"vi", "en"})
	if err != nil || len(coverage) != 2 || coverage[0].Translated != 1 || coverage[1].Translated != 1 {
		t.Fatalf("Coverage = %+v, %v", coverage, err)
	}
	if err := store.Delete(ctx, "billing", "invoice.items", "en", i18n.FormOne); err != nil {
		t.Fatal(err)
	}
	loaded, err = store.LoadKey(ctx, "billing", "invoice.items")
	if err != nil || len(loaded) != 2 {
		t.Fatalf("deleting one form affected sibling rows: %+v, %v", loaded, err)
	}
}
