package trip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	model "github.com/saywich/tripgo/internal/domain/trip"
	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/codec"
)

type stub struct {
	err   error
	value model.Trip
	point model.Position
	data  model.Data
}

type createStub struct{ stub *stub }

func (s createStub) Execute(_ context.Context, data model.Data) (model.Trip, error) {
	s.stub.data = data
	return s.stub.value, s.stub.err
}

func (s *stub) Execute(_ context.Context, _ model.ID) (model.Trip, error) {
	return s.value, s.err
}

func (s *stub) Save(_ context.Context, point model.Position) (model.Position, error) {
	s.point = point
	return point, s.err
}

func (s *stub) List(_ context.Context, _ model.ID) ([]model.Position, error) {
	return []model.Position{s.point}, s.err
}

func TestMethods(t *testing.T) {
	id := uuid.New()
	at := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	point := &api.Coordinates{Latitude: 30, Longitude: 40}
	ctx := context.Background()

	methods := map[string]func(*Server) (any, error){
		"CreateTrip": func(s *Server) (any, error) {
			return s.CreateTrip(ctx, &api.CreateTripRequest{UserId: id.String(), DriverId: id.String(), StartPoint: point, EndPoint: point, Price: 100})
		},
		"GetTrip": func(s *Server) (any, error) {
			return s.GetTrip(ctx, &api.GetTripRequest{TripId: id.String()})
		},
		"FinishTrip": func(s *Server) (any, error) {
			return s.FinishTrip(ctx, &api.FinishTripRequest{TripId: id.String()})
		},
		"AddPosition": func(s *Server) (any, error) {
			return s.AddPosition(ctx, &api.AddPositionRequest{TripId: id.String(), Coordinates: point, RecordedAt: timestamppb.New(at)})
		},
		"ListPositions": func(s *Server) (any, error) {
			return s.ListPositions(ctx, &api.ListPositionsRequest{TripId: id.String(), From: timestamppb.New(at), Limit: 1})
		},
	}

	for name, call := range methods {
		t.Run(name, func(t *testing.T) {
			for _, test := range []struct {
				code codes.Code
				err  error
			}{
				{codes.OK, nil},
				{codes.InvalidArgument, &model.ValidationError{Field: "test"}},
				{codes.NotFound, model.ErrTripNotFound},
				{codes.FailedPrecondition, model.ErrTripCompleted},
				{codes.AlreadyExists, model.ErrDriverBusy},
				{codes.Internal, errors.New("database details")},
			} {
				t.Run(test.code.String(), func(t *testing.T) {
					usecases := &stub{
						err: test.err, value: model.Trip{ID: id, StartedAt: at, Status: model.Active},
						point: model.Position{TripID: id, RecordedAt: at},
					}

					result, err := call(New(createStub{usecases}, usecases, usecases, usecases))
					if status.Code(err) != test.code {
						t.Fatalf("want %v, got %v", test.code, err)
					}

					switch value := result.(type) {
					case *api.Trip:
						if err == nil && (value.GetId() != id.String() || value.GetStatus() != api.TripStatus_TRIP_STATUS_ACTIVE || !value.GetStartedAt().AsTime().Equal(at) || value.FinishedAt != nil) {
							t.Fatalf("unexpected trip: %v", value)
						}
					case *api.Position:
						if err == nil && (value.GetTripId() != id.String() || value.GetCoordinates().GetLatitude() != 30 || !value.GetRecordedAt().AsTime().Equal(at)) {
							t.Fatalf("unexpected position: %v", value)
						}
					case *api.ListPositionsResponse:
						if err == nil && len(value.GetPositions()) != 1 {
							t.Fatalf("unexpected positions: %v", value)
						}
					}

					if err == nil && name == "CreateTrip" && (usecases.data.UserID != id || usecases.data.StartPoint.Longitude != 40 || usecases.data.Price != 100) {
						t.Fatalf("unexpected create data: %+v", usecases.data)
					}
				})
			}
		})
	}
}

func TestNilAndZeroValues(t *testing.T) {
	server := New(nil, nil, nil, nil)
	_, err := server.CreateTrip(context.Background(), nil)
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("nil request: %v", err)
	}

	point, err := codec.Coordinates("point", nil)
	if point != (model.Coordinates{}) || err == nil {
		t.Fatalf("nil coordinates: %+v, %v", point, err)
	}

	at, err := codec.ReadTime("recorded_at", nil)
	if !at.IsZero() || err != nil || codec.WriteTime(&at) != nil || codec.WriteTime(nil) != nil {
		t.Fatalf("zero time: %v, %v", at, err)
	}

	if _, err := codec.ReadTime("recorded_at", &timestamppb.Timestamp{Nanos: -1}); err == nil {
		t.Fatal("invalid protobuf timestamp was accepted")
	}
}
