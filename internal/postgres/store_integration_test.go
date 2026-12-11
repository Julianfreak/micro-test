package postgres

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Julianfreak/micro-test/internal/inventory"
)

func TestStorePostgresIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	randomID := make([]byte, 16)
	if _, err := rand.Read(randomID); err != nil {
		t.Fatalf("generate integration-test ID: %v", err)
	}
	suffix := hex.EncodeToString(randomID)
	sku := "integration-" + suffix
	idempotentSKU := "idempotent-" + suffix
	expiredSKU := "expired-" + suffix
	idempotencyKey := "integration-" + suffix
	conflictKey := "integration-conflict-" + suffix

	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := store.db.ExecContext(cleanupCtx,
			`DELETE FROM inventory_items WHERE sku IN ($1, $2, $3)`,
			sku, idempotentSKU, expiredSKU); err != nil {
			t.Errorf("clean up integration-test inventory items: %v", err)
		}
		if _, err := store.db.ExecContext(cleanupCtx,
			`DELETE FROM idempotency_requests WHERE idempotency_key IN ($1, $2)`,
			idempotencyKey, conflictKey); err != nil {
			t.Errorf("clean up integration-test idempotency requests: %v", err)
		}
		if err := store.Close(); err != nil {
			t.Errorf("close PostgreSQL store: %v", err)
		}
	})

	item := inventory.Item{SKU: sku, Name: "Integration item", Quantity: 3}
	created, err := store.Create(ctx, item)
	if err != nil {
		t.Fatalf("create inventory item: %v", err)
	}
	if created.UpdatedAt.IsZero() {
		t.Fatal("created item has no database timestamp")
	}

	got, err := store.Get(ctx, sku)
	if err != nil {
		t.Fatalf("get inventory item: %v", err)
	}
	if got.SKU != item.SKU || got.Name != item.Name || got.Quantity != item.Quantity {
		t.Fatalf("got item %+v, want %+v", got, item)
	}

	items, err := store.List(ctx)
	if err != nil {
		t.Fatalf("list inventory items: %v", err)
	}
	found := false
	for _, listed := range items {
		found = found || listed.SKU == sku
	}
	if !found {
		t.Fatalf("listed inventory does not include %q", sku)
	}

	imageData := []byte("integration image data")
	createdImages, err := store.CreateImages(ctx, sku, []inventory.NewItemImage{
		{ContentType: "image/png", Data: imageData},
		{ContentType: "image/jpeg", Data: []byte("second integration image")},
	})
	if err != nil {
		t.Fatalf("create inventory item images: %v", err)
	}
	if len(createdImages) != 2 {
		t.Fatalf("created image count = %d, want 2", len(createdImages))
	}
	listedImages, err := store.ListImages(ctx, sku)
	if err != nil {
		t.Fatalf("list inventory item images: %v", err)
	}
	if len(listedImages) != 2 || listedImages[0].ID != createdImages[0].ID {
		t.Fatalf("listed images = %+v, want created images %+v", listedImages, createdImages)
	}
	storedImage, err := store.GetImage(ctx, sku, createdImages[0].ID)
	if err != nil {
		t.Fatalf("get inventory item image: %v", err)
	}
	if !bytes.Equal(storedImage.Data, imageData) || storedImage.ContentType != "image/png" {
		t.Fatalf("stored image = %+v, want original image data and content type", storedImage.ItemImage)
	}

	updated, err := store.Update(ctx, sku, inventory.Item{
		SKU: sku, Name: "Updated integration item", Quantity: 8,
	})
	if err != nil {
		t.Fatalf("update inventory item: %v", err)
	}
	if updated.Name != "Updated integration item" || updated.Quantity != 8 {
		t.Fatalf("updated item = %+v", updated)
	}

	if err := store.Delete(ctx, sku); err != nil {
		t.Fatalf("delete inventory item: %v", err)
	}
	if _, err := store.Get(ctx, sku); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("get deleted item error = %v, want %v", err, inventory.ErrNotFound)
	}
	if _, err := store.ListImages(ctx, sku); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("list images for deleted item error = %v, want %v", err, inventory.ErrNotFound)
	}

	idempotentItem := inventory.Item{SKU: idempotentSKU, Name: "Idempotent item", Quantity: 5}
	requestHash := sha256.Sum256([]byte("original request"))
	first, err := store.CreateIdempotently(ctx, idempotencyKey, requestHash, idempotentItem)
	if err != nil {
		t.Fatalf("create idempotently: %v", err)
	}
	replayed, err := store.CreateIdempotently(ctx, idempotencyKey, requestHash, idempotentItem)
	if err != nil {
		t.Fatalf("replay idempotent create: %v", err)
	}
	if replayed != first {
		t.Fatalf("replayed item = %+v, want original %+v", replayed, first)
	}

	changedHash := sha256.Sum256([]byte("changed request"))
	if _, err := store.CreateIdempotently(ctx, idempotencyKey, changedHash, idempotentItem); !errors.Is(err, inventory.ErrIdempotencyKeyReuse) {
		t.Fatalf("changed request error = %v, want %v", err, inventory.ErrIdempotencyKeyReuse)
	}

	if _, err := store.CreateIdempotently(ctx, conflictKey, requestHash, idempotentItem); !errors.Is(err, inventory.ErrConflict) {
		t.Fatalf("duplicate SKU error = %v, want %v", err, inventory.ErrConflict)
	}
	if _, err := store.CreateIdempotently(ctx, conflictKey, requestHash, idempotentItem); !errors.Is(err, inventory.ErrConflict) {
		t.Fatalf("replayed duplicate SKU error = %v, want %v", err, inventory.ErrConflict)
	}

	if _, err := store.db.ExecContext(ctx, `
		UPDATE idempotency_requests
		SET expires_at = CURRENT_TIMESTAMP - INTERVAL '1 second'
		WHERE idempotency_key = $1`, idempotencyKey); err != nil {
		t.Fatalf("expire idempotency request: %v", err)
	}
	expiredItem := inventory.Item{SKU: expiredSKU, Name: "After expiration", Quantity: 2}
	if _, err := store.CreateIdempotently(ctx, idempotencyKey, changedHash, expiredItem); err != nil {
		t.Fatalf("reuse expired idempotency key: %v", err)
	}
}
