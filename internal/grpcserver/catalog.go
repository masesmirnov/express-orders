package grpcserver

import (
	"context"

	"github.com/masesmirnov/express-orders/internal/catalog"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
)

type CatalogServer struct {
	catalogv1.UnimplementedCatalogServiceServer

	service *catalog.Service
}

func NewCatalogServer(service *catalog.Service) *CatalogServer {
	return &CatalogServer{service: service}
}

func (s *CatalogServer) ListProducts(ctx context.Context, request *catalogv1.ListProductsRequest) (*catalogv1.ListProductsResponse, error) {
	products, err := s.service.ListProducts(ctx, int(request.GetLimit()), int(request.GetOffset()))
	if err != nil {
		return nil, err
	}
	return &catalogv1.ListProductsResponse{Products: productsToProto(products)}, nil
}

func (s *CatalogServer) GetProducts(ctx context.Context, request *catalogv1.GetProductsRequest) (*catalogv1.GetProductsResponse, error) {
	products, err := s.service.GetProducts(ctx, request.GetIds())
	if err != nil {
		return nil, err
	}
	return &catalogv1.GetProductsResponse{Products: productsToProto(products)}, nil
}

func (s *CatalogServer) ReserveStock(ctx context.Context, request *catalogv1.ReserveStockRequest) (*catalogv1.ReserveStockResponse, error) {
	wanted := make([]catalog.StockItem, 0, len(request.GetItems()))
	for _, item := range request.GetItems() {
		wanted = append(wanted, catalog.StockItem{ProductID: item.GetProductId(), Quantity: item.GetQuantity()})
	}

	reserved, err := s.service.Reserve(ctx, request.GetReservationId(), wanted)
	if err != nil {
		return nil, err
	}

	items := make([]*catalogv1.ReservedItem, 0, len(reserved))
	for _, item := range reserved {
		items = append(items, &catalogv1.ReservedItem{
			ProductId: item.ProductID,
			Name:      item.Name,
			Price:     item.Price,
			Quantity:  item.Quantity,
		})
	}
	return &catalogv1.ReserveStockResponse{Items: items}, nil
}

func (s *CatalogServer) ReleaseStock(ctx context.Context, request *catalogv1.ReleaseStockRequest) (*catalogv1.ReleaseStockResponse, error) {
	if err := s.service.Release(ctx, request.GetReservationId()); err != nil {
		return nil, err
	}
	return &catalogv1.ReleaseStockResponse{}, nil
}

func productsToProto(products []catalog.Product) []*catalogv1.Product {
	converted := make([]*catalogv1.Product, 0, len(products))
	for _, product := range products {
		converted = append(converted, &catalogv1.Product{
			Id:       product.ID,
			Name:     product.Name,
			Price:    product.Price,
			Stock:    product.Stock,
			Category: product.Category,
			Image:    product.Image,
			Weight:   product.Weight,
		})
	}
	return converted
}
