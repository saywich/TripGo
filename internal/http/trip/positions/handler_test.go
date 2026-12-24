package positions

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestDecodePositionRejectsUnknownFields(t *testing.T) {
	id := uuid.New()
	for name, input := range map[string]string{
		"valid":       `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":"2026-08-24T12:00:00Z"}`,
		"top level":   `{"coordinates":{"latitude":0,"longitude":0},"recorded_at":"2026-08-24T12:00:00Z","extra":1}`,
		"coordinates": `{"coordinates":{"latitude":0,"longitude":0,"extra":1},"recorded_at":"2026-08-24T12:00:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			position, err := decodePosition(strings.NewReader(input), id)
			if name == "valid" {
				if err != nil || position.TripID != id {
					t.Fatalf("valid position: %+v, %v", position, err)
				}
				return
			}

			if err == nil {
				t.Fatal("unknown field was accepted")
			}
		})
	}
}
