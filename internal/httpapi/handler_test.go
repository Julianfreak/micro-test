package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Julianfreak/micro-test/internal/inventory"
)

type fakeUseCases struct {
	items        map[string]inventory.Item
	idempotency  map[string]fakeIdempotencyRecord
	createErr    error
	listErr      error
	getErr       error
	updateErr    error
	decrementErr error
	deleteErr    error
}

type fakeIdempotencyRecord struct {
	hash [32]byte
	item inventory.Item
	err  error
}

func newFakeUseCases() *fakeUseCases {
	return &fakeUseCases{
		items:       make(map[string]inventory.Item),
		idempotency: make(map[string]fakeIdempotencyRecord),
	}
}

func (s *fakeUseCases) List(context.Context) ([]inventory.Item, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	items := make([]inventory.Item, 0, len(s.items))
	for _, item := range s.items {
		items = append(items, item)
	}
	return items, nil
}

func (s *fakeUseCases) Get(_ context.Context, sku string) (inventory.Item, error) {
	if s.getErr != nil {
		return inventory.Item{}, s.getErr
	}
	item, ok := s.items[sku]
	if !ok {
		return inventory.Item{}, inventory.ErrNotFound
	}
	return item, nil
}

func (s *fakeUseCases) Create(_ context.Context, item inventory.Item) (inventory.Item, error) {
	if s.createErr != nil {
		return inventory.Item{}, s.createErr
	}
	if _, ok := s.items[item.SKU]; ok {
		return inventory.Item{}, inventory.ErrConflict
	}
	s.items[item.SKU] = item
	return item, nil
}

func (s *fakeUseCases) CreateIdempotently(ctx context.Context, key string, requestHash [32]byte, item inventory.Item) (inventory.Item, error) {
	if previous, ok := s.idempotency[key]; ok {
		if previous.hash != requestHash {
			return inventory.Item{}, inventory.ErrIdempotencyKeyReuse
		}
		return previous.item, previous.err
	}
	created, err := s.Create(ctx, item)
	if errors.Is(err, inventory.ErrConflict) {
		s.idempotency[key] = fakeIdempotencyRecord{hash: requestHash, err: err}
		return inventory.Item{}, err
	}
	if err != nil {
		return inventory.Item{}, err
	}
	s.idempotency[key] = fakeIdempotencyRecord{hash: requestHash, item: created}
	return created, nil
}

func (s *fakeUseCases) Update(_ context.Context, sku string, item inventory.Item) (inventory.Item, error) {
	if s.updateErr != nil {
		return inventory.Item{}, s.updateErr
	}
	if _, ok := s.items[sku]; !ok {
		return inventory.Item{}, inventory.ErrNotFound
	}
	s.items[sku] = item
	return item, nil
}

func (s *fakeUseCases) Decrement(_ context.Context, sku string, quantity int32) (inventory.Item, error) {
	if s.decrementErr != nil {
		return inventory.Item{}, s.decrementErr
	}
	item, ok := s.items[sku]
	if !ok {
		return inventory.Item{}, inventory.ErrNotFound
	}
	if item.Quantity < quantity {
		return inventory.Item{}, inventory.ErrInsufficientStock
	}
	item.Quantity -= quantity
	s.items[sku] = item
	return item, nil
}

func (s *fakeUseCases) DecrementIdempotently(ctx context.Context, key string, requestHash [32]byte, sku string, quantity int32) (inventory.Item, error) {
	if previous, ok := s.idempotency[key]; ok {
		if previous.hash != requestHash {
			return inventory.Item{}, inventory.ErrIdempotencyKeyReuse
		}
		return previous.item, previous.err
	}
	item, err := s.Decrement(ctx, sku, quantity)
	s.idempotency[key] = fakeIdempotencyRecord{hash: requestHash, item: item, err: err}
	return item, err
}

func (s *fakeUseCases) Delete(_ context.Context, sku string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if _, ok := s.items[sku]; !ok {
		return inventory.ErrNotFound
	}
	delete(s.items, sku)
	return nil
}

type fakeReadiness struct {
	err error
}

func (r fakeReadiness) PingContext(context.Context) error {
	return r.err
}

