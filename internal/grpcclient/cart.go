package grpcclient

import (
	"context"

	"google.golang.org/grpc"

	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	"github.com/masesmirnov/express-orders/internal/order"
)

type Cart struct {
	client cartv1.CartServiceClient
}

func NewCart(connection grpc.ClientConnInterface) *Cart {
	return &Cart{client: cartv1.NewCartServiceClient(connection)}
}

func (c *Cart) Items(ctx context.Context, userID int64) ([]order.StockItem, error) {
	response, err := c.client.GetCart(ctx, &cartv1.GetCartRequest{UserId: userID})
	if err != nil {
		return nil, translate(err)
	}
	return cartItems(response.GetItems()), nil
}

func (c *Cart) SetItem(ctx context.Context, userID, productID int64, quantity int) ([]order.StockItem, error) {
	response, err := c.client.SetItem(ctx, &cartv1.SetItemRequest{
		UserId:    userID,
		ProductId: productID,
		Quantity:  int32(quantity),
	})
	if err != nil {
		return nil, translate(err)
	}
	return cartItems(response.GetItems()), nil
}

func (c *Cart) Clear(ctx context.Context, userID int64) error {
	_, err := c.client.Clear(ctx, &cartv1.ClearRequest{UserId: userID})
	return translate(err)
}

func cartItems(items []*cartv1.CartItem) []order.StockItem {
	converted := make([]order.StockItem, 0, len(items))
	for _, item := range items {
		converted = append(converted, order.StockItem{ProductID: item.GetProductId(), Quantity: int(item.GetQuantity())})
	}
	return converted
}
