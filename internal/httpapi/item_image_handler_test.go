package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"testing"

	"github.com/Julianfreak/micro-test/internal/inventory"
)

type memoryItemImageRepository struct {
	items  map[string]bool
	images map[int64]inventory.StoredItemImage
	nextID int64
}

func newMemoryItemImageRepository() *memoryItemImageRepository {
	return &memoryItemImageRepository{
		items:  map[string]bool{"SKU-1": true},
		images: make(map[int64]inventory.StoredItemImage),
	}
}

func (r *memoryItemImageRepository) ListImages(_ context.Context, sku string) ([]inventory.ItemImage, error) {
	if !r.items[sku] {
		return nil, inventory.ErrNotFound
	}
	images := make([]inventory.ItemImage, 0)
	for _, image := range r.images {
		if image.SKU == sku {
			images = append(images, image.ItemImage)
		}
	}
	sort.Slice(images, func(i, j int) bool {
		return images[i].ID < images[j].ID
	})
	return images, nil
}

func (r *memoryItemImageRepository) CreateImages(_ context.Context, sku string, images []inventory.NewItemImage) ([]inventory.ItemImage, error) {
	if !r.items[sku] {
		return nil, inventory.ErrNotFound
	}
	created := make([]inventory.ItemImage, 0, len(images))
	for _, image := range images {
		r.nextID++
		stored := inventory.StoredItemImage{
			ItemImage: inventory.ItemImage{
				ID:          r.nextID,
				SKU:         sku,
				ContentType: image.ContentType,
			},
			Data: append([]byte(nil), image.Data...),
		}
		r.images[r.nextID] = stored
		created = append(created, stored.ItemImage)
	}
	return created, nil
}

func (r *memoryItemImageRepository) GetImage(_ context.Context, sku string, imageID int64) (inventory.StoredItemImage, error) {
	image, ok := r.images[imageID]
	if !ok || image.SKU != sku {
		return inventory.StoredItemImage{}, inventory.ErrNotFound
	}
	return image, nil
}

func TestItemImageHandlerUploadsListsAndServesImages(t *testing.T) {
	repository := newMemoryItemImageRepository()
	handler := NewItemImageHandler(repository)
	imageData := []byte("\x89PNG\r\n\x1a\nimage-data")

	request := newImageUploadRequest(t, "SKU-1", map[string][]byte{
		"front.png": imageData,
		"back.png":  imageData,
	})
	response := httptest.NewRecorder()
	handler.Upload(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, want %d; body: %s", response.Code, http.StatusCreated, response.Body)
	}

	var uploaded []inventory.ItemImage
	if err := json.Unmarshal(response.Body.Bytes(), &uploaded); err != nil {
		t.Fatalf("decode uploaded image metadata: %v", err)
	}
	if len(uploaded) != 2 || uploaded[0].ContentType != "image/png" {
		t.Fatalf("uploaded metadata = %+v, want two PNG images", uploaded)
	}

	listRequest := httptest.NewRequest(http.MethodGet, "/items/SKU-1/images", nil)
	listRequest.SetPathValue("sku", "SKU-1")
	listResponse := httptest.NewRecorder()
	handler.List(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list status = %d, want %d", listResponse.Code, http.StatusOK)
	}
	var listed []inventory.ItemImage
	if err := json.Unmarshal(listResponse.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listed image metadata: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("listed image count = %d, want 2", len(listed))
	}

	getRequest := httptest.NewRequest(
		http.MethodGet,
		"/items/SKU-1/images/"+strconv.FormatInt(uploaded[0].ID, 10),
		nil,
	)
	getRequest.SetPathValue("sku", "SKU-1")
	getRequest.SetPathValue("imageID", strconv.FormatInt(uploaded[0].ID, 10))
	getResponse := httptest.NewRecorder()
	handler.Get(getResponse, getRequest)
	if getResponse.Code != http.StatusOK || getResponse.Header().Get("Content-Type") != "image/png" ||
		getResponse.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!bytes.Equal(getResponse.Body.Bytes(), imageData) {
		t.Fatalf("image response status = %d, content type = %q, body = %q",
			getResponse.Code, getResponse.Header().Get("Content-Type"), getResponse.Body.Bytes())
	}
}

func TestItemImageHandlerRejectsInvalidAndOversizedImages(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string][]byte
		wantStatus int
	}{
		{
			name:       "unsupported file type",
			files:      map[string][]byte{"notes.txt": []byte("not an image")},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "more than five files",
			files: map[string][]byte{
				"1.png": []byte("\x89PNG\r\n\x1a\n1"),
				"2.png": []byte("\x89PNG\r\n\x1a\n2"),
				"3.png": []byte("\x89PNG\r\n\x1a\n3"),
				"4.png": []byte("\x89PNG\r\n\x1a\n4"),
				"5.png": []byte("\x89PNG\r\n\x1a\n5"),
				"6.png": []byte("\x89PNG\r\n\x1a\n6"),
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "file over size limit",
			files: map[string][]byte{
				"large.png": append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), maxItemImageSize)...),
			},
			wantStatus: http.StatusRequestEntityTooLarge,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := NewItemImageHandler(newMemoryItemImageRepository())
			request := newImageUploadRequest(t, "SKU-1", test.files)
			response := httptest.NewRecorder()
			handler.Upload(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", response.Code, test.wantStatus, response.Body)
			}
		})
	}
}

func TestItemImageHandlerReturnsNotFoundForUnknownItem(t *testing.T) {
	handler := NewItemImageHandler(newMemoryItemImageRepository())
	request := newImageUploadRequest(t, "missing", map[string][]byte{
		"front.png": []byte("\x89PNG\r\n\x1a\nimage-data"),
	})
	response := httptest.NewRecorder()
	handler.Upload(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusNotFound, response.Body)
	}
}

func newImageUploadRequest(t *testing.T, sku string, files map[string][]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for name, data := range files {
		part, err := writer.CreateFormFile("images", name)
		if err != nil {
			t.Fatalf("create multipart image field: %v", err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatalf("write multipart image: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart form: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/items/%s/images", sku), &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.SetPathValue("sku", sku)
	return request
}
