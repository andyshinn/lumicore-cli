package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/andyshinn/lumicore-cli/internal/api"
	"github.com/andyshinn/lumicore-cli/internal/apitest"
	"github.com/andyshinn/lumicore-cli/internal/output"
)

// devTest is a session whose time goes on only with pass.
type devTest struct {
	t        *testing.T
	d        *apitest.Device
	s        *devSession
	now      time.Time
	out, err bytes.Buffer
}

func newDev(t *testing.T, asJSON bool, script string) *devTest {
	t.Helper()
	t.Chdir(t.TempDir())
	writeFile(t, "x.lua", script)
	dev := &devTest{t: t, d: apitest.New(t), now: time.Now()}
	dev.d.Now = func() time.Time { return dev.now }
	streams := output.Streams{In: strings.NewReader(""), Out: &dev.out, Err: &dev.err}
	dev.s = &devSession{
		app:     &App{Globals: &Globals{}, Ctx: t.Context(), Out: output.New(streams, asJSON)},
		client:  api.New(dev.d.Host(), api.Options{Token: apitest.Token}),
		segment: "0", watch: fileWatch{path: "x.lua"},
	}
	var err error
	if dev.s.text, err = dev.s.watch.read(); err != nil {
		t.Fatal(err)
	}
	before, err := dev.s.client.LiveSegment(t.Context(), "0")
	dev.check(err)
	dev.s.light.base = string(before.Raw)
	dev.check(dev.s.start(t.Context(), dev.now))
	return dev
}

func (dev *devTest) check(err error) {
	dev.t.Helper()
	if err != nil {
		dev.t.Fatal(err)
	}
}

func (dev *devTest) pass(d time.Duration) {
	dev.t.Helper()
	for end := dev.now.Add(d); dev.now.Before(end); {
		dev.d.Update(func(*apitest.Device) { dev.now = dev.now.Add(pollEvery) })
		dev.check(dev.s.step(dev.t.Context(), dev.now))
	}
}

func (dev *devTest) save(script string) {
	dev.t.Helper()
	writeFile(dev.t, "x.lua", script)
	dev.touch()
	dev.pass(2 * pollEvery)
}

// touch gives the file a new time, also where the clock of the file system is slow.
func (dev *devTest) touch() {
	dev.t.Helper()
	info, err := os.Stat("x.lua")
	dev.check(err)
	later := info.ModTime().Add(2 * time.Second)
	dev.check(os.Chtimes("x.lua", later, later))
}

func (dev *devTest) puts() int { return count(dev.d, http.MethodPut, "/segments/0/live") }

// live is the script that runs, or "".
func (dev *devTest) live() (source string) {
	dev.d.Update(func(d *apitest.Device) {
		if d.Live != nil && d.Live.Running {
			source = d.Live.Source
		}
	})
	return source
}

func (dev *devTest) wants(out string) {
	dev.t.Helper()
	if got := dev.out.String(); got != out {
		dev.t.Errorf("got %q, want %q", got, out)
	}
	dev.out.Reset()
}

const running = "x.lua: running\n"

func TestDevFollowsEditors(t *testing.T) {
	other := goodScript + "-- 2\n"
	for name, save := range map[string]func(t *testing.T, dev *devTest){
		"in place": func(_ *testing.T, dev *devTest) { dev.save(other) },
		"replaced": func(t *testing.T, dev *devTest) {
			writeFile(t, "x.tmp", other)
			dev.check(os.Rename("x.tmp", "x.lua"))
			dev.pass(2 * pollEvery)
		},
		"moved away first": func(t *testing.T, dev *devTest) {
			dev.check(os.Rename("x.lua", "x.lua~"))
			dev.pass(5 * pollEvery)
			writeFile(t, "x.lua", other)
			dev.pass(2 * pollEvery)
		},
		"in two parts": func(t *testing.T, dev *devTest) {
			writeFile(t, "x.lua", "")
			dev.pass(pollEvery)
			writeFile(t, "x.lua", other[:10])
			dev.pass(pollEvery)
			writeFile(t, "x.lua", other)
			dev.pass(2 * pollEvery)
		},
		"twice": func(_ *testing.T, dev *devTest) {
			writeFile(dev.t, "x.lua", other)
			dev.touch()
			dev.pass(pollEvery)
			dev.touch()
			dev.pass(2 * pollEvery)
			dev.save(other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dev := newDev(t, false, goodScript)
			dev.wants(running)
			save(t, dev)
			dev.pass(time.Second)
			dev.wants(running)
			if n := dev.puts(); n != 2 || dev.live() != other {
				t.Errorf("%d requests, and it runs %q", n, dev.live())
			}
		})
	}
}

