package grpcserver

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/masesmirnov/express-orders/internal/cart"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
)

type CartServer struct {
	cartv1.UnimplementedCartServiceServer

	service *cart.Service
}

func NewCartServer(service *cart.Service) *CartServer {
	return &CartServer{service: service}
}

func (s *CartServer) GetCart(ctx context.Context, request *cartv1.GetCartRequest) (*cartv1.GetCartResponse, error) {
	items, err := s.service.Get(ctx, request.GetUserId())
	if err != nil {
		return nil, err
	}
	return &cartv1.GetCartResponse{Items: cartItemsToProto(items)}, nil
}

func (s *CartServer) SetItem(ctx context.Context, request *cartv1.SetItemRequest) (*cartv1.SetItemResponse, error) {
	item := cart.Item{ProductID: request.GetProductId(), Quantity: request.GetQuantity()}
	items, err := s.service.SetItem(ctx, request.GetUserId(), item)
	if err != nil {
		return nil, err
	}
	return &cartv1.SetItemResponse{Items: cartItemsToProto(items)}, nil
}

func (s *CartServer) Clear(ctx context.Context, request *cartv1.ClearRequest) (*cartv1.ClearResponse, error) {
	if err := s.service.Clear(ctx, request.GetUserId()); err != nil {
		return nil, err
	}
	return &cartv1.ClearResponse{}, nil
}

func (s *CartServer) RemoveItems(ctx context.Context, request *cartv1.RemoveItemsRequest) (*cartv1.RemoveItemsResponse, error) {
	items := make([]cart.Item, 0, len(request.GetItems()))
	for _, item := range request.GetItems() {
		items = append(items, cart.Item{
			ProductID: item.GetProductId(),
			Quantity:  item.GetQuantity(),
			UpdatedAt: item.GetUpdatedAt().AsTime(),
		})
	}
	if err := s.service.RemoveItems(ctx, request.GetUserId(), items); err != nil {
		return nil, err
	}
	return &cartv1.RemoveItemsResponse{}, nil
}

func cartItemsToProto(items []cart.Item) []*cartv1.CartItem {
	converted := make([]*cartv1.CartItem, 0, len(items))
	for _, item := range items {
		converted = append(converted, &cartv1.CartItem{
			ProductId: item.ProductID,
			Quantity:  item.Quantity,
			UpdatedAt: timestamppb.New(item.UpdatedAt),
		})
	}
	return converted
}
