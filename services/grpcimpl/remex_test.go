package grpcimpl

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	devconfig "github.com/alttpo/snes-devices/config"
	"github.com/alttpo/snes-devices/drivers/remex"
	"github.com/alttpo/snes-devices/protos/sni"
	"github.com/alttpo/snes-devices/remex/remexsim"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// End-to-end tests of the DeviceRemex and DeviceRemexFilesystem services (and
// DeviceFilesystem on a Remex device): a gRPC client talks to a gRPC
// server over loopback TCP, whose remex driver talks Remex over TCP to
// remexsim, a simulated Remex emulator with a 60.1 Hz frame clock.

const (
	// WRAM $7E:0000, the frame counter the simulated SNES increments
	simCounter = 0x7E0000
	// WRAM $7E:0100, data it rewrites every frame
	simData    = 0x7E0100
	simDataLen = 0x400
)

var (
	sim    *remexsim.Device
	conn   *grpc.ClientConn
	simURI string
)

func TestMain(m *testing.M) {
	var err error
	sim, err = remexsim.Listen("127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	simURI = "remex://" + sim.Addr()

	// the simulated SNES: each frame rewrites the data, then bumps the counter
	ctx, stopFrames := context.WithCancel(context.Background())
	framesDone := make(chan struct{})
	go func() {
		defer close(framesDone)
		sim.RunFrames(ctx, 0xF50000, remexsim.NTSCFrameRate, func(frame uint64, mem []byte) {
			for i := range simDataLen {
				mem[0xF50100+i] = byte(frame) + byte(i)
			}
		})
	}()

	devconfig.Set(devconfig.Map{"remex_hosts": sim.Addr()})
	remex.DriverInit()

	srv := grpc.NewServer()
	sni.RegisterDevicesServer(srv, &DevicesService{})
	sni.RegisterDeviceMemoryServer(srv, &DeviceMemoryService{})
	sni.RegisterDeviceRemexServer(srv, &DeviceRemexService{})
	sni.RegisterDeviceFilesystemServer(srv, &DeviceFilesystem{})
	sni.RegisterDeviceRemexFilesystemServer(srv, &DeviceRemexFilesystemService{})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	conn, err = grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatal(err)
	}

	code := m.Run()

	_ = conn.Close()
	srv.Stop()
	stopFrames()
	<-framesDone
	_ = sim.Close()
	os.Exit(code)
}

func wram(addr uint32, size uint32) *sni.ReadMemoryRequest {
	return &sni.ReadMemoryRequest{
		RequestAddress:       addr,
		RequestAddressSpace:  sni.AddressSpace_SnesABus,
		RequestMemoryMapping: sni.MemoryMapping_LoROM,
		Size:                 size,
	}
}

func wantStatus(t *testing.T, what string, err error, code codes.Code) {
	t.Helper()
	if status.Code(err) != code {
		t.Fatalf("%s = %v; want %v", what, err, code)
	}
}

