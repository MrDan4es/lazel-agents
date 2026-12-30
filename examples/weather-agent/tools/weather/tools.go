// Package weather demonstrates a real API integration as a lazel tool.
//
// This file is the lazel-facing part: config schema, tool input/output and
// the tool methods. The Open-Meteo client implementation lives in client.go.
package weather

import (
	"context"
	"time"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
)

// Config is the tools.weather.* configuration namespace.
type Config struct {
	GeocodingURL string        `mapstructure:"geocoding_url"`
	ForecastURL  string        `mapstructure:"forecast_url"`
	Timeout      time.Duration `mapstructure:"timeout"`
}

// WeatherInput is the get_weather tool input.
type WeatherInput struct {
	City string `json:"city" jsonschema:"city name, e.g. Berlin"`
}

// WeatherOutput is the get_weather tool result.
type WeatherOutput struct {
	City        string  `json:"city"`
	Temperature float64 `json:"temperature_c"`
	Conditions  string  `json:"conditions"`
}

// Weather is the lazel tool implementation backed by the weather client.
type Weather struct {
	client *Client
}

// NewWeather creates a weather service using tools.weather configuration.
func NewWeather(deps lazeltool.Deps) (*Weather, error) {
	cfg, err := lazeltool.LoadConfig[Config](deps)
	if err != nil {
		return nil, err
	}
	return &Weather{client: NewClient(cfg.GeocodingURL, cfg.ForecastURL, cfg.Timeout)}, nil
}

// GetWeather returns current weather conditions for a city.
//
//lazel:tool
func (w *Weather) GetWeather(ctx context.Context, in WeatherInput) (WeatherOutput, error) {
	current, err := w.client.Current(ctx, in.City)
	if err != nil {
		return WeatherOutput{}, err
	}
	return WeatherOutput{
		City:        current.City,
		Temperature: current.Temperature,
		Conditions:  current.Conditions,
	}, nil
}
