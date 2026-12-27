package api

import (
	"io"
	"net/http"
	"sync"
)

// reportProgress tells a function how much of the body of a request was read. That is a little more than
// what has arrived. After stop it is not called any more: the transport can go on reading for a moment after
// an early answer.
func reportProgress(req *http.Request, tell func(int64)) (stop func()) {
	var mu sync.Mutex
	stopped := false
	report := func(sent int64) {
		mu.Lock()
		defer mu.Unlock()
		if !stopped {
			tell(sent)
		}
	}
	again := req.GetBody
	req.Body = &countedBody{ReadCloser: req.Body, report: report}
	req.GetBody = func() (io.ReadCloser, error) {
		body, err := again()
		if err != nil {
			return nil, err
		}
		return &countedBody{ReadCloser: body, report: report}, nil
	}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
	}
}

type countedBody struct {
	io.ReadCloser
	sent   int64
	report func(int64)
}

func (b *countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.sent += int64(n)
		b.report(b.sent)
	}
	return n, err
}