func TestDevKeepsTheScript(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.pass(95 * time.Second)
	if n := dev.puts(); n < 9 || n > 10 || dev.live() != goodScript {
		t.Errorf("%d requests, and it runs %q", n, dev.live())
	}
	dev.wants(running)
}

func TestDevRefusedVersion(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.save(refusedScript)
	dev.save(refusedScript) // saved again without a change
	dev.wants(running + "x.lua:2: unexpected symbol near '-'\n")
	dev.pass(65 * time.Second)
	if dev.live() != goodScript {
		t.Errorf("it runs %q", dev.live())
	}
	sent := 0
	for _, r := range dev.d.Requests() {
		if string(r.Body) == refusedScript {
			sent++
		}
	}
	if sent != 1 {
		t.Errorf("the refused version was sent %d times", sent)
	}
	dev.save(goodScript + "--")
	dev.wants(running)
}

func TestDevStartsWithABrokenScript(t *testing.T) {
	dev := newDev(t, false, refusedScript)
	dev.pass(15 * time.Second)
	if n := len(dev.d.Requests()); n != 2 {
		t.Errorf("%d requests", n)
	}
	dev.save(goodScript)
	dev.wants("x.lua:2: unexpected symbol near '-'\n" + running)
}

func TestDevFailure(t *testing.T) {
	dev := newDev(t, false, failingScript)
	dev.pass(5 * time.Second)
	dev.save(failingScript) // no change
	dev.pass(40 * time.Second)
	dev.wants(running + "x.lua:5: attempt to call a nil value (global 'x')\n")
	if n := dev.puts(); n != 1 {
		t.Errorf("sent %d times", n)
	}
	dev.save(goodScript)
	dev.pass(time.Second)
	dev.d.Update(func(d *apitest.Device) { d.FailLive("live: not enough memory") })
	dev.pass(time.Second)
	dev.wants(running + "x.lua: not enough memory\n")
	if dev.s.good != nil {
		t.Errorf("%q counts as good", dev.s.good)
	}
}

func TestDevFailureOfTheVersionBefore(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.pass(time.Second)
	dev.save(goodScript + "-- 2\n")
	dev.pass(time.Second)
	dev.save(refusedScript)
	dev.d.Update(func(d *apitest.Device) { d.FailLive("live:9: no") })
	dev.pass(time.Second)
	if string(dev.s.good) != goodScript {
		t.Errorf("%q counts as good", dev.s.good)
	}
	dev.wants(running + running + "x.lua:2: unexpected symbol near '-'\nx.lua:9: no\n")
}

func TestDevDoesNotTakeTheLightBack(t *testing.T) {
	for name, change := range map[string]func(*apitest.Device){
		"an effect":      func(d *apitest.Device) { d.Select("flow") },
		"another script": func(d *apitest.Device) { d.Live = &apitest.Live{Source: "--", LastPut: d.Now(), Running: true} },
	} {
		t.Run(name, func(t *testing.T) {
			dev := newDev(t, false, goodScript)
			dev.pass(9900 * time.Millisecond) // just before the script would be sent again
			puts := dev.puts()
			dev.d.Update(change)
			dev.pass(25 * time.Second)
			if dev.puts() != puts || dev.live() == goodScript {
				t.Error("it took the light back")
			}
			if out := dev.out.String(); strings.Count(out, "Save the file to run it again") != 1 {
				t.Errorf("got %q", out)
			}
			dev.save(goodScript) // also without a change
			if dev.live() != goodScript {
				t.Errorf("it runs %q", dev.live())
			}
		})
	}
}

