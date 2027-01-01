package usb2snes

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alttpo/snes-devices/devices"
	"github.com/alttpo/snes-devices/protos/sni"
	"github.com/gobwas/ws"
)

// testDevice keeps what applications write and send.
type testDevice struct {
	devices.AutoCloseableDevice
	writes chan []devices.MemoryWriteRequest
	files  chan []byte
}

func (d *testDevice) RequiresMemoryMappingForAddressSpace(context.Context, sni.AddressSpace) (bool, error) {
	return false, nil
}

func (d *testDevice) RequiresMemoryMappingForAddress(context.Context, devices.AddressTuple) (bool, error) {
	return false, nil
}

func (d *testDevice) MultiWriteMemory(_ context.Context, writes ...devices.MemoryWriteRequest) ([]devices.MemoryWriteResponse, error) {
	d.writes <- writes
	return make([]devices.MemoryWriteResponse, len(writes)), nil
}

// PutFile takes a file as the USB driver does: in whole blocks, completed with zeros when there is no more data.
func (d *testDevice) PutFile(_ context.Context, _ string, size uint32, r io.Reader, _ devices.ProgressReportFunc) (uint32, error) {
	var file []byte
	for uint32(len(file)) < size {
		block := make([]byte, 512)
		if _, err := io.ReadFull(r, block); err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return 0, err
		}
		file = append(file, block...)
	}
	d.files <- file[:size]
	return size, nil
}

type testDriver struct {
	devices.Driver
	device *testDevice
}

func (d *testDriver) Kind() string                                { return "test" }
func (d *testDriver) Device(*url.URL) devices.AutoCloseableDevice { return d.device }
func (d *testDriver) Detect() ([]devices.DeviceDescriptor, error) { return nil, nil }
func (d *testDriver) HasCapabilities(...sni.DeviceCapability) (bool, error) {
	return true, nil
}

var driver = &testDriver{}

func init() { devices.Register("test", driver) }

// application is a client of the server, attached to a new device.
type application struct {
	t    *testing.T
	conn net.Conn
}

func attach(t *testing.T) (*application, *testDevice) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(WebsocketHandler))
	t.Cleanup(srv.Close)
	conn, _, _, err := ws.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	driver.device = &testDevice{
		writes: make(chan []devices.MemoryWriteRequest, 1),
		files:  make(chan []byte, 1),
	}
	a := &application{t, conn}
	a.command("Attach", "test://device")
	return a, driver.device
}

func (a *application) command(opcode string, operands ...string) {
	a.t.Helper()
	b, _ := json.Marshal(map[string]any{"Opcode": opcode, "Space": "SNES", "Operands": operands})
	a.frame(ws.NewTextFrame(b))
}

func (a *application) frame(f ws.Frame) {
	a.t.Helper()
	// in one write: the server may hang up as soon as it has read the start of a frame it does not expect
	b, err := ws.CompileFrame(ws.MaskFrame(f))
	if err == nil {
		_, err = a.conn.Write(b)
	}
	if err != nil {
		a.t.Fatal(err)
	}
}

// answer returns the next answer to a command, and the pongs that came before it.
func (a *application) answer() (answer string, pongs []string, err error) {
	for {
		f, err := ws.ReadFrame(a.conn)
		if err != nil {
			return "", pongs, err
		}
		switch f.Header.OpCode {
		case ws.OpPong:
			pongs = append(pongs, string(f.Payload))
		case ws.OpText:
			return string(f.Payload), pongs, nil
		}
	}
}

func hexSize(n int) string { return strconv.FormatInt(int64(n), 16) }

// noZeros is data in which a zero can only be a mistake.
func noZeros(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i%251) + 1
	}
	return p
}

