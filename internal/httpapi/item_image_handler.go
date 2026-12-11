package httpapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/Julianfreak/micro-test/internal/inventory"
)

const (
	maxItemImageSize       = 5 << 20
	maxItemImagesPerUpload = 5
	imageFormMemoryLimit   = 8 << 20
	maxImageRequestSize    = maxItemImagesPerUpload*maxItemImageSize + (1 << 20)
)

var allowedImageTypes = map[string]struct{}{
	"image/jpeg": {},
	"image/png":  {},
	"image/gif":  {},
	"image/webp": {},
}

type ItemImageHandler struct {
	repository inventory.ImageRepository
}

func NewItemImageHandler(repository inventory.ImageRepository) *ItemImageHandler {
	return &ItemImageHandler{repository: repository}
}

// @Summary Upload images for an inventory item
// @Tags inventory
// @Accept mpfd
// @Produce json
// @Param sku path string true "Stock keeping unit"
// @Param images formData file true "Image file; repeat the field for multiple images"
// @Success 201 {array} inventory.ItemImage
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 413 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Security BearerAuth
// @Router /items/{sku}/images [post]
func (h *ItemImageHandler) Upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImageRequestSize)
	parseErr := r.ParseMultipartForm(imageFormMemoryLimit)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if parseErr != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(parseErr, &maxBytesError) {
			writeError(w, http.StatusRequestEntityTooLarge, "image upload exceeds the total request limit")
			return
		}
		if r.MultipartForm == nil {
			writeError(w, http.StatusBadRequest, "invalid multipart image upload")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart image upload")
		return
	}

	files := r.MultipartForm.File["images"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "at least one image is required")
		return
	}
	if len(files) > maxItemImagesPerUpload {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("at most %d images may be uploaded at once", maxItemImagesPerUpload))
		return
	}

	images := make([]inventory.NewItemImage, 0, len(files))
	for _, fileHeader := range files {
		if fileHeader.Size > maxItemImageSize {
			writeError(w, http.StatusRequestEntityTooLarge, "each image must be at most 5 MiB")
			return
		}

		file, err := fileHeader.Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, "could not read uploaded image")
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(file, maxItemImageSize+1))
		closeErr := file.Close()
		if readErr != nil {
			writeError(w, http.StatusBadRequest, "could not read uploaded image")
			return
		}
		if closeErr != nil {
			slog.ErrorContext(r.Context(), "close uploaded item image", "error", closeErr)
			writeError(w, http.StatusInternalServerError, "could not process uploaded image")
			return
		}
		if len(data) == 0 {
			writeError(w, http.StatusBadRequest, "images must not be empty")
			return
		}
		if len(data) > maxItemImageSize {
			writeError(w, http.StatusRequestEntityTooLarge, "each image must be at most 5 MiB")
			return
		}

		contentType := http.DetectContentType(data[:min(len(data), 512)])
		if _, ok := allowedImageTypes[contentType]; !ok {
			writeError(w, http.StatusBadRequest, "only JPEG, PNG, GIF, and WebP images are supported")
			return
		}
		images = append(images, inventory.NewItemImage{
			ContentType: contentType,
			Data:        data,
		})
	}

	created, err := h.repository.CreateImages(r.Context(), r.PathValue("sku"), images)
	if errors.Is(err, inventory.ErrNotFound) {
		writeError(w, http.StatusNotFound, "inventory item not found")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "store inventory item images", "error", err)
		writeError(w, http.StatusInternalServerError, "could not save item images")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, created)
}

// @Summary List images for an inventory item
// @Tags inventory
// @Produce json
// @Param sku path string true "Stock keeping unit"
// @Success 200 {array} inventory.ItemImage
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Security BearerAuth
// @Router /items/{sku}/images [get]
func (h *ItemImageHandler) List(w http.ResponseWriter, r *http.Request) {
	images, err := h.repository.ListImages(r.Context(), r.PathValue("sku"))
	if errors.Is(err, inventory.ErrNotFound) {
		writeError(w, http.StatusNotFound, "inventory item not found")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "list inventory item images", "error", err)
		writeError(w, http.StatusInternalServerError, "could not list item images")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, images)
}

// @Summary Get an image for an inventory item
// @Tags inventory
// @Produce application/octet-stream
// @Param sku path string true "Stock keeping unit"
// @Param imageID path int true "Image ID"
// @Success 200 {file} file
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Security BearerAuth
// @Router /items/{sku}/images/{imageID} [get]
func (h *ItemImageHandler) Get(w http.ResponseWriter, r *http.Request) {
	imageID, err := strconv.ParseInt(r.PathValue("imageID"), 10, 64)
	if err != nil || imageID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid image ID")
		return
	}

	image, err := h.repository.GetImage(r.Context(), r.PathValue("sku"), imageID)
	if errors.Is(err, inventory.ErrNotFound) {
		writeError(w, http.StatusNotFound, "item image not found")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "get inventory item image", "error", err)
		writeError(w, http.StatusInternalServerError, "could not get item image")
		return
	}

	w.Header().Set("Content-Type", image.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(image.Data)))
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(image.Data); err != nil {
		slog.ErrorContext(r.Context(), "write inventory item image", "error", err)
	}
}
