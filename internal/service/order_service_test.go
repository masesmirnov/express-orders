package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/service"
)

var (
	errStorage = errors.New("storage is unavailable")
	customer   = order.Actor{UserID: 1}
	operator   = order.Actor{UserID: 100, Operator: true}
)

type fakeRepository struct {
	mu        sync.Mutex
	orders    []order.Order
	createErr error
	listErr   error
	updateErr error
	conflicts int

	hideKeyOnce bool
	filter      order.ListFilter

	scheduleErr error
	scheduled   []string
	dropped     []string
	bought      []order.CartItem
}

func (r *fakeRepository) BoughtCartItems(context.Context, int64) ([]order.CartItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return slices.Clone(r.bought), nil
}

func (r *fakeRepository) ScheduleRelease(_ context.Context, reservationID string, _ time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.scheduleErr != nil {
		return r.scheduleErr
	}
	r.scheduled = append(r.scheduled, reservationID)
	return nil
}

func (r *fakeRepository) DropRelease(_ context.Context, reservationID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.dropped = append(r.dropped, reservationID)
	return nil
}

func (r *fakeRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.createErr != nil {
		return order.Order{}, r.createErr
	}
	if value.IdempotencyKey != "" && r.indexOfKey(value.CustomerID, value.IdempotencyKey) >= 0 {
		return order.Order{}, order.ErrDuplicateRequest
	}
	value.ID = int64(len(r.orders) + 1)
	r.orders = append(r.orders, value)
	r.bought = append(r.bought, value.FromCart...)
	return value, nil
}

func (r *fakeRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id < 1 || id > int64(len(r.orders)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	found := r.orders[id-1]
	found.History = slices.Clone(found.History)
	return found, nil
}

func (r *fakeRepository) GetByIdempotencyKey(_ context.Context, customerID int64, key string) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.hideKeyOnce {
		r.hideKeyOnce = false
		return order.Order{}, order.ErrOrderNotFound
	}
	index := r.indexOfKey(customerID, key)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	return r.orders[index], nil
}

func (r *fakeRepository) indexOfKey(customerID int64, key string) int {
	return slices.IndexFunc(r.orders, func(item order.Order) bool {
		return item.CustomerID == customerID && item.IdempotencyKey == key
	})
}

func (r *fakeRepository) List(_ context.Context, filter order.ListFilter) ([]order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.listErr != nil {
		return nil, r.listErr
	}
	r.filter = filter
	return r.orders, nil
}

