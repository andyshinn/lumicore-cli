package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// The device ends a live script 30 s after the last request with one.
const (
	pollEvery = 100 * time.Millisecond // the file
	lookEvery = time.Second            // the segment
	lookSoon  = 300 * time.Millisecond // after a new version: many errors come with the first frame
	keepEvery = 10 * time.Second

	// After Ctrl-C a running request may still finish, so that it cannot start the script after it was ended.
	requestGrace = 3 * time.Second
	endTimeout   = 10 * time.Second
)

// EffectDevCmd is "effect dev" (§6.2 of the design).
type EffectDevCmd struct {
	File    string `arg:"" help:"The script."`
	Segment string `help:"Number of the segment." default:"0" placeholder:"N"`
	Push    bool   `help:"Store the last good version at the end."`
}

// Run runs the script on each save, until Ctrl-C.
func (c *EffectDevCmd) Run(app *App) error {
	client, err := app.TokenClient()
	if err != nil {
		return err
	}
	s := &devSession{app: app, client: client, segment: c.Segment, watch: fileWatch{path: c.File}, sent: map[string]bool{}}
	if s.text, err = s.watch.read(); err != nil {
		return err
	}
	if c.Push {
		// Not after an hour of work.
		script, found, err := client.FindScript(app.Ctx, slugOf(c.File))
		if err != nil {
			return err
		}
		if found && script.Value.Builtin {
			return output.Usage("--push cannot replace the built-in effect %s. Give the file another name", script.Value.Slug)
		}
	}
	before, err := client.LiveSegment(app.Ctx, c.Segment)
	if err != nil {
		return err
	}
	app.Out.Note("Watching %s. Ctrl-C ends it and brings back what was selected (%s).", c.File, shown(before.Value))

	err = s.run()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(app.Ctx), endTimeout)
	defer cancel()
	if endErr := s.end(ctx, err != nil); err == nil {
		err = endErr
	} else if endErr != nil {
		app.Out.Warn("the script may still run, and ends by itself after 30 s: %s", explain(endErr).Message)
	}
	if err != nil || !c.Push {
		return err
	}
	return s.push(ctx)
}

// devSession is one session of "effect dev". step does everything that is due at a time, so that tests
// need no real waiting.
type devSession struct {
	app     *App
	client  *api.Client
	segment string
	watch   fileWatch

	text    []byte // as it was saved last
	bad     bool   // text was refused or has failed, so it is not sent again
	pending bool   // text could not be sent, but still has to be

	running []byte // the version that the device has accepted last
	good    []byte // the last version that was seen to run
	older   []byte // the good one before it
	holds   bool   // running is what the segment shows, as far as we know
	sent    map[string]bool

	sentAt, keptAt, lookAt time.Time
	trouble                bool // the last request got no useful answer
}

// run returns nil after Ctrl-C.
func (s *devSession) run() error {
	interrupted := s.app.Ctx
	ctx, cancel := context.WithCancel(context.WithoutCancel(interrupted))
	defer cancel()
	defer context.AfterFunc(interrupted, func() { time.AfterFunc(requestGrace, cancel) })()

	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	err := s.start(ctx, time.Now())
	for err == nil {
		select {
		case <-interrupted.Done():
			return nil
		case <-ticker.C:
			if interrupted.Err() == nil { // both can be ready
				err = s.step(ctx, time.Now())
			}
		}
	}
	if ctx.Err() != nil {
		return nil // Ctrl-C, and the request did not finish in time
	}
	return err
}

// start sends the first version. If the device cannot be reached now, that is an error of the command.
func (s *devSession) start(ctx context.Context, now time.Time) error {
	err := s.put(ctx, now)
	if err != nil && !s.refused(err) {
		return s.tooOld(ctx, err)
	}
	return s.afterPut(err)
}

// tooOld explains why a segment that exists cannot run a live script.
func (s *devSession) tooOld(ctx context.Context, err error) error {
	var refused *api.Error
	if !errors.As(err, &refused) || (refused.Code != "method_not_allowed" && refused.Code != "not_found") {
		return err
	}
	e := *explain(err)
	e.Message = "the firmware of the device cannot run scripts without storing them"
	if info, infoErr := s.client.Info(ctx); infoErr == nil {
		e.Message += ". It is " + info.Value.Version + ", build " + info.Value.Firmware.Build
	}
	e.Hint = "Update it, or use: lumicore effect push"
	return &e
}