// Between the look and the request that keeps the script, somebody may select an effect while the
// device is busy. A second try would come after that.
func TestDevKeepsWithOneTryOnly(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.pass(9900 * time.Millisecond)
	dev.d.Next(apitest.Pass, func(w http.ResponseWriter, r apitest.Request) bool {
		if r.Method != http.MethodPut {
			t.Errorf("got %s %s", r.Method, r.Path)
		}
		dev.d.Select("flow")
		return apitest.Busy(w, r)
	})
	dev.pass(5 * time.Second)
	if dev.live() != "" || dev.s.light.ours != nil {
		t.Error("it took the light back")
	}
}

func TestDevBrokenConnection(t *testing.T) {
	other := goodScript + "-- 2\n"
	arrive := func(d *apitest.Device) apitest.Fault {
		return func(http.ResponseWriter, apitest.Request) bool {
			d.Live = &apitest.Live{Source: other, LastPut: d.Now(), Running: true}
			panic(http.ErrAbortHandler)
		}
	}
	taken := func(d *apitest.Device) apitest.Fault {
		return func(http.ResponseWriter, apitest.Request) bool {
			d.Select("flow")
			panic(http.ErrAbortHandler)
		}
	}
	lost := func(*apitest.Device) apitest.Fault { return apitest.Drop }
	for name, test := range map[string]struct {
		fault func(*apitest.Device) apitest.Fault
		puts  int
		live  string
	}{
		"before the change": {lost, 3, other},
		"after the change":  {arrive, 2, other},
		"then an effect":    {taken, 2, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dev := newDev(t, false, goodScript)
			dev.pass(400 * time.Millisecond)
			dev.d.Next(test.fault(dev.d))
			dev.save(other)
			dev.pass(3 * time.Second)
			if dev.puts() != test.puts || dev.live() != test.live {
				t.Errorf("%d requests, and it runs %q", dev.puts(), dev.live())
			}
			if n := strings.Count(dev.err.String(), "warning:"); n != 1 {
				t.Errorf("got %q", dev.err.String())
			}
		})
	}
}

func TestDevWithoutTheDeviceForAWhile(t *testing.T) {
	away := func(w http.ResponseWriter, _ apitest.Request) bool {
		w.WriteHeader(http.StatusInternalServerError)
		return true
	}
	for seconds, lives := range map[int]bool{15: true, 45: false} {
		dev := newDev(t, false, goodScript)
		dev.pass(time.Second)
		dev.d.Next(slices.Repeat([]apitest.Fault{away}, seconds)...)
		dev.pass(time.Duration(seconds+2) * time.Second)
		if got := dev.live() == goodScript; got != lives {
			t.Errorf("after %d s: it runs %q", seconds, dev.live())
		}
		if text := dev.err.String(); strings.Count(text, "\n") != 2 || !strings.Contains(text, "answers again") {
			t.Errorf("got %q", text)
		}
	}
}

func TestDevFileIsGone(t *testing.T) {
	dev := newDev(t, false, goodScript)
	if err := os.Remove("x.lua"); err != nil {
		t.Fatal(err)
	}
	dev.pass(20 * time.Second)
	if strings.Count(dev.err.String(), "is gone") != 1 || dev.live() != goodScript {
		t.Errorf("got %q", dev.err.String())
	}
	dev.save(goodScript + "--")
	dev.wants(running + running)
}

func TestDevErrorsThatEndIt(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.d.Update(func(d *apitest.Device) { d.Token = "other" })
	dev.now = dev.now.Add(keepEvery)
	err := dev.s.step(t.Context(), dev.now)
	if err == nil || explain(err).Exit != output.ExitToken {
		t.Errorf("got %v", err)
	}
}

func TestDevWithOldFirmware(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "x.lua", goodScript)
	at(d, "PUT", "/segments/0/live", apitest.Answer(http.StatusMethodNotAllowed, nil, `{"error":{"code":"method_not_allowed","message":"no"}}`))
	r := s.fails(output.ExitRefused, "method_not_allowed", "effect", "dev", "x.lua")
	if !strings.Contains(r.err, d.Info.Firmware.Build) {
		t.Errorf("got %s", r.err)
	}
}

