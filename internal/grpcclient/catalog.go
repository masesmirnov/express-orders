package grpcclient

import (
	"context"

	"google.golang.org/grpc"

	"github.com/masesmirnov/express-orders/internal/catalog"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
	"github.com/masesmirnov/express-orders/internal/order"
)

type Catalog struct {
	client catalogv1.CatalogServiceClient
}

func NewCatalog(connection grpc.ClientConnInterface) *Catalog {
	return &Catalog{client: catalogv1.NewCatalogServiceClient(connection)}
}

func (c *Catalog) List(ctx context.Context, limit, offset int) ([]catalog.Product, error) {
	response, err := c.client.ListProducts(ctx, &catalogv1.ListProductsRequest{Limit: int32(limit), Offset: int32(offset)})
	if err != nil {
		return nil, translate(err)
	}
	return products(response.GetProducts()), nil
}

func (c *Catalog) Get(ctx context.Context, ids []int64) ([]catalog.Product, error) {
	response, err := c.client.GetProducts(ctx, &catalogv1.GetProductsRequest{Ids: ids})
	if err != nil {
		return nil, translate(err)
	}
	return products(response.GetProducts()), nil
}

func (c *Catalog) Reserve(ctx context.Context, items []order.StockItem) ([]order.Item, error) {
	response, err := c.client.ReserveStock(ctx, &catalogv1.ReserveStockRequest{Items: stockItems(items)})
	if err != nil {
		return nil, translate(err)
	}

	reserved := make([]order.Item, 0, len(response.GetItems()))
	for _, item := range response.GetItems() {
		reserved = append(reserved, order.Item{
			ProductID: item.GetProductId(),
			Name:      item.GetName(),
			Quantity:  int(item.GetQuantity()),
			Price:     item.GetPrice(),
		})
	}
	return reserved, nil
}

func (c *Catalog) Release(ctx context.Context, items []order.StockItem) error {
	_, err := c.client.ReleaseStock(ctx, &catalogv1.ReleaseStockRequest{Items: stockItems(items)})
	return translate(err)
}

func products(items []*catalogv1.Product) []catalog.Product {
	converted := make([]catalog.Product, 0, len(items))
	for _, item := range items {
		converted = append(converted, catalog.Product{
			ID:    item.GetId(),
			Name:  item.GetName(),
			Price: item.GetPrice(),
			Stock: item.GetStock(),
		})
	}
	return converted
}

func stockItems(items []order.StockItem) []*catalogv1.StockItem {
	converted := make([]*catalogv1.StockItem, 0, len(items))
	for _, item := range items {
		converted = append(converted, &catalogv1.StockItem{ProductId: item.ProductID, Quantity: int32(item.Quantity)})
	}
	return converted
}