func TestDeviceRemex_listed(t *testing.T) {
	rsp, err := sni.NewDevicesClient(conn).ListDevices(context.Background(), &sni.DevicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rsp.Devices {
		if d.Uri == simURI {
			if !slices.Contains(d.Capabilities, sni.DeviceCapability_Remex) {
				t.Fatalf("%s lacks the Remex capability: %v", d.Uri, d.Capabilities)
			}
			return
		}
	}
	t.Fatalf("%s not in %v", simURI, rsp.Devices)
}

func TestDeviceRemex_RemexInfo(t *testing.T) {
	info, err := sni.NewDeviceRemexClient(conn).RemexInfo(context.Background(), &sni.RemexInfoRequest{Uri: simURI})
	if err != nil {
		t.Fatal(err)
	}
	if info.ProtocolVersion != 1 || info.MaxWatches != remexsim.MaxWatchers || info.MaxMemorySets != remexsim.MaxSets ||
		info.MaxWatchRegions != remexsim.RegionPool || !info.SramAutoSaveEnabled {
		t.Fatalf("RemexInfo = %v", info)
	}
}

// watchStats collects a WatchMemory stream and checks it against the frame
// clock.
type watchStats struct {
	name  string
	every int // frames between responses

	n, gaps, bad int
	skipped      uint32
	last         uint32
	first, end   time.Time
}

// watchEvent is a response from either kind of watch stream, with its data
// joined up.
type watchEvent struct {
	Counter, Skipped uint32
	data             []byte
}

func recvWatchMemory(stream sni.DeviceRemex_WatchMemoryClient) func() (*watchEvent, error) {
	return func() (*watchEvent, error) {
		rsp, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		e := &watchEvent{Counter: rsp.Counter, Skipped: rsp.Skipped}
		for _, r := range rsp.Responses {
			e.data = append(e.data, r.Data...)
		}
		return e, nil
	}
}

func recvWatchMemorySet(stream sni.DeviceRemex_WatchMemorySetClient) func() (*watchEvent, error) {
	return func() (*watchEvent, error) {
		rsp, err := stream.Recv()
		if err != nil {
			return nil, err
		}
		return &watchEvent{Counter: rsp.Counter, Skipped: rsp.Skipped, data: bytes.Join(rsp.Data, nil)}, nil
	}
}

func (ws *watchStats) collect(t *testing.T, recv func() (*watchEvent, error)) {
	t.Helper()
	for {
		rsp, err := recv()
		if err != nil {
			if status.Code(err) != codes.DeadlineExceeded && !errors.Is(err, io.EOF) {
				t.Errorf("%s: Recv: %v", ws.name, err)
			}
			return
		}
		now := time.Now()
		if ws.n == 0 {
			ws.first = now
		} else if rsp.Counter != (ws.last+uint32(ws.every))&0xFF {
			ws.gaps++
		}
		ws.n++
		ws.end = now
		ws.last = rsp.Counter
		ws.skipped += rsp.Skipped
		for i, b := range rsp.data {
			if b != byte(rsp.Counter)+byte(i) {
				ws.bad++
				break
			}
		}
	}
}

func (ws *watchStats) check(t *testing.T, dur time.Duration) {
	t.Helper()
	wantRate := remexsim.NTSCFrameRate / float64(ws.every)
	want := dur.Seconds() * wantRate
	rate := 0.0
	if ws.n > 1 {
		rate = float64(ws.n-1) / ws.end.Sub(ws.first).Seconds()
	}
	t.Logf("%s: %d responses in %v (want about %.0f), %.2f/s, %d gaps, %d skipped, %d with wrong data",
		ws.name, ws.n, dur, want, rate, ws.gaps, ws.skipped, ws.bad)
	if float64(ws.n) < want*0.97 || float64(ws.n) > want+2 {
		t.Errorf("%s: %d responses; want about %.0f", ws.name, ws.n, want)
	}
	if math.Abs(rate-wantRate) > 1.5/float64(ws.every) {
		t.Errorf("%s: %.2f responses/s; want %.2f", ws.name, rate, wantRate)
	}
	if ws.gaps != 0 || ws.skipped != 0 || ws.bad != 0 {
		t.Errorf("%s: %d gaps in the counter, %d skipped, %d with wrong data; want none", ws.name, ws.gaps, ws.skipped, ws.bad)
	}
}

// TestDeviceRemex_WatchMemory60fps: counterBits 0, counterPhase 0 streams a
// response for every frame, at 60.1 per second, each with its frame's data.
func TestDeviceRemex_WatchMemory60fps(t *testing.T) {
	const dur = 3 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	stream, err := sni.NewDeviceRemexClient(conn).WatchMemory(ctx, &sni.WatchMemoryRequest{
		Uri:                  simURI,
		CounterAddress:       simCounter,
		CounterAddressSpace:  sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM,
		CounterBits:          0,
		CounterPhase:         0,
		Reads:                []*sni.ReadMemoryRequest{wram(simData, 0x300), wram(simData+0x300, 0x100)},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws := &watchStats{name: "counterBits 0", every: 1}
	ws.collect(t, recvWatchMemory(stream))
	ws.check(t, dur)
}

// TestDeviceRemex_WatchMemorySets60fps: watches on a stored region set and on
// their own reads run side by side, at every frame, every other frame and every
// 4th frame.
func TestDeviceRemex_WatchMemorySets60fps(t *testing.T) {
	rx := sni.NewDeviceRemexClient(conn)
	def, err := rx.DefineMemorySet(context.Background(), &sni.DefineMemorySetRequest{
		Uri: simURI, Regions: []*sni.ReadMemoryRequest{wram(simData, simDataLen)},
	})
	if err != nil {
		t.Fatal(err)
	}
	setID := def.MemorySet.MemorySetId
	defer func() {
		if _, err := rx.FreeMemorySet(context.Background(), &sni.FreeMemorySetRequest{Uri: simURI, MemorySetId: setID}); err != nil {
			t.Errorf("FreeMemorySet: %v", err)
		}
	}()

	const dur = 3 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	watchSet := func(bits, phase uint32) func() (*watchEvent, error) {
		stream, err := rx.WatchMemorySet(ctx, &sni.WatchMemorySetRequest{
			Uri: simURI, CounterAddress: simCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
			CounterMemoryMapping: sni.MemoryMapping_LoROM, CounterBits: bits, CounterPhase: phase,
			MemorySetId: setID,
		})
		if err != nil {
			t.Fatal(err)
		}
		return recvWatchMemorySet(stream)
	}
	watch := func(bits, phase uint32, reads ...*sni.ReadMemoryRequest) func() (*watchEvent, error) {
		stream, err := rx.WatchMemory(ctx, &sni.WatchMemoryRequest{
			Uri: simURI, CounterAddress: simCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
			CounterMemoryMapping: sni.MemoryMapping_LoROM, CounterBits: bits, CounterPhase: phase,
			Reads: reads,
		})
		if err != nil {
			t.Fatal(err)
		}
		return recvWatchMemory(stream)
	}
	streams := []func() (*watchEvent, error){
		watchSet(0, 0),
		watchSet(1, 0),
		watch(2, 1, wram(simData, 64)),
	}
	stats := []*watchStats{
		{name: "set, counterBits 0", every: 1},
		{name: "set, counterBits 1 phase 0", every: 2},
		{name: "reads, counterBits 2 phase 1", every: 4},
	}
	var wg sync.WaitGroup
	for i := range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stats[i].collect(t, streams[i])
		}()
	}
	wg.Wait()
	for _, ws := range stats {
		ws.check(t, dur)
	}
	if stats[1].last&1 != 0 || stats[2].last&3 != 1 {
		t.Errorf("phases: last counters %d and %d", stats[1].last, stats[2].last)
	}
}

// TestDeviceRemex_MemorySets exercises the region set and watch management
// methods, and the status codes they return.
func TestDeviceRemex_MemorySets(t *testing.T) {
	rx := sni.NewDeviceRemexClient(conn)
	mem := sni.NewDeviceMemoryClient(conn)
	ctx := context.Background()

	// DefineMemorySet: a 300-byte read (two device regions) and a 16-byte one
	def, err := rx.DefineMemorySet(ctx, &sni.DefineMemorySetRequest{
		Uri: simURI, Regions: []*sni.ReadMemoryRequest{wram(0x7E2000, 300), wram(0x7E2800, 16)},
	})
	if err != nil {
		t.Fatal(err)
	}
	set := def.MemorySet
	if set.TotalSize != 316 || len(set.Regions) != 2 || set.Regions[0].DeviceAddress != 0xF52000 ||
		set.Regions[0].DeviceAddressSpace != sni.AddressSpace_FxPakPro {
		t.Fatalf("DefineMemorySet = %v", set)
	}
	list, err := rx.ListMemorySets(ctx, &sni.ListMemorySetsRequest{Uri: simURI})
	if err != nil || len(list.MemorySets) != 1 || list.MemorySets[0].MemorySetId != set.MemorySetId {
		t.Fatalf("ListMemorySets = %v, %v", list, err)
	}

	// WriteMemorySet, then ReadMemorySet and DeviceMemory agree
	w0, w1 := bytes.Repeat([]byte{0xA5}, 300), bytes.Repeat([]byte{0x5A}, 16)
	if _, err = rx.WriteMemorySet(ctx, &sni.WriteMemorySetRequest{Uri: simURI, MemorySetId: set.MemorySetId, Data: [][]byte{w0, w1}}); err != nil {
		t.Fatalf("WriteMemorySet: %v", err)
	}
	rd, err := rx.ReadMemorySet(ctx, &sni.ReadMemorySetRequest{Uri: simURI, MemorySetId: set.MemorySetId})
	if err != nil || len(rd.Data) != 2 || !bytes.Equal(rd.Data[0], w0) || !bytes.Equal(rd.Data[1], w1) {
		t.Fatalf("ReadMemorySet = %v, %v", rd, err)
	}
	mr, err := mem.SingleRead(ctx, &sni.SingleReadMemoryRequest{Uri: simURI, Request: wram(0x7E2000+299, 2)})
	if err != nil || !bytes.Equal(mr.Response.Data, []byte{0xA5, 0}) {
		t.Fatalf("SingleRead after WriteMemorySet = %v, %v", mr, err)
	}
	_, err = rx.WriteMemorySet(ctx, &sni.WriteMemorySetRequest{Uri: simURI, MemorySetId: set.MemorySetId, Data: [][]byte{w0}})
	wantStatus(t, "WriteMemorySet with too few regions", err, codes.InvalidArgument)
	_, err = rx.ReadMemorySet(ctx, &sni.ReadMemorySetRequest{Uri: simURI, MemorySetId: 1000})
	wantStatus(t, "ReadMemorySet of an unknown set", err, codes.NotFound)

	// a watch on the set holds it
	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	stream, err := rx.WatchMemorySet(wctx, &sni.WatchMemorySetRequest{
		Uri: simURI, CounterAddress: simCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM, MemorySetId: set.MemorySetId,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rsp, err := stream.Recv(); err != nil || rsp.MemorySetId != set.MemorySetId || len(rsp.Data) != 2 ||
		!bytes.Equal(rsp.Data[0], w0) || !bytes.Equal(rsp.Data[1], w1) {
		t.Fatalf("first WatchMemorySet response = %v, %v", rsp, err)
	}
	list, _ = rx.ListMemorySets(ctx, &sni.ListMemorySetsRequest{Uri: simURI})
	if list.MemorySets[0].Watches != 1 {
		t.Fatalf("set watches = %d; want 1", list.MemorySets[0].Watches)
	}
	_, err = rx.FreeMemorySet(ctx, &sni.FreeMemorySetRequest{Uri: simURI, MemorySetId: set.MemorySetId})
	wantStatus(t, "FreeMemorySet of a watched set", err, codes.FailedPrecondition)
	_, err = rx.ClearMemorySets(ctx, &sni.ClearMemorySetsRequest{Uri: simURI})
	wantStatus(t, "ClearMemorySets with a watched set", err, codes.FailedPrecondition)

	// ClearWatches ends the stream with ABORTED
	if _, err = rx.ClearWatches(ctx, &sni.ClearWatchesRequest{Uri: simURI}); err != nil {
		t.Fatalf("ClearWatches: %v", err)
	}
	for {
		if _, err = stream.Recv(); err != nil {
			break
		}
	}
	wantStatus(t, "WatchMemorySet after ClearWatches", err, codes.Aborted)

	// now the set can go
	if _, err = rx.ClearMemorySets(ctx, &sni.ClearMemorySetsRequest{Uri: simURI}); err != nil {
		t.Fatalf("ClearMemorySets: %v", err)
	}
	list, _ = rx.ListMemorySets(ctx, &sni.ListMemorySetsRequest{Uri: simURI})
	if len(list.MemorySets) != 0 {
		t.Fatalf("sets after ClearMemorySets: %v", list.MemorySets)
	}
	_, err = rx.FreeMemorySet(ctx, &sni.FreeMemorySetRequest{Uri: simURI, MemorySetId: set.MemorySetId})
	wantStatus(t, "FreeMemorySet after ClearMemorySets", err, codes.NotFound)

	// argument checks
	_, err = rx.DefineMemorySet(ctx, &sni.DefineMemorySetRequest{Uri: simURI})
	wantStatus(t, "DefineMemorySet with no regions", err, codes.InvalidArgument)
	bad, err := rx.WatchMemory(ctx, &sni.WatchMemoryRequest{Uri: simURI, CounterAddress: simCounter,
		CounterAddressSpace: sni.AddressSpace_SnesABus, CounterBits: 0, CounterPhase: 1, Reads: []*sni.ReadMemoryRequest{wram(simData, 1)}})
	if err == nil {
		_, err = bad.Recv()
	}
	wantStatus(t, "WatchMemory with counterBits 0 and a phase", err, codes.InvalidArgument)
	badSet, err := rx.WatchMemorySet(ctx, &sni.WatchMemorySetRequest{Uri: simURI, CounterAddress: simCounter,
		CounterAddressSpace: sni.AddressSpace_SnesABus, CounterMemoryMapping: sni.MemoryMapping_LoROM, MemorySetId: 1000})
	if err == nil {
		_, err = badSet.Recv()
	}
	wantStatus(t, "WatchMemorySet of an unknown set", err, codes.NotFound)
}

// TestDeviceRemex_SRAM covers $02 and $03.
func TestDeviceRemex_SRAM(t *testing.T) {
	rx := sni.NewDeviceRemexClient(conn)
	ctx := context.Background()
	rsp, err := rx.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: simURI, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveDisable})
	if err != nil || rsp.SramAutoSaveEnabled || !rsp.SramAutoSaveOverridden {
		t.Fatalf("SetSRAMAutoSave(disable) = %v, %v", rsp, err)
	}
	info, _ := rx.RemexInfo(ctx, &sni.RemexInfoRequest{Uri: simURI})
	if info.SramAutoSaveEnabled || !info.SramAutoSaveOverridden {
		t.Fatalf("RemexInfo after disabling = %v", info)
	}
	rsp, err = rx.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: simURI, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveFollowConfig})
	if err != nil || !rsp.SramAutoSaveEnabled || rsp.SramAutoSaveOverridden {
		t.Fatalf("SetSRAMAutoSave(config) = %v, %v", rsp, err)
	}
	before := sim.Stats().Requests[0x03]
	if _, err = rx.SyncSRAM(ctx, &sni.SyncSRAMRequest{Uri: simURI}); err != nil {
		t.Fatalf("SyncSRAM: %v", err)
	}
	if n := sim.Stats().Requests[0x03] - before; n != 1 {
		t.Fatalf("device saw %d SyncSRAM requests; want 1", n)
	}
}
