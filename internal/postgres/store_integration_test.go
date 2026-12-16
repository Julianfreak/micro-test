package postgres

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sync"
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
	concurrentSKU := "concurrent-" + suffix
	retrySKU := "retry-" + suffix
	lateSKU := "late-" + suffix
	concurrentIdempotentSKU := "concurrent-idempotent-" + suffix
	idempotencyKey := "integration-" + suffix
	conflictKey := "integration-conflict-" + suffix
	decrementKey := "decrement-" + suffix
	insufficientKey := "insufficient-" + suffix
	notFoundKey := "not-found-" + suffix
	concurrentIdempotencyKey := "concurrent-decrement-" + suffix

	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := store.db.ExecContext(cleanupCtx,
			`DELETE FROM inventory_items WHERE sku IN ($1, $2, $3, $4, $5, $6, $7)`,
			sku, idempotentSKU, expiredSKU, concurrentSKU, retrySKU, lateSKU, concurrentIdempotentSKU); err != nil {
			t.Errorf("clean up integration-test inventory items: %v", err)
		}
		if _, err := store.db.ExecContext(cleanupCtx,
			`DELETE FROM idempotency_requests WHERE idempotency_key IN ($1, $2, $3, $4, $5, $6)`,
			idempotencyKey, conflictKey, decrementKey, insufficientKey, notFoundKey, concurrentIdempotencyKey); err != nil {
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

	decrementHash := sha256.Sum256([]byte("decrement by two"))
	firstDecrement, err := store.DecrementIdempotently(ctx, decrementKey, decrementHash, idempotentSKU, 2)
	if err != nil {
		t.Fatalf("decrement idempotently: %v", err)
	}
	replayedDecrement, err := store.DecrementIdempotently(ctx, decrementKey, decrementHash, idempotentSKU, 2)
	if err != nil {
		t.Fatalf("replay idempotent decrement: %v", err)
	}
	if replayedDecrement != firstDecrement || replayedDecrement.Quantity != 3 {
		t.Fatalf("replayed decrement = %+v, want original result %+v", replayedDecrement, firstDecrement)
	}
	if _, err := store.DecrementIdempotently(ctx, decrementKey, changedHash, idempotentSKU, 1); !errors.Is(err, inventory.ErrIdempotencyKeyReuse) {
		t.Fatalf("changed decrement request error = %v, want %v", err, inventory.ErrIdempotencyKeyReuse)
	}

	insufficientHash := sha256.Sum256([]byte("decrement beyond stock"))
	if _, err := store.DecrementIdempotently(ctx, insufficientKey, insufficientHash, idempotentSKU, 4); !errors.Is(err, inventory.ErrInsufficientStock) {
		t.Fatalf("insufficient-stock decrement error = %v, want %v", err, inventory.ErrInsufficientStock)
	}
	if _, err := store.Update(ctx, idempotentSKU, inventory.Item{
		SKU: idempotentSKU, Name: "Idempotent item", Quantity: 6,
	}); err != nil {
		t.Fatalf("increase stock after insufficient decrement: %v", err)
	}
	if _, err := store.DecrementIdempotently(ctx, insufficientKey, insufficientHash, idempotentSKU, 4); !errors.Is(err, inventory.ErrInsufficientStock) {
		t.Fatalf("replayed insufficient-stock decrement error = %v, want %v", err, inventory.ErrInsufficientStock)
	}
	afterInsufficientReplay, err := store.Get(ctx, idempotentSKU)
	if err != nil {
		t.Fatalf("get item after insufficient decrement replay: %v", err)
	}
	if afterInsufficientReplay.Quantity != 6 {
		t.Errorf("stock after insufficient decrement replay = %d, want 6", afterInsufficientReplay.Quantity)
	}

	notFoundHash := sha256.Sum256([]byte("decrement missing item"))
	if _, err := store.DecrementIdempotently(ctx, notFoundKey, notFoundHash, lateSKU, 1); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("missing-item decrement error = %v, want %v", err, inventory.ErrNotFound)
	}
	if _, err := store.Create(ctx, inventory.Item{SKU: lateSKU, Name: "Late item", Quantity: 3}); err != nil {
		t.Fatalf("create item after not-found decrement: %v", err)
	}
	if _, err := store.DecrementIdempotently(ctx, notFoundKey, notFoundHash, lateSKU, 1); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("replayed not-found decrement error = %v, want %v", err, inventory.ErrNotFound)
	}
	lateItem, err := store.Get(ctx, lateSKU)
	if err != nil {
		t.Fatalf("get item after not-found decrement replay: %v", err)
	}
	if lateItem.Quantity != 3 {
		t.Errorf("stock after not-found decrement replay = %d, want 3", lateItem.Quantity)
	}

	if _, err := store.Create(ctx, inventory.Item{
		SKU: concurrentIdempotentSKU, Name: "Concurrent idempotent item", Quantity: 5,
	}); err != nil {
		t.Fatalf("create concurrent idempotent item: %v", err)
	}
	const concurrentReplays = 20
	concurrentHash := sha256.Sum256([]byte("concurrent decrement"))
	type idempotentDecrementResult struct {
		item inventory.Item
		err  error
	}
	replayStart := make(chan struct{})
	replayResults := make(chan idempotentDecrementResult, concurrentReplays)
	var replayWorkers sync.WaitGroup
	var replayReady sync.WaitGroup
	replayReady.Add(concurrentReplays)
	for range concurrentReplays {
		replayWorkers.Add(1)
		go func() {
			defer replayWorkers.Done()
			replayReady.Done()
			<-replayStart
			item, err := store.DecrementIdempotently(
				ctx, concurrentIdempotencyKey, concurrentHash, concurrentIdempotentSKU, 1,
			)
			replayResults <- idempotentDecrementResult{item: item, err: err}
		}()
	}
	replayReady.Wait()
	close(replayStart)
	replayWorkers.Wait()
	close(replayResults)

	var firstReplay inventory.Item
	var replayObserved bool
	for result := range replayResults {
		if result.err != nil {
			t.Errorf("concurrent idempotent decrement error = %v", result.err)
			continue
		}
		if !replayObserved {
			firstReplay = result.item
			replayObserved = true
		} else if result.item != firstReplay {
			t.Errorf("concurrent replay = %+v, want original result %+v", result.item, firstReplay)
		}
		if result.item.Quantity != 4 {
			t.Errorf("concurrent replay quantity = %d, want 4", result.item.Quantity)
		}
	}
	concurrentIdempotentItem, err := store.Get(ctx, concurrentIdempotentSKU)
	if err != nil {
		t.Fatalf("get concurrently idempotent item: %v", err)
	}
	if concurrentIdempotentItem.Quantity != 4 {
		t.Errorf("stock after concurrent idempotent retries = %d, want 4", concurrentIdempotentItem.Quantity)
	}

	const initialStock int32 = 5
	const concurrentDecrements = 20
	if _, err := store.Create(ctx, inventory.Item{
		SKU: concurrentSKU, Name: "Concurrent item", Quantity: initialStock,
	}); err != nil {
		t.Fatalf("create concurrent inventory item: %v", err)
	}

	type decrementResult struct {
		err error
	}
	start := make(chan struct{})
	results := make(chan decrementResult, concurrentDecrements)
	var workers sync.WaitGroup
	var ready sync.WaitGroup
	ready.Add(concurrentDecrements)
	for range concurrentDecrements {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ready.Done()
			<-start
			_, err := store.Decrement(ctx, concurrentSKU, 1)
			results <- decrementResult{err: err}
		}()
	}
	ready.Wait()
	close(start)
	workers.Wait()
	close(results)

	var succeeded, rejected int32
	for result := range results {
		switch {
		case result.err == nil:
			succeeded++
		case errors.Is(result.err, inventory.ErrInsufficientStock):
			rejected++
		default:
			t.Errorf("concurrent Decrement() error = %v, want success or insufficient stock", result.err)
		}
	}
	if succeeded != initialStock {
		t.Errorf("successful concurrent decrements = %d, want %d", succeeded, initialStock)
	}
	expectedRejected := int32(concurrentDecrements) - initialStock
	if rejected != expectedRejected {
		t.Errorf("rejected concurrent decrements = %d, want %d", rejected, expectedRejected)
	}
	remaining, err := store.Get(ctx, concurrentSKU)
	if err != nil {
		t.Fatalf("get concurrently decremented item: %v", err)
	}
	if remaining.Quantity != 0 {
		t.Errorf("stock after concurrent decrements = %d, want 0", remaining.Quantity)
	}
}
