// Command put-back is for the cleanup of scripts/device-test.sh. The token, if there is one, comes from stdin.
//
//	put-back <host> <id> config <original> <LED count>...
//	put-back <host> <id> <method> <path> [body]
//
// All of it only happens if the device has the id, which is checked on the same connection each time.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
)

func main() {
	if err := run(os.Args[1:], os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "put-back:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader) error {
	if len(args) < 4 || args[1] == "" {
		return errors.New("usage: put-back <host> <id> config <original> <LED count>..., or <method> <path> [body]")
	}
	token, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	client := api.New(args[0], api.Options{Token: api.Token(token), ExpectID: args[1]})
	client.KeepDevice()
	what := func(ctx context.Context) error { return send(ctx, client, args[2:], len(token) > 0) }
	if args[2] == "config" {
		what = func(ctx context.Context) error { return config(ctx, client, []byte(args[3]), args[4:]) }
	}
	// It may be restarting. All of this can be done twice.
	for try := 0; ; try++ {
		err := what(context.Background())
		var network *api.NetworkError
		if err == nil || try == 5 || !errors.As(err, &network) {
			return err
		}
		time.Sleep(3 * time.Second)
	}
}

func send(ctx context.Context, client *api.Client, args []string, auth bool) error {
	req := api.Request{Method: args[0], Path: "/" + args[1], Auth: auth, SameDevice: true}
	if len(args) > 2 {
		req.Body = []byte(args[2])
	}
	_, err := client.Do(ctx, req)
	var refused *api.Error
	if len(args) == 2 && errors.As(err, &refused) && refused.Status == 404 {
		return nil // what is to be deleted is gone
	}
	return err
}

// config puts the original back if the device has it with one of the LED counts that the script wrote. Any
// other config is from somebody else, and stays. The ETag makes sure that it is still that one.
func config(ctx context.Context, client *api.Client, original []byte, counts []string) error {
	now, err := client.Config(ctx)
	if err != nil {
		return err
	}
	var want, got map[string]any
	if err := errors.Join(json.Unmarshal(original, &want), json.Unmarshal(now.Raw, &got)); err != nil {
		return err
	}
	if reflect.DeepEqual(got, want) {
		return nil
	}
	ours := slices.Contains(counts, strconv.Itoa(now.Value.LEDCount))
	got["led_count"] = want["led_count"]
	if !ours || !reflect.DeepEqual(got, want) {
		return errors.New("somebody else has changed the config, so it stays")
	}
	_, err = client.PutConfig(ctx, original, now.Value.ETag)
	return err
}
