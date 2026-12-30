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

// defaultGeocodingQuery holds Open-Meteo geocoding defaults, outside the tool
// body. They are merged with the user-supplied city name.
var defaultGeocodingQuery = url.Values{
	"count":    {"1"},
	"language": {"en"},
	"format":   {"json"},
}

// Client calls the Open-Meteo geocoding and forecast APIs.
type Client struct {
	geocodingURL string
	forecastURL  string
	http         *http.Client
}

// NewClient builds an Open-Meteo client with the configured endpoints.
func NewClient(geocodingURL, forecastURL string, timeout time.Duration) *Client {
	return &Client{
		geocodingURL: geocodingURL,
		forecastURL:  forecastURL,
		http:         &http.Client{Timeout: timeout},
	}
}

type currentWeather struct {
	City        string
	Temperature float64
	Conditions  string
}

// Current resolves the city and returns its current weather conditions.
func (c *Client) Current(ctx context.Context, city string) (currentWeather, error) {
	city = strings.TrimSpace(city)
	if city == "" {
		return currentWeather{}, errors.New("city must not be empty")
	}
	loc, err := c.geocode(ctx, city)
	if err != nil {
		return currentWeather{}, err
	}
	forecast, err := c.forecast(ctx, loc)
	if err != nil {
		return currentWeather{}, err
	}
	return currentWeather{
		City:        loc.Name,
		Temperature: forecast.Current.Temperature,
		Conditions:  weatherDescription(forecast.Current.WeatherCode),
	}, nil
}

func (c *Client) geocode(ctx context.Context, city string) (location, error) {
	query := make(url.Values, len(defaultGeocodingQuery)+1)
	for key, values := range defaultGeocodingQuery {
		query[key] = append([]string(nil), values...)
	}
	query.Set("name", city)

	var resp geocodingResponse
	if err := getJSON(ctx, c.http, withQuery(c.geocodingURL, query), &resp); err != nil {
		return location{}, fmt.Errorf("geocode %q: %w", city, err)
	}
	if len(resp.Results) == 0 {
		return location{}, fmt.Errorf("city %q not found", city)
	}
	return resp.Results[0], nil
}

func (c *Client) forecast(ctx context.Context, loc location) (forecastResponse, error) {
	query := url.Values{}
	query.Set("latitude", fmt.Sprintf("%.6f", loc.Latitude))
	query.Set("longitude", fmt.Sprintf("%.6f", loc.Longitude))
	query.Set("current", "temperature_2m,weather_code")
	query.Set("timezone", "auto")

	var resp forecastResponse
	if err := getJSON(ctx, c.http, withQuery(c.forecastURL, query), &resp); err != nil {
		return forecastResponse{}, fmt.Errorf("fetch weather for %q: %w", loc.Name, err)
	}
	return resp, nil
}

type location struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type geocodingResponse struct {
	Results []location `json:"results"`
}

type forecastResponse struct {
	Current struct {
		Temperature float64 `json:"temperature_2m"`
		WeatherCode int     `json:"weather_code"`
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
