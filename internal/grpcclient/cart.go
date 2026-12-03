package grpcclient

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	"github.com/masesmirnov/express-orders/internal/order"
)

type Cart struct {
	client cartv1.CartServiceClient
}

func NewCart(connection grpc.ClientConnInterface) *Cart {
	return &Cart{client: cartv1.NewCartServiceClient(connection)}
}

func (c *Cart) Items(ctx context.Context, userID int64) ([]order.CartItem, error) {
	response, err := c.client.GetCart(ctx, &cartv1.GetCartRequest{UserId: userID})
	if err != nil {
		return nil, translate(err)
	}
	return cartItems(response.GetItems()), nil
}

func (c *Cart) SetItem(ctx context.Context, userID, productID int64, quantity int) ([]order.CartItem, error) {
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

func (c *Cart) Remove(ctx context.Context, userID int64, items []order.CartItem) error {
	bought := make([]*cartv1.CartItem, 0, len(items))
	for _, item := range items {
		bought = append(bought, &cartv1.CartItem{
			ProductId: item.ProductID,
			Quantity:  int32(item.Quantity),
			UpdatedAt: timestamppb.New(item.UpdatedAt),
		})
	}
	_, err := c.client.RemoveItems(ctx, &cartv1.RemoveItemsRequest{UserId: userID, Items: bought})
	return translate(err)
}

func cartItems(items []*cartv1.CartItem) []order.CartItem {
	converted := make([]order.CartItem, 0, len(items))
	for _, item := range items {
		converted = append(converted, order.CartItem{
			ProductID: item.GetProductId(),
			Quantity:  int(item.GetQuantity()),
			UpdatedAt: item.GetUpdatedAt().AsTime(),
		})
	}
	return converted
}