func TestDevGolden(t *testing.T) {
	back := inTestdata(t)
	var got strings.Builder
	for _, asJSON := range []bool{false, true} {
		dev := newDev(t, asJSON, goodScript)
		dev.pass(time.Second)
		dev.save(refusedScript)
		dev.save(failingScript)
		dev.pass(time.Second)
		dev.save(goodScript)
		dev.d.Update(func(d *apitest.Device) { d.Select("flow") })
		dev.pass(time.Second)
		dev.save(goodScript + "--")
		dev.check(dev.s.end(t.Context(), false))
		dev.check(dev.s.push(t.Context()))
		got.WriteString(dev.out.String() + "--- stderr\n" + dev.err.String())
	}
	back()
	compare(t, "effect_dev", got.String())
}

// interrupted runs a command, and presses Ctrl-C when the device gets a request.
func (s *session) interrupted(d *apitest.Device, when func(apitest.Request) bool, args ...string) result {
	s.t.Helper()
	ctx, cancel := context.WithCancel(s.t.Context())
	defer cancel()
	watch := func(_ http.ResponseWriter, r apitest.Request) bool {
		if when(r) {
			cancel()
			time.Sleep(50 * time.Millisecond) // the request still runs
		}
		return false
	}
	d.Next(slices.Repeat([]apitest.Fault{watch}, 50)...)
	var out, err bytes.Buffer
	exit := Main(ctx, args, s.streams(&out, &err))
	return result{exit, out.String(), err.String()}
}

func isPut(r apitest.Request) bool { return r.Method == http.MethodPut }

func TestDevCtrlC(t *testing.T) {
	looks := 0
	for name, when := range map[string]func(apitest.Request) bool{
		"while the script is sent": isPut,
		"while it looks": func(r apitest.Request) bool {
			if r.Method == http.MethodGet && r.Path == "/segments/0" {
				looks++
			}
			return looks == 2
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := apitest.New(t)
			s := withToken(t, d)
			writeFile(t, "x.lua", goodScript)
			before := slices.Clone(d.Scripts)
			r := s.interrupted(d, when, "effect", "dev", "x.lua", "--json")
			if r.exit != output.ExitOK || r.err != "" {
				t.Fatalf("got %+v", r)
			}
			lines := strings.Split(strings.TrimSpace(r.out), "\n")
			var last devEvent
			if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil || last.Event != "ended" {
				t.Errorf("%v: got %s", err, r.out)
			}
			d.Update(func(d *apitest.Device) {
				if d.Live != nil || d.Selected != "fire" || !slices.Equal(d.Scripts, before) {
					t.Error("the device is not as before")
				}
			})
			if n := count(d, http.MethodDelete, "/segments/0/live"); n != 1 {
				t.Errorf("ended %d times", n)
			}
		})
	}
}

func TestDevCtrlCLeavesOthersAlone(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.d.Update(func(d *apitest.Device) { d.Live = &apitest.Live{Source: "--", LastPut: d.Now(), Running: true} })
	dev.check(dev.s.end(t.Context(), false))
	if dev.live() != "--" {
		t.Error("it ended the script of somebody else")
	}
}

func TestDevCtrlCWhenTheDeviceDoesNotAnswer(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.d.Stop()
	err := dev.s.end(t.Context(), false)
	if err == nil || explain(err).Exit != output.ExitUnreachable || !strings.Contains(explain(err).Hint, "30 s") {
		t.Errorf("got %v", err)
	}
}

