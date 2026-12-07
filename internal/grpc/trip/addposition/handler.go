package addposition

import (
	"context"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/codec"
)

type Usecase interface {
	Save(context.Context, model.Position) (model.Position, error)
}

func Handle(ctx context.Context, usecase Usecase, req *api.AddPositionRequest) (*api.Position, error) {
	id, err := codec.ParseID("trip_id", req.GetTripId())
	if err != nil {
		return nil, codec.Error(err)
	}

	point, err := codec.Coordinates("coordinates", req.GetCoordinates())
	if err != nil {
		return nil, codec.Error(err)
	}

	at, err := codec.ReadTime("recorded_at", req.GetRecordedAt())
	if err != nil {
		return nil, codec.Error(err)
	}

	value, err := usecase.Save(ctx, model.Position{TripID: id, Coordinates: point, RecordedAt: at})
	if err != nil {
		return nil, codec.Error(err)
	}

	return codec.Position(value), nil
}
