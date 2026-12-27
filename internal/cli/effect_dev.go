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
	endTries     = 5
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
	s := &devSession{app: app, client: client, segment: c.Segment, watch: fileWatch{path: c.File}}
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
	s.light.base = string(before.Raw)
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

	text []byte // as it was saved last
	todo bool   // text still has to be sent
	bad  bool   // text was refused or has failed, so it is not sent again

	light ownership

	ran   bool   // a version was accepted
	good  []byte // the last version that was seen to run
	older []byte // the good one before it

	keptAt, lookAt time.Time
	trouble        bool // the last request got no useful answer
}

// ownership is what the session knows about whose script the segment shows. The session only ends, repeats
// or replaces by itself what is its own.
//
//	PUT is answered      ours is the new version
//	PUT is refused       as before
//	PUT gets no answer   maybe is the new version, until settle finds out
//	it fails, or the segment shows something else   nothing is ours
type ownership struct {
	ours  []byte // the version that the segment shows, as far as we know. nil: none
	maybe []byte // a version that the device may have got. nil: none
	base  string // if nothing is ours: what the segment showed when text was saved, which may be replaced
}

// settle compares it with what the segment shows. It returns our version there, or nil. arrived means
// that it is the one of maybe.
func (o *ownership) settle(segment api.LiveSegment) (version []byte, arrived bool) {
	switch {
	case segment.Live == nil:
	case o.maybe != nil && segment.Hash == hashOf(o.maybe):
		version, arrived = o.maybe, true
	case o.ours != nil && segment.Hash == hashOf(o.ours):
		version = o.ours
	}
	o.ours, o.maybe = version, nil
	return version, arrived
}

// seen is what an answer about the segment means for the session.
type seen int

const (
	seenOthers  seen = iota // somebody else's, or what was there before
	seenStopped             // our version, which has failed
	seenRunning             // our version
)

// observe takes in everything that an answer about the segment says: whose script it is, whether it
// works, and what the user has to know. Each answer goes through here.
func (s *devSession) observe(now time.Time, answer api.Result[api.LiveSegment]) (seen, error) {
	segment := answer.Value
	version, arrived := s.light.settle(segment)
	if version == nil {
		return seenOthers, nil
	}
	if arrived { // the device had got it after all
		if err := s.accepted(now, version, answer); err != nil {
			return seenRunning, err
		}
	}
	if *segment.Live && segment.Error == nil {
		s.works(version)
		return seenRunning, nil
	}
	s.worksNot(version)
	if *segment.Live {
		return seenRunning, nil // the device is about to stop it. The next answer has the error
	}
	s.light.ours, s.light.base = nil, string(answer.Raw)
	if !s.todo && bytes.Equal(s.text, version) {
		s.bad = true
	}
	return seenStopped, s.scriptFailed("failed",
		located(&api.Error{Code: "script_error", Message: segment.LiveError}, s.watch.path, "live"))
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
	s.todo = true
	err := s.put(ctx, now)
	var network *api.NetworkError
	if errors.As(err, &network) {
		return err
	}
	return s.tooOld(ctx, s.afterPut(now, err))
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
	if saved && (!bytes.Equal(text, s.text) || (s.idle() && !s.bad)) {
		s.text, s.todo, s.bad = text, true, false
		return s.save(ctx, now)
	}
	if !s.idle() && !now.Before(s.lookAt) {
		return s.look(ctx, now)
	}
	return nil
}

// idle: nothing of ours is on the device, and nothing has to be sent.
func (s *devSession) idle() bool { return s.light.ours == nil && s.light.maybe == nil && !s.todo }

// save sends what was just saved, which may take the light from anybody.
func (s *devSession) save(ctx context.Context, now time.Time) error {
	if s.light.ours == nil || s.light.maybe != nil {
		// What is there now may be replaced, also if it takes more than one try.
		segment, err := s.client.LiveSegment(ctx, s.segment)
		if err != nil {
			if s.light.ours == nil && s.light.maybe == nil && api.Temporary(err) {
				s.todo = false // without knowing what is there, a later try could be too late
				s.failing(err)
				s.app.Out.Note("Save the file to try again.")
				return nil
			}
			s.lookAt = now.Add(lookEvery)
			return s.later(err)
		}
		s.recovered()
		if _, err := s.observe(now, segment); err != nil || !s.todo {
			return err
		}
		s.light.base = string(segment.Raw)
	}
	return s.send(ctx, now)
}

// put sends text, once. Before another try somebody may have selected something, so look decides about it.
func (s *devSession) put(ctx context.Context, now time.Time) error {
	s.light.maybe = s.text
	answer, err := s.client.RunLive(ctx, s.segment, s.text)
	if err == nil {
		return s.accepted(now, s.text, answer)
	}
	var refused *api.Error
	var network *api.NetworkError
	if errors.As(err, &refused) || (errors.As(err, &network) && !network.Unsure) {
		s.light.maybe = nil // the device has said no, or did not get it
	}
	return err
}

