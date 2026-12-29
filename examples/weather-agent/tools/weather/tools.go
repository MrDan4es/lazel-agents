// Package weather demonstrates a real API integration as a lazel tool.
//
// It uses Open-Meteo (https://open-meteo.com), which requires no API key:
// geocoding turns a city name into coordinates, and the forecast API returns
// the current weather for those coordinates.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultGeocodingURL = "https://geocoding-api.open-meteo.com/v1/search"
	defaultForecastURL  = "https://api.open-meteo.com/v1/forecast"
	defaultTimeout      = 10 * time.Second
)

// Config is the tools.weather.* configuration namespace.
type Config struct {
	GeocodingURL string        `mapstructure:"geocoding_url"`
	ForecastURL  string        `mapstructure:"forecast_url"`
	Timeout      time.Duration `mapstructure:"timeout"`
}

// WeatherInput is the get_weather tool input.
type WeatherInput struct {
	City string `json:"city" jsonschema:"city name, for example Berlin or New York"`
}

// WeatherOutput is the get_weather tool result.
type WeatherOutput struct {
	City            string  `json:"city"`
	Country         string  `json:"country,omitempty"`
	TemperatureC    float64 `json:"temperature_c"`
	FeelsLikeC      float64 `json:"feels_like_c"`
	HumidityPercent float64 `json:"humidity_percent"`
	WindSpeedKmh    float64 `json:"wind_speed_kmh"`
	Conditions      string  `json:"conditions"`
	ObservedAt      string  `json:"observed_at,omitempty"`
}

// GetWeather returns the current weather for a city using Open-Meteo.
//
// It resolves the city with the geocoding API and then reads current
// conditions from the forecast API.
//
//lazel:tool name=get_weather
func GetWeather(ctx context.Context, in WeatherInput, cfg *Config) (WeatherOutput, error) {
	city := strings.TrimSpace(in.City)
	if city == "" {
		return WeatherOutput{}, errors.New("city must not be empty")
	}
	if cfg == nil {
		cfg = &Config{}
	}
	geocodingURL := cfg.GeocodingURL
	if geocodingURL == "" {
		geocodingURL = defaultGeocodingURL
	}
	forecastURL := cfg.ForecastURL
	if forecastURL == "" {
		forecastURL = defaultForecastURL
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	client := &http.Client{Timeout: timeout}

	var geo geocodingResponse
	geoQuery := url.Values{}
	geoQuery.Set("name", city)
	geoQuery.Set("count", "1")
	geoQuery.Set("language", "en")
	geoQuery.Set("format", "json")
	if err := getJSON(ctx, client, withQuery(geocodingURL, geoQuery), &geo); err != nil {
		return WeatherOutput{}, fmt.Errorf("geocode %q: %w", city, err)
	}
	if len(geo.Results) == 0 {
		return WeatherOutput{}, fmt.Errorf("city %q not found", city)
	}
	location := geo.Results[0]

	forecastQuery := url.Values{}
	forecastQuery.Set("latitude", fmt.Sprintf("%.6f", location.Latitude))
	forecastQuery.Set("longitude", fmt.Sprintf("%.6f", location.Longitude))
	forecastQuery.Set("current", "temperature_2m,relative_humidity_2m,apparent_temperature,weather_code,wind_speed_10m")
	forecastQuery.Set("timezone", "auto")
	var forecast forecastResponse
	if err := getJSON(ctx, client, withQuery(forecastURL, forecastQuery), &forecast); err != nil {
		return WeatherOutput{}, fmt.Errorf("fetch weather for %q: %w", location.Name, err)
	}

	return WeatherOutput{
		City:            location.Name,
		Country:         location.Country,
		TemperatureC:    forecast.Current.Temperature,
		FeelsLikeC:      forecast.Current.ApparentTemperature,
		HumidityPercent: forecast.Current.Humidity,
		WindSpeedKmh:    forecast.Current.WindSpeed,
		Conditions:      weatherDescription(forecast.Current.WeatherCode),
		ObservedAt:      forecast.Current.Time,
	}, nil
}

type geocodingResponse struct {
	Results []struct {
		Name      string  `json:"name"`
		Country   string  `json:"country"`
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	} `json:"results"`
}

type forecastResponse struct {
	Current struct {
		Time                string  `json:"time"`
		Temperature         float64 `json:"temperature_2m"`
		Humidity            float64 `json:"relative_humidity_2m"`
		ApparentTemperature float64 `json:"apparent_temperature"`
		WeatherCode         int     `json:"weather_code"`
		WindSpeed           float64 `json:"wind_speed_10m"`
	} `json:"current"`
}

func withQuery(rawURL string, query url.Values) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		// Let the HTTP request fail with a clear error instead of masking it.
		return rawURL
	}
	existing := u.Query()
	for key, values := range query {
		for _, value := range values {
			existing.Set(key, value)
		}
	}
	u.RawQuery = existing.Encode()
	return u.String()
}

func getJSON(ctx context.Context, client *http.Client, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("weather API returned %s", resp.Status)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode weather API response: %w", err)
	}
	return nil
}

func weatherDescription(code int) string {
	switch code {
	case 0:
		return "Clear sky"
	case 1:
		return "Mainly clear"
	case 2:
		return "Partly cloudy"
	case 3:
		return "Overcast"
	case 45, 48:
		return "Fog"
	case 51, 53, 55:
		return "Drizzle"
	case 56, 57:
		return "Freezing drizzle"
	case 61, 63, 65:
		return "Rain"
	case 66, 67:
		return "Freezing rain"
	case 71, 73, 75:
		return "Snow"
	case 77:
		return "Snow grains"
	case 80, 81, 82:
		return "Rain showers"
	case 85, 86:
		return "Snow showers"
	case 95:
		return "Thunderstorm"
	case 96, 99:
		return "Thunderstorm with hail"
	default:
		return fmt.Sprintf("Unknown conditions (WMO code %d)", code)
	}
}
