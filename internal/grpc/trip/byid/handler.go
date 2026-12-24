package byid

import (
	"context"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/codec"
)

type Usecase interface {
	Execute(context.Context, model.ID) (model.Trip, error)
}

func Execute(ctx context.Context, usecase Usecase, rawID string) (*api.Trip, error) {
	id, err := codec.ParseID("trip_id", rawID)
	if err != nil {
		return nil, codec.Error(err)
	}

	value, err := usecase.Execute(ctx, id)
	if err != nil {
		return nil, codec.Error(err)
	}

	return codec.Trip(value), nil
}
