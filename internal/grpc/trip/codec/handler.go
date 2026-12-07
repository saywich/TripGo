package codec

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
)

func Error(err error) error {
	var validation *model.ValidationError

	switch {
	case errors.As(err, &validation):
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, model.ErrTripNotFound):
		return status.Error(codes.NotFound, model.ErrTripNotFound.Error())
	case errors.Is(err, model.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, model.ErrTripCompleted.Error())
	case errors.Is(err, model.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, model.ErrDriverBusy.Error())
	default:
		return status.Error(codes.Internal, "internal error")
	}
}

func ParseID(field, value string) (model.ID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &model.ValidationError{Field: field, Message: "must be a nonzero UUID"}
	}

	return id, nil
}

func Coordinates(field string, value *api.Coordinates) (model.Coordinates, error) {
	if value == nil {
		return model.Coordinates{}, &model.ValidationError{Field: field, Message: "is required"}
	}

	return model.Coordinates{Latitude: value.GetLatitude(), Longitude: value.GetLongitude()}, nil
}

func ReadTime(field string, value *timestamppb.Timestamp) (time.Time, error) {
	if value == nil {
		return time.Time{}, nil
	}

	if err := value.CheckValid(); err != nil {
		return time.Time{}, &model.ValidationError{Field: field, Message: "must be a valid timestamp"}
	}

	return value.AsTime(), nil
}

func WriteTime(value *time.Time) *timestamppb.Timestamp {
	if value == nil || value.IsZero() {
		return nil
	}

	return timestamppb.New(*value)
}

func coordinatesResponse(value model.Coordinates) *api.Coordinates {
	return &api.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}
}

func Trip(value model.Trip) *api.Trip {
	state := api.TripStatus_TRIP_STATUS_UNSPECIFIED

	switch value.Status {
	case model.Active:
		state = api.TripStatus_TRIP_STATUS_ACTIVE
	case model.Completed:
		state = api.TripStatus_TRIP_STATUS_COMPLETED
	}

	return &api.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		StartPoint: coordinatesResponse(value.StartPoint), EndPoint: coordinatesResponse(value.EndPoint),
		Price: value.Price, Status: state, StartedAt: WriteTime(&value.StartedAt),
		FinishedAt: WriteTime(value.FinishedAt), LastPositionAt: WriteTime(value.LastPositionAt),
	}
}

func Position(value model.Position) *api.Position {
	return &api.Position{
		Id: value.ID, TripId: value.TripID.String(),
		Coordinates: coordinatesResponse(value.Coordinates), RecordedAt: WriteTime(&value.RecordedAt),
	}
}