func TestHandlerCreateAndGetItem(t *testing.T) {
	service := newFakeUseCases()
	handler := NewHandler(service, fakeReadiness{}).Routes()
	body := `{"sku":"SKU-1","name":"Widget","quantity":4}`

	create := httptest.NewRecorder()
	handler.ServeHTTP(create, httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(body)))
	if create.Code != http.StatusCreated {
		t.Fatalf("POST /items status = %d, want %d; body: %s", create.Code, http.StatusCreated, create.Body)
	}

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/items/SKU-1", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET /items/SKU-1 status = %d, want %d; body: %s", get.Code, http.StatusOK, get.Body)
	}
	var item inventory.Item
	if err := json.Unmarshal(get.Body.Bytes(), &item); err != nil {
		t.Fatalf("decode item response: %v", err)
	}
	if item.SKU != "SKU-1" || item.Quantity != 4 {
		t.Fatalf("unexpected item response: %+v", item)
	}
}

func TestHandlerCreateReplaysIdempotentResponse(t *testing.T) {
	handler := NewHandler(newFakeUseCases(), fakeReadiness{}).Routes()
	body := `{"sku":"SKU-1","name":"Widget","quantity":4}`

	sendCreate := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(body))
		request.Header.Set("Idempotency-Key", "request-1")
		handler.ServeHTTP(response, request)
		return response
	}

	first := sendCreate(body)
	replayed := sendCreate(`{"quantity":4,"name":"Widget","sku":"SKU-1"}`)
	if first.Code != http.StatusCreated || replayed.Code != http.StatusCreated {
		t.Fatalf("statuses = (%d, %d), want (%d, %d)", first.Code, replayed.Code, http.StatusCreated, http.StatusCreated)
	}
	if first.Body.String() != replayed.Body.String() {
		t.Fatalf("replayed response = %q, want original response %q", replayed.Body.String(), first.Body.String())
	}

	changed := sendCreate(`{"sku":"SKU-1","name":"Different widget","quantity":4}`)
	if changed.Code != http.StatusConflict {
		t.Fatalf("same key with changed request status = %d, want %d", changed.Code, http.StatusConflict)
	}
}

