// Package api is the only code that speaks HTTP to a device. It follows §6 of the firmware's design.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	basePath       = "/api/v1"
	defaultTimeout = 15 * time.Second
	maxAnswer      = 8 << 20
	maxRetries     = 3
	firstWait      = 250 * time.Millisecond // doubles with each retry
)

// Options of a client. All are optional.
type Options struct {
	// Token is only sent with requests that have Auth.
	Token Token
	// ExpectID is the id that the device must have before it gets the token.
	ExpectID  string
	UserAgent string
	// Log gets a line for each request and answer. The token is never in it.
	Log func(line string)
}

// Client sends requests to one device, one at a time. It can be used by several goroutines.
type Client struct {
	host string
	opts Options
	http *http.Client
	wait func(context.Context, time.Duration) error

	mu       sync.Mutex
	verified bool // the device at the address has ExpectID
}

// New makes a client for a host from ParseHost.
func New(host string, opts Options) *Client {
	return &Client{
		host: host,
		opts: opts,
		http: &http.Client{
			Transport: &http.Transport{
				Proxy:                  nil, // it would see the token
				DialContext:            dial,
				MaxConnsPerHost:        1,
				DisableCompression:     true,
				MaxResponseHeaderBytes: 64 << 10,
			},
			// Following one could send the token somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		wait: wait,
	}
}

// Host is the address of the device.
func (c *Client) Host() string { return c.host }

// HasToken tells whether requests with Auth can be sent.
func (c *Client) HasToken() bool { return c.opts.Token != "" }

// Request is one request to the device.
type Request struct {
	Method string
	Path   string // after /api/v1, from Path() if it contains a name
	Body   []byte
	Header http.Header
	Auth   bool // needs the token
	// Timeout is for one try, with the answer. 0: 15 s.
	Timeout time.Duration
}

func (r Request) reads() bool { return r.Method == http.MethodGet }

// Response is a complete answer with a 2xx status.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Do sends a request and reads the whole answer. If the device is busy it tries again, and also if
// the connection breaks while reading. The errors are ErrNoToken, those of errors.go and that of ctx.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	if req.Auth && c.opts.Token == "" {
		return nil, ErrNoToken
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for try := 0; ; try++ {
		answer, err := c.try(ctx, req)
		if err == nil || try == maxRetries || !canRetry(req, err) {
			return answer, err
		}
		pause := firstWait << try
		c.log("  again in %v: %v", pause, err)
		if err := c.wait(ctx, pause); err != nil {
			return nil, err
		}
	}
}

func canRetry(req Request, err error) bool {
	var refused *Error
	if errors.As(err, &refused) {
		return refused.Status == http.StatusServiceUnavailable && refused.Code == "busy"
	}
	var network *NetworkError
	return errors.As(err, &network) && req.reads() && network.Connected && !network.Timeout
}

func (c *Client) try(ctx context.Context, req Request) (*Response, error) {
	if req.Auth && c.opts.ExpectID != "" && !c.verified {
		answer, err := c.send(ctx, Request{Method: http.MethodGet, Path: infoPath})
		if err != nil {
			return nil, err
		}
		info, err := decodeInfo(c, answer)
		if err != nil {
			return nil, err
		}
		if !strings.EqualFold(info.Value.ID, c.opts.ExpectID) {
			return nil, &WrongDeviceError{Host: c.host, Want: c.opts.ExpectID, Got: info.Value.ID}
		}
		c.verified = true
	}
	answer, err := c.send(ctx, req)
	var network *NetworkError
	if errors.As(err, &network) {
		c.verified = false // it may have another address when it is back
	}
	return answer, err
}

func (c *Client) send(ctx context.Context, req Request) (*Response, error) {
	timeout := req.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	base := url.URL{Scheme: "http", Host: c.host}
	var body io.Reader
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	out, err := http.NewRequestWithContext(limited, req.Method, base.String()+basePath+req.Path, body)
	if err != nil {
		return nil, fmt.Errorf("cannot make the request: %w", err)
	}
	for name, values := range req.Header {
		out.Header[name] = values
	}
	if c.opts.UserAgent != "" {
		out.Header.Set("User-Agent", c.opts.UserAgent)
	}
	note := ""
	if req.Auth {
		out.Header.Set("Authorization", "Bearer "+string(c.opts.Token))
		note = ", with the token"
	}
	c.log("> %s %s (%d bytes%s)", req.Method, out.URL, len(req.Body), note)

	start := time.Now()
	in, err := c.http.Do(out)
	if err != nil {
		return nil, c.networkError(ctx, req, err, timeout, !isDialError(err))
	}
	defer func() { _ = in.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(in.Body, maxAnswer+1))
	if err != nil {
		return nil, c.networkError(ctx, req, err, timeout, true)
	}
	c.log("< %s (%d bytes, %d ms)", in.Status, len(answer), time.Since(start).Milliseconds())
	if len(answer) > maxAnswer {
		return nil, &AnswerError{Code: "bad_answer", Host: c.host, Text: "sent an answer that is too long"}
	}
	switch {
	case in.StatusCode >= 200 && in.StatusCode < 300:
		return &Response{Status: in.StatusCode, Header: in.Header, Body: answer}, nil
	case in.StatusCode >= 300 && in.StatusCode < 400:
		return nil, &AnswerError{
			Code: "redirect", Host: c.host,
			Text: "answered with a redirect, which a Lumicore device never does. It was not followed",
		}
	}
	return nil, c.deviceError(in.StatusCode, answer)
}

func (c *Client) deviceError(status int, body []byte) *Error {
	var answer struct {
		Error struct {
			Code    string  `json:"code"`
			Message string  `json:"message"`
			Key     *string `json:"key"`
			Line    int     `json:"line"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &answer); err != nil || answer.Error.Code == "" {
		text := strings.TrimSpace(fmt.Sprintf("%d %s", status, http.StatusText(status)))
		return &Error{Status: status, Code: fmt.Sprintf("http_%d", status), Message: "the answer was " + text}
	}
	e := answer.Error
	if e.Key != nil {
		key := c.redact(*e.Key)
		e.Key = &key
	}
	return &Error{Status: status, Code: c.redact(e.Code), Message: c.redact(e.Message), Key: e.Key, Line: e.Line}
}

func (c *Client) networkError(ctx context.Context, req Request, err error, timeout time.Duration, connected bool) error {
	if ctx.Err() != nil {
		return ctx.Err() // the caller has given up
	}
	result := &NetworkError{Host: c.host, Err: err, Connected: connected, Unsure: connected && !req.reads()}
	var network net.Error
	var inURL *url.Error
	var op *net.OpError
	switch {
	case errors.As(err, &network) && network.Timeout():
		result.Timeout = true
		if !connected {
			timeout = min(timeout, dialTimeout)
		}
		result.Err = fmt.Errorf("no answer within %v", timeout)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		result.Err = errors.New("it was closed before the end of the answer")
	case errors.As(err, &op) && op.Err != nil:
		result.Err = op.Err // the rest repeats the address
	case errors.As(err, &inURL):
		result.Err = inURL.Err
	}
	c.log("< %v", result.Err)
	return result
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func (c *Client) log(format string, args ...any) {
	if c.opts.Log != nil {
		c.opts.Log(c.redact(fmt.Sprintf(format, args...)))
	}
}

// redact removes the token from what a device or a library says.
func (c *Client) redact(text string) string {
	if c.opts.Token == "" {
		return text
	}
	return strings.ReplaceAll(text, string(c.opts.Token), hidden)
}

func wait(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