func TestDevPush(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "x.lua", goodScript)
	if r := s.interrupted(d, isPut, "effect", "dev", "x.lua", "--push"); r.exit != 0 || !strings.HasSuffix(r.out, "Stored x: Test\n") {
		t.Errorf("got %+v", r)
	}
	d.Update((*apitest.Device).ClearFaults)
	writeFile(t, "bad.lua", refusedScript)
	r := s.interrupted(d, isPut, "effect", "dev", "bad.lua", "--push", "--json")
	if r.exit != output.ExitError || !strings.Contains(r.err, `"nothing_to_push"`) {
		t.Errorf("got %+v", r)
	}
	d.Update((*apitest.Device).ClearFaults)
	writeFile(t, "fire.lua", goodScript)
	s.fails(output.ExitUsage, "usage", "effect", "dev", "fire.lua", "--push")
	s.fails(output.ExitRefused, "not_found", "effect", "dev", "x.lua", "--segment", "7")
	if d.Live != nil {
		t.Error("a script runs")
	}
}

// busyThen answers a request with busy. change is what somebody else does right after it.
func busyThen(d *apitest.Device, change func(*apitest.Device)) apitest.Fault {
	return func(w http.ResponseWriter, r apitest.Request) bool {
		change(d)
		return apitest.Busy(w, r)
	}
}

func nothing(*apitest.Device)        {}
func selectFlow(d *apitest.Device)   { d.Select("flow") }
func someoneElses(d *apitest.Device) { startScript("-- theirs")(d) }
func startScript(source string) func(*apitest.Device) {
	return func(d *apitest.Device) {
		d.Live = &apitest.Live{Source: source, LastPut: d.Now(), Running: true}
	}
}

func TestDevBusyOnSave(t *testing.T) {
	other := goodScript + "-- 2\n"
	for name, test := range map[string]struct {
		lost   bool // the light, before the save
		change func(*apitest.Device)
		live   string
	}{
		"ours runs":                         {false, nothing, other},
		"ours runs, then an effect":         {false, selectFlow, ""},
		"ours runs, then another script":    {false, someoneElses, "-- theirs"},
		"an effect runs":                    {true, nothing, other},
		"an effect runs, then another":      {true, selectFlow, ""},
		"an effect runs, then a new script": {true, someoneElses, "-- theirs"},
	} {
		t.Run(name, func(t *testing.T) {
			dev := newDev(t, false, goodScript)
			dev.pass(400 * time.Millisecond)
			if test.lost {
				dev.d.Update(func(d *apitest.Device) { d.Select("fire") })
				dev.pass(time.Second)
				dev.d.Next(apitest.Pass) // the look before the script is sent
			}
			dev.d.Next(busyThen(dev.d, test.change))
			dev.save(other)
			dev.pass(3 * time.Second)
			if got := dev.live(); got != test.live {
				t.Errorf("it runs %q, want %q", got, test.live)
			}
		})
	}
}

func TestDevBusyAtTheStart(t *testing.T) {
	d := apitest.New(t)
	s := withToken(t, d)
	writeFile(t, "x.lua", goodScript)
	d.Next(apitest.Pass, apitest.Busy, apitest.Pass)
	puts := 0
	r := s.interrupted(d, func(r apitest.Request) bool {
		if isPut(r) {
			puts++
		}
		return isPut(r)
	}, "effect", "dev", "x.lua")
	if r.exit != 0 || puts != 1 || !strings.Contains(r.out, running) {
		t.Errorf("%d more requests, got %+v", puts, r)
	}
}

// Somebody runs a version that this session had before.
func TestDevEndLeavesAnOldVersionAlone(t *testing.T) {
	for _, seen := range []bool{true, false} {
		dev := newDev(t, false, goodScript)
		dev.save(goodScript + "-- 2\n")
		dev.d.Update(startScript(goodScript))
		if seen {
			dev.pass(2 * time.Second)
		}
		dev.check(dev.s.end(t.Context(), false))
		if dev.live() != goodScript {
			t.Errorf("noticed before: %v. It ended the script of somebody else", seen)
		}
	}
	dev := newDev(t, false, goodScript) // also one that was refused here
	dev.save(refusedScript)
	dev.d.Update(startScript(refusedScript))
	dev.check(dev.s.end(t.Context(), false))
	if dev.live() != refusedScript {
		t.Error("it ended the script of somebody else")
	}
}

