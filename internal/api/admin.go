package api

import (
	"context"
	"net/http"
	"time"
)

// The device gives up after 5 minutes.
const uploadTimeout = 330 * time.Second

// Restart saves what is pending and restarts the device about a second after its answer.
func (c *Client) Restart(ctx context.Context) error {
	answer, err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/restart", Auth: true})
	return restarting(c, answer, err)
}

// Install uploads an app image. The device checks it, answers, and restarts about a second later. If the
// connection breaks, the error is a NetworkError with Unsure, and the device may have installed it.
// progress is as in Request.
func (c *Client) Install(ctx context.Context, image []byte, progress func(sent int64)) error {
	answer, err := c.Do(ctx, Request{
		Method: http.MethodPost, Path: "/ota", Body: image, Auth: true, Timeout: uploadTimeout, Progress: progress,
		Header: http.Header{"Content-Type": {"application/octet-stream"}},
	})
	return restarting(c, answer, err)
}

func restarting(c *Client, answer *Response, err error) error {
	if err != nil {
		return err
	}
	result, err := decode[struct {
		Restarting bool `json:"restarting"`
	}](c, answer)
	if err == nil && !result.Value.Restarting {
		err = badAnswer(c)
	}
	return err
}
