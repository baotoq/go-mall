package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"gomall/app/catalog/internal/biz"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
)

type stockAdjustment func(context.Context, uuid.UUID, biz.StockAdjustment) (biz.StockAdjustmentResult, error)

func registerStockAdjustment(srv *kratoshttp.Server, adjust stockAdjustment) {
	srv.Route("/").POST("/v1/admin/products/{id}/stock-adjustments", func(ctx kratoshttp.Context) error {
		kratoshttp.SetOperation(ctx, "/catalog.v1.CatalogService/AdjustAvailableStock")
		handler := ctx.Middleware(func(reqCtx context.Context, _ any) (any, error) {
			id, err := uuid.Parse(ctx.Vars().Get("id"))
			if err != nil || id == uuid.Nil {
				return nil, biz.ErrAdjustmentInput
			}
			var input biz.StockAdjustment
			request := ctx.Request()
			parser := json.NewDecoder(http.MaxBytesReader(ctx.Response(), request.Body, 2048))
			parser.DisallowUnknownFields()
			if parser.Decode(&input) != nil || parser.Decode(new(any)) != io.EOF {
				return nil, biz.ErrAdjustmentInput
			}
			return adjust(reqCtx, id, input)
		})
		result, err := handler(ctx, nil)
		if err != nil {
			return err
		}
		ctx.Response().Header().Set("Cache-Control", "private, no-store")
		return ctx.JSON(http.StatusOK, result)
	})
}
