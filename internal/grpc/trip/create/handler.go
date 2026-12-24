package create

import (
	"context"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/codec"
)

type Usecase interface {
	Execute(context.Context, model.Data) (model.Trip, error)
}

func Handle(ctx context.Context, usecase Usecase, req *api.CreateTripRequest) (*api.Trip, error) {
	user, err := codec.ParseID("user_id", req.GetUserId())
	if err != nil {
		return nil, codec.Error(err)
	}

	driver, err := codec.ParseID("driver_id", req.GetDriverId())
	if err != nil {
		return nil, codec.Error(err)
	}

	start, err := codec.Coordinates("start_point", req.GetStartPoint())
	if err != nil {
		return nil, codec.Error(err)
	}

	end, err := codec.Coordinates("end_point", req.GetEndPoint())
	if err != nil {
		return nil, codec.Error(err)
	}

	value, err := usecase.Execute(ctx, model.Data{
		UserID: user, DriverID: driver, StartPoint: start, EndPoint: end, Price: req.GetPrice(),
	})
	if err != nil {
		return nil, codec.Error(err)
	}

	return codec.Trip(value), nil
}