func (r *fakeRepository) Update(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.updateErr != nil {
		return order.Order{}, r.updateErr
	}
	if value.ID < 1 || value.ID > int64(len(r.orders)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if r.conflicts > 0 {
		r.conflicts--
		return order.Order{}, order.ErrConcurrentUpdate
	}
	if r.orders[value.ID-1].Version != value.Version {
		return order.Order{}, order.ErrConcurrentUpdate
	}
	value.Version++
	r.orders[value.ID-1] = value
	return value, nil
}

func keyboard() order.NewItem {
	return order.NewItem{Name: "Keyboard", Quantity: 1, Price: 500000}
}

func newOrderIn(t *testing.T, svc *service.OrderService, path ...order.Status) order.Order {
	t.Helper()

	created, err := svc.Create(context.Background(), customer, order.CreateOrderInput{Items: []order.NewItem{keyboard()}})
	require.NoError(t, err)

	for _, status := range path {
		created, err = svc.UpdateStatus(context.Background(), operator, created.ID, status)
		require.NoError(t, err)
	}
	return created
}

func TestOrderService_Create_IgnoresProductIDFromTheClient(t *testing.T) {
	t.Parallel()

	svc := service.NewOrderService(&fakeRepository{}, nil)
	var input order.CreateOrderInput
	require.NoError(t, json.Unmarshal([]byte(`{"items":[{"product_id":7,"name":"Keyboard","quantity":1,"price":500000}]}`), &input))

	created, err := svc.Create(context.Background(), customer, input)

	require.NoError(t, err)
	assert.Zero(t, created.Items[0].ProductID, "only checkout links an order to catalog products")
}

func TestOrderService_Create(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		items     []order.NewItem
		createErr error
		wantItems []order.Item
		wantTotal int64
		wantErr   error
	}{
		{
			name:      "one item",
			items:     []order.NewItem{keyboard()},
			wantItems: []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}},
			wantTotal: 500000,
		},
		{
			name: "total is the sum of price times quantity",
			items: []order.NewItem{
				{Name: "Keyboard", Quantity: 2, Price: 500000},
				{Name: "Mouse", Quantity: 3, Price: 150050},
			},
			wantItems: []order.Item{
				{Name: "Keyboard", Quantity: 2, Price: 500000},
				{Name: "Mouse", Quantity: 3, Price: 150050},
			},
			wantTotal: 1450150,
		},
		{name: "no items", items: nil, wantErr: order.ErrInvalidOrder},
		{name: "empty items", items: []order.NewItem{}, wantErr: order.ErrInvalidOrder},
		{name: "empty name", items: []order.NewItem{{Name: "", Quantity: 1, Price: 100}}, wantErr: order.ErrInvalidOrder},
		{name: "blank name", items: []order.NewItem{{Name: "   ", Quantity: 1, Price: 100}}, wantErr: order.ErrInvalidOrder},
		{name: "zero quantity", items: []order.NewItem{{Name: "Mouse", Quantity: 0, Price: 100}}, wantErr: order.ErrInvalidOrder},
		{name: "negative quantity", items: []order.NewItem{{Name: "Mouse", Quantity: -1, Price: 100}}, wantErr: order.ErrInvalidOrder},
		{name: "zero price", items: []order.NewItem{{Name: "Mouse", Quantity: 1, Price: 0}}, wantErr: order.ErrInvalidOrder},
		{name: "negative price", items: []order.NewItem{{Name: "Mouse", Quantity: 1, Price: -100}}, wantErr: order.ErrInvalidOrder},
		{
			name:    "second item is invalid",
			items:   []order.NewItem{keyboard(), {Name: "Mouse", Quantity: 0, Price: 100}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name:    "total does not fit into int64",
			items:   []order.NewItem{{Name: "Gold", Quantity: 3, Price: 1 << 62}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name:      "storage failure",
			items:     []order.NewItem{keyboard()},
			createErr: errStorage,
			wantErr:   errStorage,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repository := &fakeRepository{createErr: tt.createErr}
			svc := service.NewOrderService(repository, nil)

			got, err := svc.Create(context.Background(), customer, order.CreateOrderInput{Items: tt.items})

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, repository.orders)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(1), got.ID)
			assert.Equal(t, customer.UserID, got.CustomerID)
			assert.Equal(t, tt.wantItems, got.Items)
			assert.Equal(t, tt.wantTotal, got.TotalPrice)
			assert.Equal(t, order.StatusNew, got.Status)
			assert.False(t, got.CreatedAt.IsZero())
			require.Len(t, got.History, 1)
			assert.Equal(t, order.StatusNew, got.History[0].Status)
			assert.Equal(t, got.CreatedAt, got.History[0].ChangedAt)
		})
	}
}

func TestOrderService_GetByID(t *testing.T) {
	t.Parallel()

	svc := service.NewOrderService(&fakeRepository{}, nil)
	created := newOrderIn(t, svc)

	tests := []struct {
		name    string
		id      int64
		wantErr error
	}{
		{name: "existing order", id: created.ID},
		{name: "missing order", id: created.ID + 1, wantErr: order.ErrOrderNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := svc.GetByID(context.Background(), operator, tt.id)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, created, got)
		})
	}
}

