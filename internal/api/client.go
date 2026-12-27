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
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	// ExpectID is the id that the device must have before it gets the token. It is asked for on the
	// same connection, each time.
	ExpectID  string
	UserAgent string
	// Wait pauses before a request is sent again. nil: it waits. Tests use another clock.
	Wait func(context.Context, time.Duration) error
	// Log gets a line for each request and answer. The token is never in it.
	Log func(line string)
}

// Client sends requests to one device, one at a time. It can be used by several goroutines.
type Client struct {
	host  string
	opts  Options
	plain *http.Transport // for everything but the token with ExpectID
	wait  func(context.Context, time.Duration) error

	mu   sync.Mutex
	keep bool // see KeepDevice
}

// New makes a client for a host from ParseHost.
func New(host string, opts Options) *Client {
	c := &Client{host: host, opts: opts, plain: newTransport(dial), wait: opts.Wait}
	if c.wait == nil {
		c.wait = wait
	}
	return c
}

type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// The transports are used without an http.Client, so nothing here can follow a redirect.
func newTransport(dial dialFunc) *http.Transport {
	return &http.Transport{
		Proxy:                  nil, // it would see the token
		DialContext:            dial,
		MaxConnsPerHost:        1,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

// errNotSent is the error of oneConnection for a request that would have needed a second one.
var errNotSent = errors.New("it was closed before the token was sent")

// oneConnection makes a transport that connects once and never again. What the device on it says about
// itself is therefore true for all requests of the transport, also if Go silently repeats one.
func oneConnection() *http.Transport {
	var used atomic.Bool
	return newTransport(func(ctx context.Context, network, address string) (net.Conn, error) {
		if used.Swap(true) {
			return nil, errNotSent
		}
		return dial(ctx, network, address)
	})
}

// Host is the address of the device.
func (c *Client) Host() string { return c.host }

// KeepDevice is for commands that send several requests to one device: the device that answers the first
// one is taken for ExpectID, if there is none yet. Without it, another device could have the address later,
// such as after a restart, or while the user is in an editor.
func (c *Client) KeepDevice() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep = true
}

// HasToken tells whether requests with Auth can be sent.
func (c *Client) HasToken() bool { return c.opts.Token != "" }

// Request is one request to the device.
type Request struct {
	Method string
	Path   string // after /api/v1, from Path() if it contains a name
	Body   []byte
	Header http.Header
	Auth   bool // needs the token
	// SameDevice: after KeepDevice, the answer must be from the device with ExpectID, as with Auth. For what
	// a later request with the token depends on.
	SameDevice bool
	// Timeout is for one try, from the connection to the end of the answer. 0: 15 s. Finding the address and
	// connecting have limits of their own in dial.go, because a .local name can take long.
	Timeout time.Duration
	// Progress is told how many bytes of the body were sent, from 0 again with each try. It is called by
	// another goroutine, but never after Do has returned.
	Progress func(sent int64)
	// Once: send it only once, also if the device is busy. For what must not come later than meant.
	Once bool
}

func (r Request) reads() bool { return r.Method == http.MethodGet }

// Response is a complete answer with a 2xx status.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// Do sends a request and reads the whole answer. If the device is busy it tries again, and also if
// the connection breaks and nothing can have changed. The errors are ErrNoToken, those of errors.go and that of ctx.
func (c *Client) Do(ctx context.Context, req Request) (*Response, error) {
	if req.Auth && c.opts.Token == "" {
		return nil, ErrNoToken
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for try := 0; ; try++ {
		answer, err := c.try(ctx, req)
		if err == nil || req.Once || try == maxRetries || !canRetry(err) {
			return answer, err
		}
		pause := firstWait << try
		c.log("  again in %v: %v", pause, err)
		if err := c.wait(ctx, pause); err != nil {
			return nil, err
		}
	}
}

func canRetry(err error) bool {
	var refused *Error
	if errors.As(err, &refused) {
		return refused.Status == http.StatusServiceUnavailable && refused.Code == "busy"
	}
	var network *NetworkError
	return errors.As(err, &network) && network.Connected && !network.Unsure && !network.Timeout
}

func (c *Client) try(ctx context.Context, req Request) (*Response, error) {
	learn := c.keep && c.opts.ExpectID == ""
	check := c.opts.ExpectID != "" && (req.Auth || (c.keep && req.SameDevice))
	if !learn && !check {
		return c.send(ctx, c.plain, req)
	}
	// Another device can be at the address with each new connection. So the token only goes over a
	// connection on which the device has just told its id.
	c.plain.CloseIdleConnections() // the device has few sockets
	checked := oneConnection()
	defer checked.CloseIdleConnections()
	identity := Request{Method: http.MethodGet, Path: infoPath}
	same := req.reads() && req.Path == infoPath // then this is the answer already
	if same {
		identity.Timeout = req.Timeout
	}
	answer, err := c.send(ctx, checked, identity)
	if err != nil {
		return nil, err
	}
	info, err := decodeInfo(c, answer)
	if err != nil {
		return nil, err
	}
	if learn {
		c.opts.ExpectID = info.Value.ID
	}
	if !strings.EqualFold(info.Value.ID, c.opts.ExpectID) {
		return nil, &WrongDeviceError{Host: c.host, Want: c.opts.ExpectID, Got: info.Value.ID}
	}
	if same {
		return answer, nil
	}
	return c.send(ctx, checked, req)
}

func (c *Client) send(ctx context.Context, transport *http.Transport, req Request) (*Response, error) {
	timeout := req.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	limited, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	limited = httptrace.WithClientTrace(limited, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		timer := time.AfterFunc(timeout, func() { cancel(context.DeadlineExceeded) })
		context.AfterFunc(limited, func() { timer.Stop() })
	}})

	base := url.URL{Scheme: "http", Host: c.host}
	var body io.Reader // a type that NewRequest knows, so that it sets the length and can repeat it
	if req.Body != nil {
		body = bytes.NewReader(req.Body)
	}
	out, err := http.NewRequestWithContext(limited, req.Method, base.String()+basePath+req.Path, body)
	if err != nil {
		return nil, fmt.Errorf("cannot make the request: %w", err)
	}
	if req.Progress != nil && req.Body != nil {
		stop := reportProgress(out, req.Progress)
		defer stop()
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
	in, err := transport.RoundTrip(out)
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
	result := &NetworkError{Host: c.host, Connected: connected, Unsure: connected && !req.reads()}
	text := err.Error()
	var network net.Error
	var op *net.OpError
	switch {
	case errors.Is(err, errNotSent):
		result.Connected, result.Unsure = true, false
		text = errNotSent.Error()
	case errors.As(err, &network) && network.Timeout():
		result.Timeout = true
		if !connected {
			timeout = dialTimeout
		}
		text = fmt.Sprintf("no answer within %v", timeout)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		text = "it was closed before the end of the answer"
	case errors.As(err, &op) && op.Err != nil:
		text = op.Err.Error() // the rest repeats the address
	}
	// Go's errors can quote the answer, and that can have the token in it. So only the text is kept.
	result.Reason = c.redact(text)
	c.log("< %s", result.Reason)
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
	token := string(c.opts.Token)
	quoted := strings.Trim(strconv.Quote(token), `"`) // as %q in an error of Go writes it
	return strings.NewReplacer(token, hidden, quoted, hidden).Replace(text)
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