// accepted is for a version that the device has got.
func (s *devSession) accepted(now time.Time, version []byte, segment api.Result[api.LiveSegment]) error {
	s.light.ours, s.light.maybe = version, nil
	s.ran = true
	if bytes.Equal(version, s.text) {
		s.todo = false
	}
	s.keptAt, s.lookAt = now, now.Add(lookSoon)
	s.recovered()
	return s.event(devEvent{Event: "running", Hash: hashOf(version), Segment: segment.Raw}, "%s: running", s.watch.path)
}

func (s *devSession) send(ctx context.Context, now time.Time) error {
	return s.afterPut(now, s.put(ctx, now))
}

// afterPut decides what an error means. It returns those that end the session.
func (s *devSession) afterPut(now time.Time, err error) error {
	switch {
	case err == nil:
		return nil
	case s.refused(err):
		s.todo, s.bad = false, api.AboutScript(err)
		s.recovered()
		return s.scriptFailed("refused", scriptError(err, s.watch.path, "live"))
	}
	s.lookAt = now.Add(lookEvery)
	return s.later(err)
}

// refused tells whether the device said no to this version. The session goes on, for the next one.
func (*devSession) refused(err error) bool {
	var refused *api.Error
	return api.AboutScript(err) || (errors.As(err, &refused) && refused.Code == "live_in_use")
}

// look finds out what the segment shows. It keeps the script alive, or sends what is still to be sent, only
// if nobody else has changed something.
func (s *devSession) look(ctx context.Context, now time.Time) error {
	s.lookAt = now.Add(lookEvery)
	answer, err := s.client.LiveSegment(ctx, s.segment)
	if err != nil {
		return s.later(err)
	}
	s.recovered()
	hadNone := s.light.ours == nil
	what, err := s.observe(now, answer)
	switch {
	case err != nil:
		return err
	case what == seenOthers && s.todo && hadNone && string(answer.Raw) == s.light.base:
		return s.send(ctx, now)
	case what == seenOthers:
		return s.lost(answer)
	case what == seenStopped && s.todo:
		return s.send(ctx, now)
	case what == seenStopped:
		return nil
	}
	switch {
	case answer.Value.Error != nil && !s.todo:
		s.lookAt = now.Add(lookSoon) // the device is stopping it
		return nil
	case now.Sub(s.keptAt) >= keepEvery: // before a new version, which may fail for longer than 30 s
		return s.keep(ctx, now)
	case s.todo:
		return s.send(ctx, now)
	}
	return nil
}

func (s *devSession) keep(ctx context.Context, now time.Time) error {
	_, err := s.client.RunLive(ctx, s.segment, s.light.ours)
	if err == nil {
		s.keptAt = now
		return nil
	}
	var refused *api.Error
	if errors.As(err, &refused) && refused.Code == "script_error" {
		s.lookAt = now.Add(lookSoon) // it has failed since the look. The next one gets the error
		return nil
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

func (s *devSession) works(version []byte) {
	if !bytes.Equal(s.good, version) {
		s.good, s.older = version, s.good
	}
}

// worksNot is for a version that ran, maybe for a while.
func (s *devSession) worksNot(version []byte) {
	if bytes.Equal(s.good, version) {
		s.good = s.older
	}
}

// lost is for when somebody else has the light now. It is not taken back until the next save.
func (s *devSession) lost(segment api.Result[api.LiveSegment]) error {
	s.todo, s.bad = false, false
	return s.event(devEvent{Event: "lost", Segment: segment.Raw},
		"%s: not running, the segment shows %s. Save the file to run it again", s.watch.path, shown(segment.Value))
}

// end brings back what was selected, if it is our script that runs. After an error it says so only if one
// has run.
func (s *devSession) end(ctx context.Context, afterError bool) error {
	for try := 0; ; try++ {
		segment, err := s.client.LiveSegment(ctx, s.segment)
		if err != nil {
			return stillRunning(err)
		}
		what, err := s.observe(time.Now(), segment)
		if err != nil {
			return err
		}
		if what != seenRunning {
			if afterError && !s.ran {
				return nil
			}
			return s.event(devEvent{Event: "ended", Segment: segment.Raw}, "Ended. The segment shows %s", shown(segment.Value))
		}
		// Once, and then the next look decides: by then somebody else may have a script there.
		if err := s.client.EndLive(ctx, s.segment); err != nil && (!api.Temporary(err) || try == endTries-1) {
			return stillRunning(err)
		} else if err != nil {
			select {
			case <-ctx.Done():
				return stillRunning(err)
			case <-time.After(lookSoon):
			}
		} else {
			s.light.ours = nil
		}
	}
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