func (s *devSession) step(ctx context.Context, now time.Time) error {
	text, saved, err := s.watch.poll()
	if errors.Is(err, errFileGone) {
		s.app.Out.Warn("%s is gone. Waiting until it is back", s.watch.path)
	} else if err != nil {
		s.app.Out.Warn("cannot read the script: %s", explain(err).Message)
	}
	// Without a change there is nothing to do, except to take back the light.
	if saved && (!bytes.Equal(text, s.text) || (!s.holds && !s.bad)) {
		s.text = text
		return s.send(ctx, now)
	}
	if s.holds && !now.Before(s.lookAt) {
		return s.look(ctx, now)
	}
	return nil
}

func (s *devSession) put(ctx context.Context, now time.Time) error {
	s.sent[hashOf(s.text)] = true
	s.sentAt, s.bad, s.pending = now, false, false
	answer, err := s.client.RunLive(ctx, s.segment, s.text)
	if err == nil {
		return s.accepted(answer)
	}
	return err
}

// accepted is for a version that the device runs now.
func (s *devSession) accepted(segment api.Result[api.LiveSegment]) error {
	s.running, s.holds, s.pending = s.text, true, false
	s.keptAt, s.lookAt = s.sentAt, s.sentAt.Add(lookSoon)
	s.recovered()
	return s.event(devEvent{Event: "running", Hash: hashOf(s.text), Segment: segment.Raw}, "%s: running", s.watch.path)
}

// send sends what was saved.
func (s *devSession) send(ctx context.Context, now time.Time) error {
	return s.afterPut(s.put(ctx, now))
}

// afterPut decides what an error means. It returns those that end the session.
func (s *devSession) afterPut(err error) error {
	var network *api.NetworkError
	switch {
	case err == nil:
		return nil
	case s.refused(err):
		s.bad = api.AboutScript(err)
		s.recovered()
		return s.scriptFailed("refused", scriptError(err, s.watch.path, "live"))
	case !api.Temporary(err):
		return err
	case s.holds, errors.As(err, &network) && network.Unsure:
		// Try again, but look first: maybe it was done, and maybe somebody has selected something since.
		s.holds, s.pending, s.lookAt = true, true, s.sentAt.Add(lookEvery)
		s.failing(err)
		return nil
	}
	s.failing(err)
	s.app.Out.Note("Save the file to try again.")
	return nil
}

// refused tells whether the device said no to this version. The session goes on, for the next one.
func (*devSession) refused(err error) bool {
	var refused *api.Error
	return api.AboutScript(err) || (errors.As(err, &refused) && refused.Code == "live_in_use")
}

// look finds out what the segment shows, and keeps the script alive only if that is still ours.
func (s *devSession) look(ctx context.Context, now time.Time) error {
	s.lookAt = now.Add(lookEvery)
	answer, err := s.client.LiveSegment(ctx, s.segment)
	if err != nil {
		return s.later(err)
	}
	s.recovered()
	segment := answer.Value
	arrived := s.pending && segment.Hash == hashOf(s.text)
	if segment.Live == nil || (!arrived && (s.running == nil || segment.Hash != hashOf(s.running))) {
		return s.lost(answer)
	}
	if arrived { // the device had got it after all
		if err := s.accepted(answer); err != nil {
			return err
		}
	}
	if !*segment.Live {
		return s.failed(ctx, now, segment.LiveError)
	}
	if segment.Error == nil {
		s.works()
	}
	switch {
	case now.Sub(s.keptAt) >= keepEvery: // before a new version, which may fail for longer than 30 s
		return s.keep(ctx, now)
	case s.pending:
		return s.send(ctx, now)
	}
	return nil
}

func (s *devSession) keep(ctx context.Context, now time.Time) error {
	_, err := s.client.KeepLive(ctx, s.segment, s.running)
	if err == nil {
		s.keptAt = now
		return nil
	}
	var refused *api.Error
	if errors.As(err, &refused) && refused.Code == "script_error" {
		return s.failed(ctx, now, refused.Message) // since the look
	}
	return s.later(err)
}

// later is for errors after which the next look tries again.
func (s *devSession) later(err error) error {
	if !api.Temporary(err) {
		return err
	}
	s.failing(err)
	return nil
}

// failed is for a version that ran and was stopped by the device.
func (s *devSession) failed(ctx context.Context, now time.Time, message string) error {
	s.holds = false
	s.worksNot()
	if !s.pending && bytes.Equal(s.text, s.running) {
		s.bad = true
	}
	err := s.scriptFailed("failed", located(&api.Error{Code: "script_error", Message: message}, s.watch.path, "live"))
	if err != nil || !s.pending {
		return err
	}
	return s.send(ctx, now)
}

