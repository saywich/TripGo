package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

var requiredVariables = [...]string{
	"HTTP_ADDR",
	"HTTP_READ_TIMEOUT",
	"HTTP_READ_HEADER_TIMEOUT",
	"HTTP_WRITE_TIMEOUT",
	"HTTP_IDLE_TIMEOUT",
	"LOG_LEVEL",
	"SHUTDOWN_TIMEOUT",
	"DATABASE_URL",
	"DATABASE_MAX_CONNS",
	"DATABASE_MIN_CONNS",
	"DATABASE_MAX_CONN_LIFETIME",
	"DATABASE_CONNECT_TIMEOUT",
	"DATABASE_QUERY_TIMEOUT",
	"IDEMPOTENCY_KEY_RETENTION",
}

type Config struct {
	Positions               Positions
	Resilience              Resilience
	Events                  Events
	GRPCAddress             string
	HTTPAddress             string
	HTTPReadTimeout         time.Duration
	HTTPReadHeaderTimeout   time.Duration
	HTTPWriteTimeout        time.Duration
	HTTPIdleTimeout         time.Duration
	DatabaseURL             string
	LogLevel                string
	ShutdownTimeout         time.Duration
	DatabaseMaxConns        int
	DatabaseMinConns        int
	DatabaseMaxConnLifetime time.Duration
	DatabaseConnectTimeout  time.Duration
	DatabaseQueryTimeout    time.Duration
	IdempotencyKeyRetention time.Duration
}

func assignDuration(field *time.Duration, value string) error {
	duration, err := time.ParseDuration(value)
	if err != nil {
		return err
	}

	*field = duration

	return nil
}

func assignInt(field *int, value string) error {
	number, err := strconv.Atoi(value)
	if err != nil {
		return err
	}

	*field = number

	return nil
}

func (c *Config) AssignValue(name, value string) error {
	var err error

	switch name {
	case "HTTP_ADDR":
		c.HTTPAddress = value
	case "DATABASE_URL":
		c.DatabaseURL = value
	case "LOG_LEVEL":
		c.LogLevel = value
	case "DATABASE_MAX_CONNS":
		err = assignInt(&c.DatabaseMaxConns, value)
	case "DATABASE_MIN_CONNS":
		err = assignInt(&c.DatabaseMinConns, value)
	case "HTTP_READ_TIMEOUT":
		err = assignDuration(&c.HTTPReadTimeout, value)
	case "DATABASE_MAX_CONN_LIFETIME":
		err = assignDuration(&c.DatabaseMaxConnLifetime, value)
	case "HTTP_READ_HEADER_TIMEOUT":
		err = assignDuration(&c.HTTPReadHeaderTimeout, value)
	case "HTTP_WRITE_TIMEOUT":
		err = assignDuration(&c.HTTPWriteTimeout, value)
	case "HTTP_IDLE_TIMEOUT":
		err = assignDuration(&c.HTTPIdleTimeout, value)
	case "SHUTDOWN_TIMEOUT":
		err = assignDuration(&c.ShutdownTimeout, value)
	case "DATABASE_CONNECT_TIMEOUT":
		err = assignDuration(&c.DatabaseConnectTimeout, value)
	case "DATABASE_QUERY_TIMEOUT":
		err = assignDuration(&c.DatabaseQueryTimeout, value)
	case "IDEMPOTENCY_KEY_RETENTION":
		err = assignDuration(&c.IdempotencyKeyRetention, value)
	default:
		return fmt.Errorf("unknown variable %s", name)
	}

	if err != nil {
		return fmt.Errorf("unexpected value %s for %s: %w", value, name, err)
	}

	return nil
}

func ParseEnv() (*Config, error) {
	config := Config{}

	for _, variableName := range requiredVariables {
		variableValue := strings.TrimSpace(os.Getenv(variableName))

		if variableValue == "" {
			return nil, fmt.Errorf("environment parse error: variable %s is required", variableName)
		}

		if err := config.AssignValue(variableName, variableValue); err != nil {
			return nil, fmt.Errorf("environment parse error: %w", err)
		}
	}

	if config.DatabaseMaxConns <= 0 || config.DatabaseMaxConns > 2147483647 {
		return nil, fmt.Errorf("environment parse error: DATABASE_MAX_CONNS must be greater than zero")
	}

	if config.DatabaseMinConns < 0 || config.DatabaseMinConns > config.DatabaseMaxConns {
		return nil, fmt.Errorf("environment parse error: DATABASE_MIN_CONNS must be between zero and DATABASE_MAX_CONNS")
	}

	if config.DatabaseMaxConnLifetime <= 0 {
		return nil, fmt.Errorf("environment parse error: DATABASE_MAX_CONN_LIFETIME must be greater than zero")
	}

	if config.ShutdownTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: SHUTDOWN_TIMEOUT must be greater than zero")
	}

	if config.HTTPReadTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: HTTP_READ_TIMEOUT must be greater than zero")
	}

	if config.HTTPReadHeaderTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: HTTP_READ_HEADER_TIMEOUT must be greater than zero")
	}

	if config.HTTPWriteTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: HTTP_WRITE_TIMEOUT must be greater than zero")
	}

	if config.HTTPIdleTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: HTTP_IDLE_TIMEOUT must be greater than zero")
	}

	if config.DatabaseQueryTimeout <= 0 {
		return nil, fmt.Errorf("environment parse error: DATABASE_QUERY_TIMEOUT must be greater than zero")
	}

	if config.IdempotencyKeyRetention <= 0 {
		return nil, fmt.Errorf("environment parse error: IDEMPOTENCY_KEY_RETENTION must be greater than zero")
	}

	if config.DatabaseConnectTimeout <= 0 || config.DatabaseQueryTimeout <= 0 {
		return nil, fmt.Errorf("database timeouts must be positive")
	}

	positions, err := parsePositions()
	if err != nil {
		return nil, err
	}

	events, err := parseEvents()
	if err != nil {
		return nil, err
	}

	config.GRPCAddress = envOr("GRPC_ADDR", ":9091")
	config.Events = events
	config.Positions = positions
	config.Resilience, err = parseResilience()
	if err != nil {
		return nil, err
	}

	return &config, nil
}
