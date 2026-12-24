package finish

import (
	"context"

	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/byid"
)

func Handle(ctx context.Context, usecase byid.Usecase, req *api.FinishTripRequest) (*api.Trip, error) {
	return byid.Execute(ctx, usecase, req.GetTripId())
}
