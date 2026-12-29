package weather

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrdan4es/lazel-agents/runtime/lazeltool"
	"github.com/mrdan4es/lazel-agents/runtime/zlog"
)

type fakeDeps struct {
	cfg *Config
}

func (f fakeDeps) LoadConfig(_ string, out any) error {
	if c, ok := out.(*Config); ok && f.cfg != nil {
		*c = *f.cfg
	}
	return nil
}

func (fakeDeps) Logger(context.Context) *zlog.Logger { return nil }
func (fakeDeps) AgentName() string                   { return "weather_agent" }
func (fakeDeps) Namespace() string                   { return "weather" }

var _ lazeltool.Deps = fakeDeps{}

func newWeatherServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/geocode", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("name"); got != "Berlin" {
			t.Errorf("geocode name = %q, want Berlin", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{
				"name":      "Berlin",
				"country":   "Germany",
				"latitude":  52.52,
				"longitude": 13.41,
			}},
		})
	})
	mux.HandleFunc("/forecast", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("latitude") != "52.520000" || q.Get("longitude") != "13.410000" {
			t.Errorf("forecast coords = (%q, %q)", q.Get("latitude"), q.Get("longitude"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"current": map[string]any{
				"time":                 "2026-12-29T12:00",
				"temperature_2m":       18.5,
				"relative_humidity_2m": 60,
				"apparent_temperature": 17.8,
				"weather_code":         1,
				"wind_speed_10m":       12.3,
			},
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestGetWeather(t *testing.T) {
	server := newWeatherServer(t)
	cfg := &Config{
		GeocodingURL: server.URL + "/geocode",
		ForecastURL:  server.URL + "/forecast",
		Timeout:      2 * time.Second,
	}

	out, err := GetWeather(context.Background(), WeatherInput{City: "Berlin"}, cfg)
	if err != nil {
		t.Fatalf("GetWeather: %v", err)
	}
	if out.City != "Berlin" || out.Country != "Germany" {
		t.Fatalf("location = %q, %q", out.City, out.Country)
	}
	if math.Abs(out.TemperatureC-18.5) > 0.001 {
		t.Fatalf("temperature = %v, want 18.5", out.TemperatureC)
	}
	if out.Conditions != "Mainly clear" {
		t.Fatalf("conditions = %q, want Mainly clear", out.Conditions)
	}
}

func TestGetWeatherRejectsEmptyCityAndNotFound(t *testing.T) {
	if _, err := GetWeather(context.Background(), WeatherInput{City: "  "}, &Config{}); err == nil {
		t.Fatal("expected error for empty city")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer server.Close()
	_, err := GetWeather(context.Background(), WeatherInput{City: "Atlantis"}, &Config{GeocodingURL: server.URL})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v, want not found", err)
	}
}

func TestGeneratedLazelToolsContract(t *testing.T) {
	server := newWeatherServer(t)
	tools, err := LazelTools(fakeDeps{cfg: &Config{
		GeocodingURL: server.URL + "/geocode",
		ForecastURL:  server.URL + "/forecast",
	}})
	if err != nil {
		t.Fatalf("LazelTools: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("tools len = %d, want 1", len(tools))
	}
	adkTool := tools[0].ADK()
	if adkTool.Name() != "get_weather" {
		t.Fatalf("tool name = %q, want get_weather", adkTool.Name())
	}
	if adkTool.Description() == "" {
		t.Fatal("tool description is empty")
	}
}
