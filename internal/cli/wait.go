package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// Clock is the time for commands that wait for the device. Tests have their own.
type Clock struct {
	Now  func() time.Time
	Wait func(context.Context, time.Duration) error
}

func realClock() Clock {
	return Clock{Now: time.Now, Wait: func(ctx context.Context, pause time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
			return nil
		}
	}}
}

// sight is what the device said about itself, and when.
type sight struct {
	api.Info
	asked, answered time.Time
}

func look(ctx context.Context, app *App, client *api.Client) (sight, error) {
	asked := app.clock.Now()
	info, err := client.Info(ctx)
	return sight{info.Value, asked, app.clock.Now()}, err
}

// restartedSince tells whether the device has restarted since an earlier sight. Its uptime is in whole
// seconds, and an answer can take long, so the time between the two is taken as short as it can be.
func (s sight) restartedSince(before sight) bool {
	const inaccuracy = 2
	least := before.UptimeS + int64(s.asked.Sub(before.answered)/time.Second)
	return s.UptimeS+inaccuracy < least
}

// poll calls look every pause until that is done, and tells whether it was within the time. The request that
// runs at the end of the time is stopped. The error is that of look, or that of app.Ctx after Ctrl-C.
func (a *App) poll(pause, timeout time.Duration, look func(context.Context) (done bool, err error)) (bool, error) {
	for end := a.clock.Now().Add(timeout); ; {
		if err := a.clock.Wait(a.Ctx, min(pause, end.Sub(a.clock.Now()))); err != nil {
			return false, err
		}
		left := end.Sub(a.clock.Now())
		if left <= 0 {
			return false, nil
		}
		ctx, cancel := context.WithTimeout(a.Ctx, left)
		done, err := look(ctx)
		ended := ctx.Err() != nil
		cancel()
		switch {
		case a.Ctx.Err() != nil:
			return false, a.Ctx.Err()
		case done || err != nil:
			return done, err
		case ended:
			return false, nil
		}
	}
}

const (
	restartTimeout = 60 * time.Second
	// If the device answers this long after a request that broke and has not restarted, it will not. It
	// restarts about a second after its answer, and fades for up to another one.
	settleTime = 6 * time.Second
)

// restart restarts the device and waits until it answers again. It returns what the device says then.
func restart(app *App, client *api.Client) (api.Info, error) {
	client.KeepDevice()
	before, err := look(app.Ctx, app, client)
	if err != nil {
		return api.Info{}, err
	}
	broken := client.Restart(app.Ctx)
	if broken != nil && !isUnsure(broken) {
		return api.Info{}, broken
	}
	app.Out.Note("Waiting for the restart")
	answered := false
	var same time.Time
	var after api.Info
	done, err := app.poll(time.Second, restartTimeout, func(ctx context.Context) (bool, error) {
		now, err := look(ctx, app, client)
		if err != nil || now.ID != before.ID {
			return false, nil //nolint:nilerr // it does not answer yet
		}
		if now.restartedSince(before) {
			after = now.Info
			return true, nil
		}
		answered = true
		if same.IsZero() {
			same = now.answered
		}
		if broken != nil && now.answered.Sub(same) >= settleTime {
			return false, broken
		}
		return false, nil
	})
	if done || err != nil {
		return after, err
	}
	if answered {
		return api.Info{}, &output.Error{
			Exit: output.ExitError, Code: "not_restarted",
			Message: "the device did not restart, although it said that it would",
		}
	}
	return api.Info{}, &output.Error{
		Exit: output.ExitUnreachable, Code: "unreachable",
		Message: fmt.Sprintf("%s did not answer within %v after the restart", client.Host(), restartTimeout),
		Hint:    "It can have another address now, for example if hostname in its config was changed.",
	}
}

// isUnsure tells whether a request failed in a way that the device may have done it.
func isUnsure(err error) bool {
	var network *api.NetworkError
	return errors.As(err, &network) && network.Unsure
}
