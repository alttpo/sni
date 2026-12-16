package grpcimpl

// End-to-end tests of the DeviceMemoryWatch, DeviceSRAM and
// DeviceFilesystemExt services: a gRPC client talks to a gRPC server over
// loopback TCP, whose fxpaktcp driver talks the FX Pak USB protocol over TCP
// to fxpaksim, a simulated FX Pak with a 60.1 Hz frame clock.

import (
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	devconfig "github.com/alttpo/snes-devices/config"
	"github.com/alttpo/snes-devices/drivers/fxpakpro"
	"github.com/alttpo/snes-devices/drivers/fxpakpro/fxpaksim"
	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

const (
	// WRAM $7E:0000, the frame counter the simulated SNES increments
	simCounter = 0x7E0000
	// WRAM $7E:0100, data it rewrites every frame
	simData    = 0x7E0100
	simDataLen = 0x400
)

var (
	sim    *fxpaksim.Device
	conn   *grpc.ClientConn
	simURI string
)

func TestMain(m *testing.M) {
	var err error
	sim, err = fxpaksim.Listen("127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	simURI = "fxpaktcp://" + sim.Addr()
	// firmware v1.12.0's LS file info
	sim.Version, sim.LSFileInfo = "1.12.0", true

	// the simulated SNES: each frame rewrites the data, then bumps the counter
	sim.SetCounter(0xF50000)
	stop := make(chan struct{})
	framesDone := make(chan struct{})
	frame := 0
	go func() {
		defer close(framesDone)
		sim.Run(stop, func(mem []byte) {
			frame++
			for i := range simDataLen {
				mem[0xF50100+i] = byte(frame) + byte(i)
			}
		})
	}()

	devconfig.Set(devconfig.Map{"fxpaktcp_hosts": sim.Addr()})
	fxpakpro.TCPDriverInit()
	if os.Getenv("SNI_FXPAK_HW") != "" {
		// the USB serial driver too, for TestHW
		fxpakpro.DriverInit()
	}

	srv := grpc.NewServer()
	sni.RegisterDevicesServer(srv, &DevicesService{})
	sni.RegisterDeviceMemoryServer(srv, &DeviceMemoryService{})
	sni.RegisterDeviceInfoServer(srv, &DeviceInfoService{})
	sni.RegisterDeviceFilesystemServer(srv, &DeviceFilesystem{})
	sni.RegisterDeviceMemoryWatchServer(srv, &DeviceMemoryWatchService{})
	sni.RegisterDeviceSRAMServer(srv, &DeviceSRAMService{})
	sni.RegisterDeviceFilesystemExtServer(srv, &DeviceFilesystemExtService{})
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
	close(stop)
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

func TestExt_listed(t *testing.T) {
	rsp, err := sni.NewDevicesClient(conn).ListDevices(context.Background(), &sni.DevicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rsp.Devices {
		if d.Uri == simURI {
			for _, c := range []sni.DeviceCapability{sni.DeviceCapability_WatchMemory, sni.DeviceCapability_SRAMControl,
				sni.DeviceCapability_StatFile, sni.DeviceCapability_StatFileFreeSpace, sni.DeviceCapability_MoveFile,
				sni.DeviceCapability_SetFileInfo, sni.DeviceCapability_TruncateFile, sni.DeviceCapability_FileCRC32,
				sni.DeviceCapability_FileCRC32Length, sni.DeviceCapability_ReadFile, sni.DeviceCapability_ReadFileLength,
				sni.DeviceCapability_WriteFile, sni.DeviceCapability_ReadDirectoryFileSize,
				sni.DeviceCapability_ReadDirectoryFileDate, sni.DeviceCapability_ReadDirectoryFileTime,
				sni.DeviceCapability_ReadDirectoryFileAttributes} {
				if !slices.Contains(d.Capabilities, c) {
					t.Fatalf("%s lacks %v: %v", d.Uri, c, d.Capabilities)
				}
			}
			return
		}
	}
	t.Fatalf("%s not in %v", simURI, rsp.Devices)
}

func TestReadDirectory_fileInfo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sim.WriteFile("/lsinfo/a.bin", make([]byte, 12345)); err != nil {
		t.Fatal(err)
	}
	if err := sim.WriteFile("/lsinfo/sub/b.bin", nil); err != nil {
		t.Fatal(err)
	}
	rsp, err := sni.NewDeviceFilesystemClient(conn).ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: simURI, Path: "/lsinfo"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rsp.Entries) != 2 {
		t.Fatalf("entries %v", rsp.Entries)
	}
	for _, e := range rsp.Entries {
		if e.Size == nil || e.FatDate == nil || e.FatTime == nil || e.FatAttributes == nil {
			t.Fatalf("%q: missing fields: %v", e.Name, e)
		}
		fdate, ftime, attr, _ := sim.Stat("/lsinfo/" + e.Name)
		if e.GetFatDate() != uint32(fdate) || e.GetFatTime() != uint32(ftime) || e.GetFatAttributes() != uint32(attr) {
			t.Errorf("%q: date/time/attr %v, want %04x/%04x/%02x", e.Name, e, fdate, ftime, attr)
		}
		switch e.Name {
		case "a.bin":
			if e.Type != sni.DirEntryType_File || e.GetSize() != 12345 {
				t.Errorf("a.bin: %v", e)
			}
		case "sub":
			if e.Type != sni.DirEntryType_Directory || e.GetSize() != 0 || e.GetFatAttributes()&0x10 == 0 {
				t.Errorf("sub: %v", e)
			}
		default:
			t.Errorf("unexpected entry %v", e)
		}
	}
}

func TestExt_WatchInfo(t *testing.T) {
	info, err := sni.NewDeviceMemoryWatchClient(conn).WatchInfo(context.Background(), &sni.WatchInfoRequest{Uri: simURI})
	if err != nil {
		t.Fatal(err)
	}
	if info.MaxWatchers != fxpaksim.MaxWatchers || info.MaxRegions != fxpaksim.MaxRegions || info.FrameBudget == 0 {
		t.Fatalf("WatchInfo = %v", info)
	}
}

// watch collects n events of a WatchMemory stream.
func watch(t *testing.T, req *sni.WatchMemoryRequest, n int) (events []*sni.WatchMemoryResponse) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	for len(events) < n {
		rsp, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, rsp)
	}
	return
}

