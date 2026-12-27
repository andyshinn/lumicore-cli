package api_test

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/apitest"
)

func TestUploadProgress(t *testing.T) {
	d := apitest.New(t)
	d.Next(apitest.Busy)
	body := make([]byte, 1000)
	var steps []int64
	_, err := client(d, api.Options{}).Do(t.Context(), api.Request{
		Method: http.MethodPatch, Path: "/state", Body: body, Progress: func(sent int64) { steps = append(steps, sent) },
	})
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Code != "invalid_json" { // so it had a length
		t.Errorf("got %v", err)
	}
	if len(steps) != 2 || steps[0] != 1000 || steps[1] != 1000 { // once for each try
		t.Errorf("progress %v", steps)
	}
	if r := d.Requests()[1]; len(r.Body) != len(body) {
		t.Errorf("%d bytes arrived", len(r.Body))
	}
}

// The device answers as soon as it has seen what is wrong, and reads the rest for some time.
func TestAnswerDuringTheUpload(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	go func() {
		conn, err := server.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		in := bufio.NewReader(conn)
		if _, err := http.ReadRequest(in); err != nil {
			return
		}
		const text = `{"error":{"code":"wrong_chip","message":"m"}}`
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 45\r\n\r\n"+text)
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		_, _ = io.Copy(io.Discard, in)
	}()
	returned := false
	_, err = api.New(server.Addr().String(), api.Options{}).Do(t.Context(), api.Request{
		Method: http.MethodPost, Path: "/ota", Body: make([]byte, 32<<20),
		Progress: func(int64) {
			if returned { // -race also reports it
				t.Error("progress after the end")
			}
		},
	})
	returned = true
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Code != "wrong_chip" {
		t.Errorf("got %v", err)
	}
}
