package api

import (
	"context"
	"net/http"
)

const configPath = "/config"

// Config has the fields of the device's config that the CLI knows by name. The others are only in Raw. A
// change must send all of them back, so it is made in Raw and not here.
type Config struct {
	DeviceName string `json:"device_name"`
	Hostname   string `json:"hostname"`
	PixelType  string `json:"pixel_type"`
	ColorOrder string `json:"color_order"`
	DataPin    int    `json:"data_pin"`
	LEDCount   int    `json:"led_count"`
	// ETag says which config this is, for PutConfig.
	ETag string `json:"-"`
}

// SavedConfig is the answer of PUT /config.
type SavedConfig struct {
	Config          Config `json:"config"`
	RestartRequired bool   `json:"restart_required"`
}

// Config reads the saved config, which can wait for a restart.
func (c *Client) Config(ctx context.Context) (Result[Config], error) {
	answer, err := c.Do(ctx, Request{Method: http.MethodGet, Path: configPath, SameDevice: true})
	if err != nil {
		return Result[Config]{}, err
	}
	config, err := decode[Config](c, answer)
	if err != nil {
		return config, err
	}
	// Without it, a change could overwrite that of someone else.
	if config.Value.ETag = answer.Header.Get("ETag"); config.Value.ETag == "" {
		return Result[Config]{}, badAnswer(c)
	}
	return config, nil
}

// PutConfig replaces the whole config, if the saved one still has the ETag. Otherwise the error has the
// status 412. The device checks all values, and saves all of them or nothing.
func (c *Client) PutConfig(ctx context.Context, config []byte, etag string) (Result[SavedConfig], error) {
	answer, err := c.Do(ctx, Request{
		Method: http.MethodPut, Path: configPath, Body: config, Auth: true,
		Header: http.Header{"Content-Type": {"application/json"}, "If-Match": {etag}},
	})
	if err != nil {
		return Result[SavedConfig]{}, err
	}
	saved, err := decode[SavedConfig](c, answer)
	saved.Value.Config.ETag = answer.Header.Get("ETag")
	if err != nil || saved.Value.Config.ETag == "" {
		return Result[SavedConfig]{}, &AnswerError{
			Code: "bad_answer", Host: c.host,
			Text: "accepted the config, but sent something else than expected. The change may have been made",
		}
	}
	return saved, nil
}