func TestExt_WatchMemory(t *testing.T) {
	for _, bits := range []uint32{0, 1, 2} {
		req := &sni.WatchMemoryRequest{
			Uri:                  simURI,
			CounterAddress:       simCounter,
			CounterAddressSpace:  sni.AddressSpace_SnesABus,
			CounterMemoryMapping: sni.MemoryMapping_LoROM,
			CounterBits:          bits,
			CounterPhase:         bits & 1,
			Reads:                []*sni.ReadMemoryRequest{wram(simData, simDataLen), wram(simCounter, 1)},
		}
		start := time.Now()
		events := watch(t, req, 20)
		fps := float64(len(events)-1) / time.Since(start).Seconds() * float64(int(1)<<bits)
		var skipped uint32
		for i, e := range events {
			if len(e.Responses) != 2 || len(e.Responses[0].Data) != simDataLen {
				t.Fatalf("event %d: %v", i, e)
			}
			c := uint8(e.Counter)
			if c&(1<<bits-1) != uint8(bits&1) || e.Responses[1].Data[0] != c {
				t.Fatalf("bits %d event %d: counter %d, read %d", bits, i, c, e.Responses[1].Data[0])
			}
			skipped += e.Skipped
		}
		t.Logf("bits %d: %.1f fps of frames covered, %d skipped", bits, fps, skipped)
		if skipped > 1 {
			t.Fatalf("bits %d: %d skipped", bits, skipped)
		}
	}

	// two clients on one counter share a watcher; reads go on alongside
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := &sni.WatchMemoryRequest{Uri: simURI, CounterAddress: simCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM, Reads: []*sni.ReadMemoryRequest{wram(simData, 16)}}
	a, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Recv(); err != nil {
		t.Fatal(err)
	}
	b := watch(t, &sni.WatchMemoryRequest{Uri: simURI, CounterAddress: simCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM, Reads: []*sni.ReadMemoryRequest{wram(simData+8, 16)}}, 5)
	if _, counters, _ := sim.WatchSession(); len(counters) != 1 {
		t.Fatalf("%d watchers for one counter", len(counters))
	}
	if len(b[4].Responses[0].Data) != 16 {
		t.Fatal("b's data")
	}
	mem := sni.NewDeviceMemoryClient(conn)
	for i := 0; i < 20; i++ {
		if _, err = mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: simURI, Requests: []*sni.ReadMemoryRequest{wram(simData, 300)}}); err != nil {
			t.Fatal(err)
		}
		if _, err = a.Recv(); err != nil {
			t.Fatal(err)
		}
	}

	stream, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, &sni.WatchMemoryRequest{Uri: simURI, CounterBits: 9})
	if err != nil {
		t.Fatal(err)
	}
	_, err = stream.Recv()
	wantStatus(t, "WatchMemory with counterBits 9", err, codes.InvalidArgument)
}

