package memory

import (
	"context"
	"slices"
	"sync"

	"github.com/masesmirnov/express-orders/internal/order"
)

type ownedAddress struct {
	order.Address
	customerID int64
}

type AddressRepository struct {
	mu     sync.RWMutex
	items  []ownedAddress
	nextID int64
}

func NewAddressRepository() *AddressRepository {
	return &AddressRepository{nextID: 1}
}

func (r *AddressRepository) Add(_ context.Context, customerID int64, value order.Address) (order.Address, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	owned := 0
	for _, item := range r.items {
		if item.customerID == customerID {
			owned++
		}
	}
	if owned >= order.MaxAddresses {
		return order.Address{}, order.ErrTooManyAddresses
	}

	value.ID = r.nextID
	r.nextID++
	r.items = append(r.items, ownedAddress{Address: value, customerID: customerID})
	return value, nil
}

func (r *AddressRepository) Get(_ context.Context, customerID, id int64) (order.Address, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	index := r.indexOf(customerID, id)
	if index < 0 {
		return order.Address{}, order.ErrAddressNotFound
	}
	return r.items[index].Address, nil
}

func (r *AddressRepository) List(_ context.Context, customerID int64) ([]order.Address, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	addresses := make([]order.Address, 0)
	for _, item := range r.items {
		if item.customerID == customerID {
			addresses = append(addresses, item.Address)
		}
	}
	return addresses, nil
}

func (r *AddressRepository) Delete(_ context.Context, customerID, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	index := r.indexOf(customerID, id)
	if index < 0 {
		return order.ErrAddressNotFound
	}
	r.items = slices.Delete(r.items, index, index+1)
	return nil
}

func (r *AddressRepository) indexOf(customerID, id int64) int {
	return slices.IndexFunc(r.items, func(item ownedAddress) bool {
		return item.customerID == customerID && item.ID == id
	})
}
