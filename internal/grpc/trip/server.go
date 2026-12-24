package trip

import (
	"context"

	api "github.com/saywich/tripgo/internal/generated/trip/v1"
	"github.com/saywich/tripgo/internal/grpc/trip/addposition"
	"github.com/saywich/tripgo/internal/grpc/trip/byid"
	"github.com/saywich/tripgo/internal/grpc/trip/create"
	"github.com/saywich/tripgo/internal/grpc/trip/finish"
	"github.com/saywich/tripgo/internal/grpc/trip/get"
	"github.com/saywich/tripgo/internal/grpc/trip/listpositions"
)

type positions interface {
	addposition.Usecase
	listpositions.Usecase
}

type Server struct {
	api.UnimplementedTripServiceServer
	create create.Usecase
	get    byid.Usecase
	finish byid.Usecase
	points positions
}

func New(create create.Usecase, get, finish byid.Usecase, points positions) *Server {
	return &Server{create: create, get: get, finish: finish, points: points}
}

func (s *Server) CreateTrip(ctx context.Context, req *api.CreateTripRequest) (*api.Trip, error) {
	return create.Handle(ctx, s.create, req)
}

func (s *Server) GetTrip(ctx context.Context, req *api.GetTripRequest) (*api.Trip, error) {
	return get.Handle(ctx, s.get, req)
}

func (s *Server) FinishTrip(ctx context.Context, req *api.FinishTripRequest) (*api.Trip, error) {
	return finish.Handle(ctx, s.finish, req)
}

func (s *Server) AddPosition(ctx context.Context, req *api.AddPositionRequest) (*api.Position, error) {
	return addposition.Handle(ctx, s.points, req)
}

func (s *Server) ListPositions(ctx context.Context, req *api.ListPositionsRequest) (*api.ListPositionsResponse, error) {
	return listpositions.Handle(ctx, s.points, req)
}