// waysToSend are the ways a client may send the data of a command, all of them allowed.
var waysToSend = []struct {
	name  string
	send  func(a *application, data []byte)
	pings int
}{
	{"one message", func(a *application, data []byte) {
		a.frame(ws.NewBinaryFrame(data))
	}, 0},
	{"several messages", func(a *application, data []byte) {
		for len(data) > 0 {
			n := min(len(data), 1000)
			a.frame(ws.NewBinaryFrame(data[:n]))
			data = data[n:]
		}
	}, 0},
	{"an empty message in between", func(a *application, data []byte) {
		a.frame(ws.NewBinaryFrame(data[:700]))
		a.frame(ws.NewBinaryFrame(nil))
		a.frame(ws.NewBinaryFrame(data[700:]))
	}, 0},
	{"a ping in between", func(a *application, data []byte) { // Python's websockets, every 20 seconds
		a.frame(ws.NewBinaryFrame(data[:700]))
		a.frame(ws.NewPingFrame([]byte("ping")))
		a.frame(ws.NewBinaryFrame(data[700:]))
	}, 1},
	{"a ping before", func(a *application, data []byte) {
		a.frame(ws.NewPingFrame([]byte("ping")))
		a.frame(ws.NewBinaryFrame(data))
	}, 1},
	{"an empty pong in between", func(a *application, data []byte) { // .NET, every 30 seconds
		a.frame(ws.NewBinaryFrame(data[:700]))
		a.frame(ws.NewPongFrame(nil))
		a.frame(ws.NewBinaryFrame(data[700:]))
	}, 0},
	{"fragments with a ping in between", func(a *application, data []byte) {
		a.frame(ws.NewFrame(ws.OpBinary, false, data[:700]))
		a.frame(ws.NewPingFrame([]byte("ping")))
		a.frame(ws.NewFrame(ws.OpContinuation, false, data[700:]))
		a.frame(ws.NewFrame(ws.OpContinuation, true, nil))
	}, 1},
}

func TestWriteTakesAllItsData(t *testing.T) {
	for _, way := range waysToSend {
		t.Run(way.name, func(t *testing.T) {
			a, device := attach(t)
			data := noZeros(3000)
			a.command("PutAddress", "E00000", hexSize(1800), "E01000", hexSize(1200))
			way.send(a, data)
			a.command("AppVersion")
			if _, pongs, err := a.answer(); err != nil || len(pongs) != way.pings {
				t.Fatalf("the next command: %v, %d pings answered of %d", err, len(pongs), way.pings)
			}

			writes := <-device.writes
			if len(writes) != 2 || !bytes.Equal(writes[0].Data, data[:1800]) || !bytes.Equal(writes[1].Data, data[1800:]) {
				t.Errorf("the console received something else than what was sent")
			}
		})
	}
}

func TestUploadTakesAllItsDataAndNoMore(t *testing.T) {
	for _, way := range waysToSend {
		t.Run(way.name, func(t *testing.T) {
			a, device := attach(t)
			file := noZeros(10_000) // not a multiple of the block that the USB driver asks for
			a.command("PutFile", "/game.sfc", hexSize(len(file)))
			way.send(a, file)
			// this one must be answered, not taken for the end of the file:
			a.command("AppVersion")
			if _, pongs, err := a.answer(); err != nil || len(pongs) != way.pings {
				t.Fatalf("the next command: %v, %d pings answered of %d", err, len(pongs), way.pings)
			}
			if !bytes.Equal(<-device.files, file) {
				t.Error("the card received another file than the one sent")
			}
		})
	}
}

// waysToStop are the ways the data of a command may end too soon.
var waysToStop = []struct {
	name string
	stop func(a *application)
}{
	{"a close", func(a *application) {
		a.frame(ws.NewCloseFrame(ws.NewCloseFrameBody(ws.StatusNormalClosure, "")))
	}},
	{"a lost connection", func(a *application) { _ = a.conn.Close() }},
	{"another command", func(a *application) { a.command("AppVersion") }},
}

func TestNothingIsWrittenWithoutAllTheData(t *testing.T) {
	for _, way := range waysToStop {
		for _, sent := range []int{0, 500} {
			t.Run(way.name+" after "+strconv.Itoa(sent), func(t *testing.T) {
				a, device := attach(t)
				a.command("PutAddress", "E00000", hexSize(1000))
				if sent > 0 {
					a.frame(ws.NewBinaryFrame(noZeros(sent)))
				}
				way.stop(a)
				// the server hangs up without an answer:
				if answer, _, err := a.answer(); err == nil {
					t.Errorf("answered %s", answer)
				}
				select {
				case writes := <-device.writes:
					t.Errorf("%d bytes were written, %d of them zeros", len(writes[0].Data), bytes.Count(writes[0].Data, []byte{0}))
				case <-time.After(100 * time.Millisecond):
				}
			})
		}
	}
}

// logged collects the log of the server.
type logged struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logged) has(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.text.String(), text)
}

func TestAnUploadCutShortIsReported(t *testing.T) {
	for _, way := range waysToStop {
		t.Run(way.name, func(t *testing.T) {
			said := &logged{}
			log.SetOutput(said)
			defer log.SetOutput(os.Stderr)

			a, _ := attach(t)
			a.command("PutFile", "/game.sfc", hexSize(10_000))
			a.frame(ws.NewBinaryFrame(noZeros(5000)))
			way.stop(a)
			for deadline := time.Now().Add(5 * time.Second); !said.has("PutFile error: the application did not send all the data"); {
				if time.Now().After(deadline) {
					t.Fatal("the log says nothing about it")
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
