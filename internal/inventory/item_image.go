package inventory

import (
	"context"
	"time"
)

type NewItemImage struct {
	ContentType string
	Data        []byte
}

type ItemImage struct {
	ID          int64     `json:"id"`
	SKU         string    `json:"sku"`
	ContentType string    `json:"content_type"`
	CreatedAt   time.Time `json:"created_at"`
}

type StoredItemImage struct {
	ItemImage
	Data []byte
}

type ImageRepository interface {
	ListImages(context.Context, string) ([]ItemImage, error)
	CreateImages(context.Context, string, []NewItemImage) ([]ItemImage, error)
	GetImage(context.Context, string, int64) (StoredItemImage, error)
}