func TestOrderService_List(t *testing.T) {
	t.Parallel()

	t.Run("default page size", func(t *testing.T) {
		t.Parallel()

		repository := &fakeRepository{}
		svc := service.NewOrderService(repository, nil)

		_, err := svc.List(context.Background(), operator, order.ListFilter{Status: order.StatusNew, Offset: 10})

		require.NoError(t, err)
		assert.Equal(t, order.ListFilter{Status: order.StatusNew, Limit: order.DefaultListLimit, Offset: 10}, repository.filter)
	})

	invalid := []struct {
		name    string
		filter  order.ListFilter
		wantErr error
	}{
		{name: "negative limit", filter: order.ListFilter{Limit: -1}, wantErr: order.ErrInvalidFilter},
		{name: "limit above maximum", filter: order.ListFilter{Limit: order.MaxListLimit + 1}, wantErr: order.ErrInvalidFilter},
		{name: "negative offset", filter: order.ListFilter{Offset: -1}, wantErr: order.ErrInvalidFilter},
		{name: "unknown status", filter: order.ListFilter{Status: "shipped"}, wantErr: order.ErrInvalidStatus},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := service.NewOrderService(&fakeRepository{}, nil)

			_, err := svc.List(context.Background(), operator, tt.filter)

			require.ErrorIs(t, err, tt.wantErr)
		})
	}

	t.Run("storage failure", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{listErr: errStorage}, nil)

		_, err := svc.List(context.Background(), operator, order.ListFilter{})

		require.ErrorIs(t, err, errStorage)
	})
}

func TestOrderService_UpdateStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		path    []order.Status
		next    order.Status
		wantErr error
	}{
		{name: "new to processing", next: order.StatusProcessing},
		{name: "new to cancelled", next: order.StatusCancelled},
		{name: "processing to completed", path: []order.Status{order.StatusProcessing}, next: order.StatusCompleted},
		{name: "processing to cancelled", path: []order.Status{order.StatusProcessing}, next: order.StatusCancelled},
		{name: "new to completed", next: order.StatusCompleted, wantErr: order.ErrInvalidStatusTransition},
		{name: "new to new", next: order.StatusNew, wantErr: order.ErrInvalidStatusTransition},
		{
			name:    "processing back to new",
			path:    []order.Status{order.StatusProcessing},
			next:    order.StatusNew,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed is final",
			path:    []order.Status{order.StatusProcessing, order.StatusCompleted},
			next:    order.StatusProcessing,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed cannot be cancelled",
			path:    []order.Status{order.StatusProcessing, order.StatusCompleted},
			next:    order.StatusCancelled,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "cancelled is final",
			path:    []order.Status{order.StatusCancelled},
			next:    order.StatusProcessing,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{name: "unknown status", next: order.Status("shipped"), wantErr: order.ErrInvalidStatus},
		{name: "empty status", next: order.Status(""), wantErr: order.ErrInvalidStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := service.NewOrderService(&fakeRepository{}, nil)
			before := newOrderIn(t, svc, tt.path...)

			got, err := svc.UpdateStatus(context.Background(), operator, before.ID, tt.next)

			stored, getErr := svc.GetByID(context.Background(), operator, before.ID)
			require.NoError(t, getErr)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, before, stored)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.next, got.Status)
			assert.Equal(t, got, stored)
			require.Len(t, got.History, len(before.History)+1)
			assert.Equal(t, tt.next, got.History[len(got.History)-1].Status)
		})
	}

	t.Run("missing order", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.UpdateStatus(context.Background(), operator, 1, order.StatusProcessing)

		require.ErrorIs(t, err, order.ErrOrderNotFound)
	})

	t.Run("storage failure", func(t *testing.T) {
		t.Parallel()

		repository := &fakeRepository{}
		svc := service.NewOrderService(repository, nil)
		created := newOrderIn(t, svc)
		repository.updateErr = errStorage

		_, err := svc.UpdateStatus(context.Background(), operator, created.ID, order.StatusProcessing)

		require.ErrorIs(t, err, errStorage)
	})
}

func TestOrderService_UpdateStatus_RetriesAfterConflict(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		conflicts int
		wantErr   error
	}{
		{name: "succeeds on the second attempt", conflicts: 1},
		{name: "succeeds on the last attempt", conflicts: 2},
		{name: "gives up after three attempts", conflicts: 3, wantErr: order.ErrConcurrentUpdate},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repository := &fakeRepository{}
			svc := service.NewOrderService(repository, nil)
			created := newOrderIn(t, svc)
			repository.conflicts = tt.conflicts

			got, err := svc.UpdateStatus(context.Background(), operator, created.ID, order.StatusProcessing)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, order.StatusProcessing, got.Status)
		})
	}
}