func TestDevEndWhenBusy(t *testing.T) {
	for want, change := range map[string]func(*apitest.Device){"": nothing, "-- theirs": someoneElses} {
		dev := newDev(t, false, goodScript)
		dev.d.Next(apitest.Pass, busyThen(dev.d, change))
		dev.check(dev.s.end(t.Context(), false))
		if dev.live() != want {
			t.Errorf("it runs %q, want %q", dev.live(), want)
		}
	}
	dev := newDev(t, false, goodScript)
	dev.d.Next(slices.Repeat([]apitest.Fault{apitest.Pass, apitest.Busy}, endTries)...)
	if err := dev.s.end(t.Context(), false); err == nil || dev.live() == "" {
		t.Errorf("got %v", err)
	}
}

// The device has got the last version, but its answer was lost, and then comes Ctrl-C.
func TestDevEndAfterALostAnswer(t *testing.T) {
	other := goodScript + "-- 2\n"
	dev := newDev(t, false, goodScript)
	dev.pass(time.Second)
	dev.d.Next(func(http.ResponseWriter, apitest.Request) bool {
		startScript(other)(dev.d)
		panic(http.ErrAbortHandler)
	})
	dev.save(other)
	dev.check(dev.s.end(t.Context(), false))
	dev.check(dev.s.push(t.Context()))
	dev.d.Update(func(d *apitest.Device) {
		if d.Live != nil || d.Scripts[len(d.Scripts)-1].Source != other {
			t.Errorf("live: %v, stored: %q", d.Live, d.Scripts[len(d.Scripts)-1].Source)
		}
	})
}

func TestDevFileCannotBeReadForAMoment(t *testing.T) {
	dev := newDev(t, false, goodScript)
	locked := true
	dev.s.watch.load = func(path string) ([]byte, error) {
		if locked {
			return nil, os.ErrPermission
		}
		return readScript(path)
	}
	dev.save(goodScript + "--")
	dev.pass(3 * time.Second)
	if n := strings.Count(dev.err.String(), "cannot read"); n != 1 {
		t.Errorf("%d warnings: %s", n, dev.err.String())
	}
	locked = false // and nothing else changes
	dev.pass(pollEvery)
	dev.wants(running + running)
}

// The answer for B is lost, and C is saved before the next look. That B ran must not be forgotten.
func TestDevSaveAfterALostAnswer(t *testing.T) {
	b, c := goodScript+"-- B\n", failingScript
	for name, test := range map[string]struct {
		b    string
		good string
	}{"B runs": {b, b}, "B fails": {failingScript + "-- B\n", goodScript}} {
		t.Run(name, func(t *testing.T) {
			dev := newDev(t, false, goodScript)
			dev.pass(400 * time.Millisecond)
			dev.d.Next(func(http.ResponseWriter, apitest.Request) bool {
				startScript(test.b)(dev.d)
				if test.b != b {
					dev.d.FailLive("live:7: no")
				}
				panic(http.ErrAbortHandler)
			})
			dev.save(test.b)
			dev.save(c)
			dev.pass(2 * time.Second)
			dev.check(dev.s.end(t.Context(), false))
			if string(dev.s.good) != test.good {
				t.Errorf("%q counts as good, want %q", dev.s.good, test.good)
			}
			if out := dev.out.String(); strings.Count(out, running) != 3 || !strings.Contains(out, "x.lua:5: ") {
				t.Errorf("got %q", out)
			}
		})
	}
}

// The device can tell the error a moment before it stops the script.
func TestDevEndWhileTheDeviceStopsTheScript(t *testing.T) {
	dev := newDev(t, false, goodScript)
	dev.pass(time.Second)
	dev.save(goodScript + "-- 2\n")
	dev.pass(time.Second)
	if string(dev.s.good) == goodScript {
		t.Fatal("the second version does not count as good")
	}
	dev.d.Update(func(d *apitest.Device) { d.FailLive("live:7: no") })
	dev.check(dev.s.end(t.Context(), false))
	if string(dev.s.good) != goodScript || dev.live() != "" {
		t.Errorf("%q counts as good, and it runs %q", dev.s.good, dev.live())
	}
}
