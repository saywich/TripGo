package config

import (
	"fmt"
	"os"
	"strings"
)

type Events struct {
	Brokers         []string
	EventsTopic     string
	CommandsTopic   string
	DeadLetterTopic string
	ConsumerGroup   string
}

func parseEvents() (Events, error) {
	var brokers []string
	for _, address := range strings.Split(os.Getenv("BROKER_BROKERS"), ",") {
		if address = strings.TrimSpace(address); address != "" {
			brokers = append(brokers, address)
		}
	}

	if len(brokers) == 0 {
		return Events{}, fmt.Errorf("BROKER_BROKERS is required")
	}

	return Events{
		Brokers:         brokers,
		EventsTopic:     envOr("TRIP_EVENTS_TOPIC", "trip.events.v1"),
		CommandsTopic:   envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1"),
		DeadLetterTopic: envOr("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq"),
		ConsumerGroup:   envOr("CONSUMER_GROUP", "trip-service"),
	}, nil
}
