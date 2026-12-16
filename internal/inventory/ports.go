package inventory

import "context"

// Repository is the outbound port used by the inventory application service.
type Repository interface {
	List(context.Context) ([]Item, error)
	Get(context.Context, string) (Item, error)
	Create(context.Context, Item) (Item, error)
	CreateIdempotently(context.Context, string, [32]byte, Item) (Item, error)
	Update(context.Context, string, Item) (Item, error)
	Decrement(context.Context, string, int32) (Item, error)
	DecrementIdempotently(context.Context, string, [32]byte, string, int32) (Item, error)
	Delete(context.Context, string) error
}