func (s *devSession) works() {
	if !bytes.Equal(s.good, s.running) {
		s.good, s.older = s.running, s.good
	}
}

// worksNot is for a version that ran, maybe for a while.
func (s *devSession) worksNot() {
	if bytes.Equal(s.good, s.running) {
		s.good = s.older
	}
}

// lost is for when somebody else has the light now. It is not taken back until the next save.
func (s *devSession) lost(segment api.Result[api.LiveSegment]) error {
	s.holds, s.pending, s.bad = false, false, false
	return s.event(devEvent{Event: "lost", Segment: segment.Raw},
		"%s: not running, the segment shows %s. Save the file to run it again", s.watch.path, shown(segment.Value))
}

// end brings back what was selected, if one of our scripts is what runs. After an error it says so only if
// a script has run.
func (s *devSession) end(ctx context.Context, afterError bool) error {
	if len(s.sent) == 0 {
		return nil
	}
	segment, err := s.client.LiveSegment(ctx, s.segment)
	if err != nil {
		return stillRunning(err)
	}
	if live := segment.Value.Live; live != nil && s.sent[segment.Value.Hash] {
		if s.running != nil && segment.Value.Hash == hashOf(s.running) {
			if *live && segment.Value.Error == nil {
				s.works()
			} else {
				s.worksNot()
			}
		}
		if err := s.client.EndLive(ctx, s.segment); err != nil {
			return stillRunning(err)
		}
		if segment, err = s.client.LiveSegment(ctx, s.segment); err != nil {
			return err
		}
	}
	if afterError && s.running == nil {
		return nil
	}
	return s.event(devEvent{Event: "ended", Segment: segment.Raw}, "Ended. The segment shows %s", shown(segment.Value))
}

func stillRunning(err error) error {
	e := *explain(err)
	e.Hint = "The script may still run. It ends by itself after 30 s."
	return &e
}

func (s *devSession) push(ctx context.Context) error {
	if s.good == nil {
		return &output.Error{
			Exit: output.ExitError, Code: "nothing_to_push",
			Message: "nothing was stored, because no version of " + s.watch.path + " ran without an error",
		}
	}
	if !bytes.Equal(s.good, s.text) {
		s.app.Out.Warn("the last version of %s does not work, so an earlier one is stored", s.watch.path)
	}
	stored, same, err := pushScript(ctx, s.client, s.watch.path, slugOf(s.watch.path), s.good)
	if err != nil {
		return err
	}
	return s.app.Out.Event(devEvent{Event: "pushed", Effect: stored.Raw}, func(t *output.Text) {
		printPushed(t, stored.Value, same)
	})
}

// failing tells about trouble with the device once, and recovered about its end.
func (s *devSession) failing(err error) {
	if !s.trouble {
		s.app.Out.Warn("%s", explain(err).Message)
	}
	s.trouble = true
}

func (s *devSession) recovered() {
	if s.trouble {
		s.app.Out.Note("The device answers again.")
	}
	s.trouble = false
}

// devEvent is a line of the output with --json.
type devEvent struct {
	Event   string          `json:"event"` // running, refused, failed, lost, ended or pushed
	Hash    string          `json:"hash,omitempty"`
	Error   *devError       `json:"error,omitempty"`
	Segment json.RawMessage `json:"segment,omitempty"` // as the device sent it
	Effect  json.RawMessage `json:"effect,omitempty"`
}

type devError struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Key     *string `json:"key,omitempty"`
	Line    int     `json:"line,omitempty"`
}

func (s *devSession) event(event devEvent, format string, args ...any) error {
	return s.app.Out.Event(event, func(t *output.Text) { t.Line(format, args...) })
}

// scriptFailed writes an error in the script. It is a result here, not the end of the command.
func (s *devSession) scriptFailed(event string, err error) error {
	e := explain(err)
	message := e.Message
	if !e.Located {
		message = s.watch.path + ": " + message
	}
	return s.event(devEvent{Event: event, Error: &devError{e.Code, message, e.Key, e.Line}}, "%s", message)
}

// shown tells what a segment shows.
func shown(segment api.LiveSegment) string {
	switch {
	case segment.Live != nil && *segment.Live:
		return "another live script"
	case segment.Effect != nil:
		return *segment.Effect
	}
	return "nothing"
}
