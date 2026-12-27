package api

import (
	"context"
	"net/http"
	"regexp"
	"time"
)

const infoPath = "/info"

// §6.1 of the firmware's design.
var idFormat = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Info is the answer of GET /info.
type Info struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Firmware struct {
		Build     string `json:"build"`
		Slot      string `json:"slot"`
		Confirmed bool   `json:"confirmed"`
	} `json:"firmware"`
	Chip struct {
		Model string `json:"model"`
		Cores int    `json:"cores"`
	} `json:"chip"`
	FlashSize int64 `json:"flash_size"`
	Heap      struct {
		Free    int64 `json:"free"`
		MinFree int64 `json:"min_free"`
	} `json:"heap"`
	UptimeS int64 `json:"uptime_s"`
	Network struct {
		Connected bool   `json:"connected"`
		SSID      string `json:"ssid"`
		IP        string `json:"ip"`
		Hostname  string `json:"hostname"`
	} `json:"network"`
	Light struct {
		FPS         float64 `json:"fps"`
		RenderUS    int64   `json:"render_us"`
		WireUS      int64   `json:"wire_us"`
		MaxLateUS   int64   `json:"max_late_us"`
		EstimatedMA int64   `json:"estimated_ma"`
		Limited     bool    `json:"limited"`
	} `json:"light"`
}

// Info reads what the device is and how it is doing.
func (c *Client) Info(ctx context.Context) (Result[Info], error) {
	return c.InfoWithin(ctx, 0)
}

// InfoWithin is Info with another Timeout of the request.
func (c *Client) InfoWithin(ctx context.Context, timeout time.Duration) (Result[Info], error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: infoPath, Timeout: timeout})
	if err != nil {
		return Result[Info]{}, err
	}
	return decodeInfo(c, answer)
}

func decodeInfo(c *Client, answer *Response) (Result[Info], error) {
	info, err := decode[Info](c, answer)
	if err == nil && !idFormat.MatchString(info.Value.ID) {
		err = &AnswerError{Code: "bad_answer", Host: c.host, Text: "sent no id of a device. Is it a Lumicore device?"}
	}
	return info, err
}

// CheckToken asks the device whether the token is right. It changes nothing.
func (c *Client) CheckToken(ctx context.Context) error {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/auth", Auth: true})
	if err == nil && answer.Status != http.StatusNoContent {
		return badAnswer(c)
	}
	return err
}