func TestHandlerRejectsInvalidIdempotencyKey(t *testing.T) {
	handler := NewHandler(newFakeUseCases(), fakeReadiness{}).Routes()
	request := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(
		`{"sku":"SKU-1","name":"Widget","quantity":4}`))
	request.Header.Set("Idempotency-Key", strings.Repeat("x", 256))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestHandlerListItems(t *testing.T) {
	tests := []struct {
		name    string
		listErr error
		want    int
	}{
		{name: "success", want: http.StatusOK},
		{name: "application failure", listErr: errors.New("storage unavailable"), want: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.listErr = test.listErr
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/items", nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

func TestHandlerGetMapsMissingAndUnexpectedErrors(t *testing.T) {
	tests := []struct {
		name   string
		getErr error
		seed   bool
		want   int
	}{
		{name: "not found", want: http.StatusNotFound},
		{name: "application failure", getErr: errors.New("storage unavailable"), want: http.StatusInternalServerError},
		{name: "success", seed: true, want: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.getErr = test.getErr
			if test.seed {
				service.items["SKU-1"] = inventory.Item{SKU: "SKU-1", Name: "Widget", Quantity: 2}
			}
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/items/SKU-1", nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

func TestHandlerMapsApplicationErrorsToHTTPStatuses(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "invalid input", err: inventory.ErrInvalid, want: http.StatusBadRequest},
		{name: "duplicate SKU", err: inventory.ErrConflict, want: http.StatusConflict},
		{name: "unexpected application failure", err: errors.New("storage unavailable"), want: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.createErr = test.err
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/items",
				strings.NewReader(`{"sku":"SKU-1","name":"Widget","quantity":1}`))

			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

func TestHandlerUpdateMapsApplicationErrors(t *testing.T) {
	tests := []struct {
		name      string
		updateErr error
		seed      bool
		want      int
	}{
		{name: "invalid input", updateErr: inventory.ErrInvalid, want: http.StatusBadRequest},
		{name: "not found", want: http.StatusNotFound},
		{name: "application failure", updateErr: errors.New("storage unavailable"), seed: true, want: http.StatusInternalServerError},
		{name: "success", seed: true, want: http.StatusOK},
	}
	body := `{"sku":"SKU-1","name":"Updated widget","quantity":5}`

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.updateErr = test.updateErr
			if test.seed {
				service.items["SKU-1"] = inventory.Item{SKU: "SKU-1", Name: "Widget", Quantity: 2}
			}
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/items/SKU-1", strings.NewReader(body))
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

func TestHandlerDecrementMapsErrorsAndReturnsUpdatedItem(t *testing.T) {
	tests := []struct {
		name         string
		decrementErr error
		seed         bool
		body         string
		want         int
		quantity     int32
	}{
		{name: "invalid quantity", decrementErr: inventory.ErrInvalid, body: `{"quantity":0}`, want: http.StatusBadRequest},
		{name: "missing item", decrementErr: inventory.ErrNotFound, body: `{"quantity":1}`, want: http.StatusNotFound},
		{name: "insufficient stock", decrementErr: inventory.ErrInsufficientStock, seed: true, body: `{"quantity":3}`, want: http.StatusConflict},
		{name: "success", seed: true, body: `{"quantity":2}`, want: http.StatusOK, quantity: 3},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.decrementErr = test.decrementErr
			if test.seed {
				service.items["SKU-1"] = inventory.Item{SKU: "SKU-1", Name: "Widget", Quantity: 5}
			}
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/items/SKU-1/decrement", strings.NewReader(test.body))
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
			if test.want == http.StatusOK {
				var item inventory.Item
				if err := json.Unmarshal(response.Body.Bytes(), &item); err != nil {
					t.Fatalf("decode response: %v", err)
				}
				if item.Quantity != test.quantity {
					t.Errorf("response quantity = %d, want %d", item.Quantity, test.quantity)
				}
			}
		})
	}
}

func TestHandlerDecrementReplaysIdempotentResponse(t *testing.T) {
	service := newFakeUseCases()
	service.items["SKU-1"] = inventory.Item{SKU: "SKU-1", Name: "Widget", Quantity: 5}
	handler := NewHandler(service, fakeReadiness{}).Routes()

	sendDecrement := func(quantity string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(
			http.MethodPost,
			"/items/SKU-1/decrement",
			strings.NewReader(`{"quantity":`+quantity+`}`),
		)
		request.Header.Set("Idempotency-Key", "decrement-1")
		handler.ServeHTTP(response, request)
		return response
	}

	first := sendDecrement("2")
	replayed := sendDecrement("2")
	if first.Code != http.StatusOK || replayed.Code != http.StatusOK {
		t.Fatalf("statuses = (%d, %d), want (%d, %d)", first.Code, replayed.Code, http.StatusOK, http.StatusOK)
	}
	if first.Body.String() != replayed.Body.String() {
		t.Fatalf("replayed response = %q, want original response %q", replayed.Body.String(), first.Body.String())
	}
	if service.items["SKU-1"].Quantity != 3 {
		t.Fatalf("stock after replay = %d, want 3", service.items["SKU-1"].Quantity)
	}

	changed := sendDecrement("1")
	if changed.Code != http.StatusConflict {
		t.Fatalf("same key with changed quantity status = %d, want %d", changed.Code, http.StatusConflict)
	}
}

func TestHandlerDeleteMapsApplicationErrors(t *testing.T) {
	tests := []struct {
		name      string
		deleteErr error
		seed      bool
		want      int
	}{
		{name: "not found", want: http.StatusNotFound},
		{name: "application failure", deleteErr: errors.New("storage unavailable"), seed: true, want: http.StatusInternalServerError},
		{name: "success", seed: true, want: http.StatusNoContent},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			service := newFakeUseCases()
			service.deleteErr = test.deleteErr
			if test.seed {
				service.items["SKU-1"] = inventory.Item{SKU: "SKU-1", Name: "Widget", Quantity: 2}
			}
			handler := NewHandler(service, fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/items/SKU-1", nil))
			if response.Code != test.want {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.want, response.Body)
			}
		})
	}
}

func TestHandlerRejectsMalformedJSON(t *testing.T) {
	handler := NewHandler(newFakeUseCases(), fakeReadiness{}).Routes()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"sku":`)))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestHandlerRejectsUnknownAndOversizedJSON(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "unknown field", body: `{"sku":"SKU-1","name":"Widget","quantity":1,"extra":true}`},
		{name: "multiple values", body: `{"sku":"SKU-1","name":"Widget","quantity":1} {}`},
		{name: "oversized body", body: `{"name":"` + strings.Repeat("x", 1<<20) + `"}`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewHandler(newFakeUseCases(), fakeReadiness{}).Routes()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(test.body)))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestHandlerLiveness(t *testing.T) {
	handler := NewHandler(newFakeUseCases(), fakeReadiness{}).Routes()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
}

func TestHandlerReadinessReportsDependencyFailure(t *testing.T) {
	handler := NewHandler(newFakeUseCases(), fakeReadiness{err: errors.New("database unavailable")}).Routes()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}