func TestExt_SRAM(t *testing.T) {
	c := sni.NewDeviceSRAMClient(conn)
	ctx := context.Background()
	rsp, err := c.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: simURI, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveDisable})
	if err != nil || rsp.SramAutoSaveEnabled || !rsp.SramAutoSaveOverridden {
		t.Fatalf("%v %v", rsp, err)
	}
	if _, err = c.SyncSRAM(ctx, &sni.SyncSRAMRequest{Uri: simURI}); err != nil {
		t.Fatal(err)
	}
	sim.SetSRAM(false)
	_, err = c.SyncSRAM(ctx, &sni.SyncSRAMRequest{Uri: simURI})
	wantStatus(t, "SyncSRAM without SRAM", err, codes.FailedPrecondition)
	sim.SetSRAM(true)
	rsp, err = c.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: simURI, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveFollowConfig})
	if err != nil || !rsp.SramAutoSaveEnabled || rsp.SramAutoSaveOverridden {
		t.Fatalf("%v %v", rsp, err)
	}
}

// filesRun numbers TestExt_files runs, which share the simulator's card.
var filesRun int

func TestExt_files(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fs := sni.NewDeviceFilesystemExtClient(conn)
	filesRun++
	dir := fmt.Sprintf("/ext%d", filesRun)
	if _, err := sni.NewDeviceFilesystemClient(conn).MakeDirectory(ctx, &sni.MakeDirectoryRequest{Uri: simURI, Path: dir}); err != nil {
		t.Fatal(err)
	}

	data := make([]byte, 300_000)
	for i := range data {
		data[i] = byte(i * 13)
	}
	// write in pieces, with a watch running all along
	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	ws, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(wctx, &sni.WatchMemoryRequest{Uri: simURI, CounterAddress: simCounter,
		CounterAddressSpace: sni.AddressSpace_SnesABus, CounterMemoryMapping: sni.MemoryMapping_LoROM, Reads: []*sni.ReadMemoryRequest{wram(simData, 64)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ws.Recv(); err != nil {
		t.Fatal(err)
	}

	w, err := fs.WriteFile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const piece = 70_000
	for off := 0; off < len(data); off += piece {
		req := &sni.WriteFileRequest{Data: data[off:min(off+piece, len(data))]}
		if off == 0 {
			req.Uri, req.Path, req.Size, req.Truncate, req.Atomic, req.Verify = simURI, dir+"/rom.sfc", uint32(len(data)), true, true, true
		}
		if err = w.Send(req); err != nil {
			t.Fatal(err)
		}
	}
	var last *sni.WriteFileResponse
	for {
		rsp, err := w.Recv()
		if err != nil {
			t.Fatal(err)
		}
		last = rsp
		if rsp.Done {
			break
		}
	}
	if !last.Verified || last.Crc32 != crc32.ChecksumIEEE(data) || last.Written != uint32(len(data)) {
		t.Fatalf("%v", last)
	}
	_ = w.CloseSend()
	if got, _ := sim.ReadFile(dir + "/rom.sfc"); !bytes.Equal(got, data) {
		t.Fatal("contents differ")
	}

	// the watch carried on
	for i := 0; i < 3; i++ {
		if _, err = ws.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	wcancel()

	st, err := fs.StatFile(ctx, &sni.StatFileRequest{Uri: simURI, Path: dir + "/rom.sfc", FreeSpace: true})
	if err != nil || st.Size != uint32(len(data)) || st.TotalClusters == 0 {
		t.Fatalf("%v %v", st, err)
	}
	crc, err := fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: simURI, Files: []*sni.FileCRC32File{
		{Path: dir + "/rom.sfc", Offset: 1000, Length: 100_000}, {Path: dir + "/rom.sfc"}, {Path: dir + "/nope"}}})
	if err != nil || len(crc.Results) != 3 {
		t.Fatalf("%v %v", crc, err)
	}
	if r := crc.Results[0]; r.Status != sni.FileCRC32Status_FileCRC32StatusOK || r.Crc32 != crc32.ChecksumIEEE(data[1000:101_000]) ||
		r.Offset != 1000 || r.Length != 100_000 || r.Size != uint32(len(data)) || r.Path != dir+"/rom.sfc" {
		t.Fatalf("%v", r)
	}
	if r := crc.Results[1]; r.Crc32 != crc32.ChecksumIEEE(data) || r.Length != uint32(len(data)) {
		t.Fatalf("%v", r)
	}
	if r := crc.Results[2]; r.Status != sni.FileCRC32Status_FileCRC32StatusNotFound {
		t.Fatalf("%v", r)
	}
	// the simulator, like this firmware, has no quick keys
	_, err = fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: simURI, Mode: sni.FileCRC32Mode_FileCRC32ModeKey, Files: []*sni.FileCRC32File{{Path: dir + "/rom.sfc"}}})
	wantStatus(t, "FileCRC32 key mode", err, codes.Unimplemented)

	rs, err := fs.ReadFile(ctx, &sni.ReadFileRequest{Uri: simURI, Path: dir + "/rom.sfc", Offset: 5, Length: 100_000})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	var size uint32
	for {
		rsp, err := rs.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 {
			size = rsp.Size
		}
		if rsp.Offset != 5+uint32(len(got)) {
			t.Fatalf("offset %d after %d bytes", rsp.Offset, len(got))
		}
		got = append(got, rsp.Data...)
	}
	if size != 100_000 || !bytes.Equal(got, data[5:100_005]) {
		t.Fatalf("read %d bytes, size %d", len(got), size)
	}

	if _, err = fs.TruncateFile(ctx, &sni.TruncateFileRequest{Uri: simURI, Path: dir + "/rom.sfc", Size: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err = fs.SetFileInfo(ctx, &sni.SetFileInfoRequest{Uri: simURI, Path: dir + "/rom.sfc", SetTime: true, FatDate: 0x5A21, FatTime: 0x1234}); err != nil {
		t.Fatal(err)
	}
	if _, err = fs.MoveFile(ctx, &sni.MoveFileRequest{Uri: simURI, Path: dir + "/rom.sfc", NewPath: dir + ".sfc"}); err != nil {
		t.Fatal(err)
	}
	_, err = fs.StatFile(ctx, &sni.StatFileRequest{Uri: simURI, Path: dir + "/rom.sfc"})
	wantStatus(t, "StatFile of a moved file", err, codes.NotFound)
	if fdate, ftime, _, ok := sim.Stat(dir + ".sfc"); !ok || fdate != 0x5A21 || ftime != 0x1234 {
		t.Fatalf("%04x %04x %v", fdate, ftime, ok)
	}
	// a range past the end stops there; an offset past it is a read error
	crc, err = fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: simURI, Files: []*sni.FileCRC32File{
		{Path: dir + ".sfc", Offset: 5, Length: 10}, {Path: dir + ".sfc", Offset: 11}}})
	if err != nil || crc.Results[0].Length != 5 || crc.Results[0].Crc32 != crc32.ChecksumIEEE(data[5:10]) ||
		crc.Results[1].Status != sni.FileCRC32Status_FileCRC32StatusReadError {
		t.Fatalf("%v %v", crc, err)
	}
}
