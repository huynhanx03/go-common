package jetstream

import (
	"net/url"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

const (
	defaultConnectTimeout = 5 * time.Second
	maxNameLength         = 128
)

// Config contains the connection settings for one shared NATS client.
// Authentication and TLS are configured through NATS options.
type Config struct {
	URLs           []string
	Name           string
	ConnectTimeout time.Duration
	ReconnectWait  time.Duration
	MaxReconnects  int
	Options        []nats.Option
}

func (config Config) validate() error {
	if len(config.URLs) == 0 || !validName(config.Name) || config.ConnectTimeout < 0 || config.ReconnectWait < 0 || config.MaxReconnects < -1 {
		return ErrInvalidConfig
	}
	for _, rawURL := range config.URLs {
		parsed, err := url.Parse(rawURL)
		if err != nil || parsed.Scheme != "nats" && parsed.Scheme != "tls" || parsed.Host == "" {
			return ErrInvalidConfig
		}
	}
	for _, option := range config.Options {
		if option == nil {
			return ErrInvalidConfig
		}
	}
	return nil
}

func validName(value string) bool {
	if value == "" || len(value) > maxNameLength || strings.TrimSpace(value) != value {
		return false
	}
	for _, character := range value {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '_' || character == '-') {
			return false
		}
	}
	return true
}

func connectionOptions(config Config) []nats.Option {
	options := []nats.Option{nats.Name(config.Name)}
	if config.ConnectTimeout > 0 {
		options = append(options, nats.Timeout(config.ConnectTimeout))
	} else {
		options = append(options, nats.Timeout(defaultConnectTimeout))
	}
	if config.ReconnectWait > 0 {
		options = append(options, nats.ReconnectWait(config.ReconnectWait))
	}
	if config.MaxReconnects != 0 {
		options = append(options, nats.MaxReconnects(config.MaxReconnects))
	}
	return append(options, config.Options...)
}
