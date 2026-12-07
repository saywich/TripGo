package tripcommands

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/saywich/tripgo/internal/domain/trip"
)

type tripCreator interface {
	Execute(context.Context, trip.Data) (trip.Trip, error)
}

type txManager interface {
	Do(context.Context, func(context.Context) error) error
}

type inbox interface {
	CommandProcessed(context.Context, uuid.UUID) (bool, error)
	SaveProcessedCommand(context.Context, uuid.UUID, trip.ID) error
}

type Handler struct {
	create tripCreator
	tx     txManager
	inbox  inbox
}

type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type command struct {
	ID       uuid.UUID    `json:"command_id"`
	UserID   uuid.UUID    `json:"user_id"`
	DriverID uuid.UUID    `json:"driver_id"`
	Start    *coordinates `json:"start_point"`
	End      *coordinates `json:"end_point"`
	Price    *int64       `json:"price"`
	IssuedAt time.Time    `json:"issued_at"`
}

func New(create tripCreator, tx txManager, inbox inbox) *Handler {
	return &Handler{create: create, tx: tx, inbox: inbox}
}

func (h *Handler) Handle(ctx context.Context, payload []byte) (bool, error) {
	var input command
	if err := json.Unmarshal(payload, &input); err != nil {
		return false, &trip.ValidationError{Field: "body", Message: fmt.Sprintf("invalid command JSON: %v", err)}
	}

	if input.ID == uuid.Nil || input.IssuedAt.IsZero() || input.Price == nil {
		return false, &trip.ValidationError{Field: "body", Message: "command_id, issued_at and price are required"}
	}

	start, err := point("start_point", input.Start)
	if err != nil {
		return false, err
	}

	end, err := point("end_point", input.End)
	if err != nil {
		return false, err
	}

	var duplicate bool
	err = h.tx.Do(ctx, func(ctx context.Context) error {
		processed, err := h.inbox.CommandProcessed(ctx, input.ID)
		duplicate = processed
		if err != nil || duplicate {
			return err
		}

		created, err := h.create.Execute(ctx, trip.Data{
			UserID: input.UserID, DriverID: input.DriverID, StartPoint: start, EndPoint: end, Price: *input.Price,
		})
		if err != nil {
			return err
		}

		return h.inbox.SaveProcessedCommand(ctx, input.ID, created.ID)
	})

	return duplicate, err
}

func point(field string, input *coordinates) (trip.Coordinates, error) {
	if input == nil || input.Latitude == nil || input.Longitude == nil {
		return trip.Coordinates{}, &trip.ValidationError{Field: field, Message: "latitude and longitude are required"}
	}

	return trip.Coordinates{Latitude: *input.Latitude, Longitude: *input.Longitude}, nil
}