func TestOrderService_UpdateStatus_Concurrent(t *testing.T) {
	t.Parallel()

	svc := service.NewOrderService(&fakeRepository{}, nil)
	created := newOrderIn(t, svc, order.StatusProcessing)

	const clients = 20
	results := make(chan error, clients)
	var wg sync.WaitGroup
	for i := range clients {
		next := order.StatusCompleted
		if i%2 == 1 {
			next = order.StatusCancelled
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.UpdateStatus(context.Background(), operator, created.ID, next)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
			continue
		}
		conflict := errors.Is(err, order.ErrInvalidStatusTransition) || errors.Is(err, order.ErrConcurrentUpdate)
		assert.True(t, conflict, "unexpected error: %v", err)
	}
	assert.Equal(t, 1, succeeded)

	history, err := svc.History(context.Background(), operator, created.ID)
	require.NoError(t, err)
	assert.Len(t, history, 3)
}

func TestOrderService_History(t *testing.T) {
	t.Parallel()

	t.Run("records every status in chronological order", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)
		created := newOrderIn(t, svc, order.StatusProcessing, order.StatusCompleted)

		history, err := svc.History(context.Background(), operator, created.ID)

		require.NoError(t, err)
		require.Len(t, history, 3)
		assert.Equal(t, order.StatusNew, history[0].Status)
		assert.Equal(t, order.StatusProcessing, history[1].Status)
		assert.Equal(t, order.StatusCompleted, history[2].Status)
		for i := 1; i < len(history); i++ {
			assert.False(t, history[i].ChangedAt.Before(history[i-1].ChangedAt))
		}
	})

	t.Run("missing order", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.History(context.Background(), operator, 1)

		require.ErrorIs(t, err, order.ErrOrderNotFound)
	})
}

func TestOrderService_AccessRules(t *testing.T) {
	t.Parallel()

	stranger := order.Actor{UserID: 2}
	repository := &fakeRepository{}
	svc := service.NewOrderService(repository, nil)
	created := newOrderIn(t, svc)

	t.Run("owner sees the order and its history", func(t *testing.T) {
		found, err := svc.GetByID(context.Background(), customer, created.ID)
		require.NoError(t, err)
		assert.Equal(t, created, found)

		history, err := svc.History(context.Background(), customer, created.ID)
		require.NoError(t, err)
		assert.Len(t, history, 1)
	})

	t.Run("another customer gets not found", func(t *testing.T) {
		_, err := svc.GetByID(context.Background(), stranger, created.ID)
		require.ErrorIs(t, err, order.ErrOrderNotFound)

		_, err = svc.History(context.Background(), stranger, created.ID)
		require.ErrorIs(t, err, order.ErrOrderNotFound)
	})

	t.Run("customer can only cancel the own order", func(t *testing.T) {
		_, err := svc.UpdateStatus(context.Background(), customer, created.ID, order.StatusProcessing)
		require.ErrorIs(t, err, order.ErrForbidden)

		_, err = svc.UpdateStatus(context.Background(), stranger, created.ID, order.StatusCancelled)
		require.ErrorIs(t, err, order.ErrOrderNotFound)

		stored, err := svc.GetByID(context.Background(), operator, created.ID)
		require.NoError(t, err)
		assert.Equal(t, order.StatusNew, stored.Status)

		cancelled, err := svc.UpdateStatus(context.Background(), customer, created.ID, order.StatusCancelled)
		require.NoError(t, err)
		assert.Equal(t, order.StatusCancelled, cancelled.Status)
	})

	t.Run("customer lists only own orders", func(t *testing.T) {
		_, err := svc.List(context.Background(), stranger, order.ListFilter{})
		require.NoError(t, err)
		assert.Equal(t, stranger.UserID, repository.filter.CustomerID)
	})

	t.Run("operator lists all orders", func(t *testing.T) {
		_, err := svc.List(context.Background(), operator, order.ListFilter{})
		require.NoError(t, err)
		assert.Zero(t, repository.filter.CustomerID)
	})
}
