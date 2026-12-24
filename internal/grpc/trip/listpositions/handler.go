package listpositions

import (
	"context"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/codec"
)

type Usecase interface {
	List(context.Context, model.ID) ([]model.Position, error)
}

func Handle(ctx context.Context, usecase Usecase, req *api.ListPositionsRequest) (*api.ListPositionsResponse, error) {
	id, err := codec.ParseID("trip_id", req.GetTripId())
	if err != nil {
		return nil, codec.Error(err)
	}

	from, err := codec.ReadTime("from", req.GetFrom())
	if err != nil {
		return nil, codec.Error(err)
	}

	to, err := codec.ReadTime("to", req.GetTo())
	if err != nil {
		return nil, codec.Error(err)
	}

	if limit := req.GetLimit(); limit < 0 {
		return nil, codec.Error(&model.ValidationError{Field: "limit", Message: "must be nonnegative"})
	}

	if req.GetFrom() != nil && req.GetTo() != nil && from.After(to) {
		return nil, codec.Error(&model.ValidationError{Field: "from", Message: "must not be after to"})
	}

	values, err := usecase.List(ctx, id)
	if err != nil {
		return nil, codec.Error(err)
	}

	out := &api.ListPositionsResponse{Positions: make([]*api.Position, 0)}
	for _, value := range values {
		if req.GetFrom() != nil && value.RecordedAt.Before(from) || req.GetTo() != nil && value.RecordedAt.After(to) {
			continue
		}

		out.Positions = append(out.Positions, codec.Position(value))
		if req.GetLimit() > 0 && len(out.Positions) == int(req.GetLimit()) {
			break
		}
	}

	return out, nil
}
