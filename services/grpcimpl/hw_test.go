package grpcimpl

// TestHW runs the DeviceMemoryWatch, DeviceSRAM and DeviceFilesystemExt
// services end to end against a real FX Pak Pro on USB: skipped unless
// SNI_FXPAK_HW is set. The console must run ALTTP (US), whose frame counter
// is WRAM $7E:001A. WRAM $7F:7F00 is overwritten and restored. Files go to a
// new folder in the root of the card, removed again afterwards; the card's
// auto-save setting is left as config.yml has it.

import (
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
)

const (
	hwCounter = 0x7E001A
	hwScratch = 0x7F7F00
)

func hwWatchReq(uri string, bits, phase uint32, reads ...*sni.ReadMemoryRequest) *sni.WatchMemoryRequest {
	return &sni.WatchMemoryRequest{Uri: uri, CounterAddress: hwCounter, CounterAddressSpace: sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM, CounterBits: bits, CounterPhase: phase, Reads: reads}
}

func TestHW(t *testing.T) {
	if os.Getenv("SNI_FXPAK_HW") == "" {
		t.Skip("SNI_FXPAK_HW is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// find the device; capabilities show the extensions once it has been opened
	devs := sni.NewDevicesClient(conn)
	var uri string
	rsp, err := devs.ListDevices(ctx, &sni.DevicesRequest{Kinds: []string{"fxpakpro"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rsp.Devices) == 0 {
		t.Fatal("no FX Pak Pro found")
	}
	uri = rsp.Devices[0].Uri
	t.Logf("device %s", uri)

	wc := sni.NewDeviceMemoryWatchClient(conn)
	info, err := wc.WatchInfo(ctx, &sni.WatchInfoRequest{Uri: uri})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("WatchInfo %v", info)
	if info.MaxWatchers != 16 || info.MaxRegions != 256 || info.FrameBudget == 0 {
		t.Fatalf("WatchInfo = %v", info)
	}
	if rsp, err = devs.ListDevices(ctx, &sni.DevicesRequest{Kinds: []string{"fxpakpro"}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []sni.DeviceCapability{sni.DeviceCapability_WatchMemory, sni.DeviceCapability_SRAMControl,
		sni.DeviceCapability_StatFile, sni.DeviceCapability_StatFileFreeSpace, sni.DeviceCapability_MoveFile,
		sni.DeviceCapability_SetFileInfo, sni.DeviceCapability_TruncateFile, sni.DeviceCapability_FileCRC32,
		sni.DeviceCapability_FileCRC32Length, sni.DeviceCapability_ReadFile, sni.DeviceCapability_ReadFileLength,
		sni.DeviceCapability_WriteFile, sni.DeviceCapability_ReadDirectoryFileSize,
		sni.DeviceCapability_ReadDirectoryFileDate, sni.DeviceCapability_ReadDirectoryFileTime,
		sni.DeviceCapability_ReadDirectoryFileAttributes} {
		if !slices.Contains(rsp.Devices[0].Capabilities, c) {
			t.Fatalf("lacks %v: %v", c, rsp.Devices[0].Capabilities)
		}
	}

	t.Run("watch", func(t *testing.T) { hwWatch(t, uri) })
	t.Run("memory", func(t *testing.T) { hwMemory(t, uri) })
	t.Run("sram", func(t *testing.T) { hwSRAM(t, uri) })
	t.Run("files", func(t *testing.T) { hwFiles(t, uri) })
}

func hwWatch(t *testing.T, uri string) {
	for _, bits := range []uint32{0, 1, 2} {
		req := hwWatchReq(uri, bits, bits&1, wram(0x7E0000, 0x800), wram(hwCounter, 1))
		start := time.Now()
		events := watch(t, req, 30)
		fps := float64(len(events)-1) / time.Since(start).Seconds() * float64(int(1)<<bits)
		var skipped uint32
		for i, e := range events {
			if len(e.Responses) != 2 || len(e.Responses[0].Data) != 0x800 {
				t.Fatalf("event %d: %d responses", i, len(e.Responses))
			}
			c := uint8(e.Counter)
			if c&(1<<bits-1) != uint8(bits&1) || e.Responses[1].Data[0] != c || e.Responses[0].Data[0x1A] != c {
				t.Fatalf("bits %d event %d: counter %d, read %d", bits, i, c, e.Responses[1].Data[0])
			}
			if i > 0 && c != uint8(events[i-1].Counter)+1<<bits {
				t.Errorf("bits %d event %d: counter %d after %d", bits, i, c, events[i-1].Counter)
			}
			skipped += e.Skipped
		}
		t.Logf("bits %d: %.1f fps of frames covered, %d skipped", bits, fps, skipped)
		if skipped > 1 {
			t.Fatalf("bits %d: %d skipped", bits, skipped)
		}
	}

	// two clients on one counter share a watcher; reads go on alongside
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, hwWatchReq(uri, 0, 0, wram(0x7E0010, 16)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Recv(); err != nil {
		t.Fatal(err)
	}
	b := watch(t, hwWatchReq(uri, 0, 0, wram(0x7E0018, 16)), 5)
	if len(b[4].Responses[0].Data) != 16 || b[4].Responses[0].Data[2] != uint8(b[4].Counter) {
		t.Fatal("b's data")
	}
	mem := sni.NewDeviceMemoryClient(conn)
	var rtt []time.Duration
	for i := 0; i < 60; i++ {
		start := time.Now()
		r, err := mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{
			wram(0x7E0000, 300), {RequestAddress: 0x00FFC0, RequestAddressSpace: sni.AddressSpace_SnesABus, RequestMemoryMapping: sni.MemoryMapping_LoROM, Size: 21}}})
		if err != nil {
			t.Fatal(err)
		}
		rtt = append(rtt, time.Since(start))
		if got := string(r.Responses[1].Data); got != "THE LEGEND OF ZELDA  " {
			t.Fatalf("ROM title %q", got)
		}
		if _, err = a.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(rtt)
	t.Logf("MultiRead during a watch: median %v, max %v", rtt[len(rtt)/2], rtt[len(rtt)-1])

	stream, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, &sni.WatchMemoryRequest{Uri: uri, CounterBits: 9})
	if err != nil {
		t.Fatal(err)
	}
	_, err = stream.Recv()
	wantStatus(t, "WatchMemory with counterBits 9", err, codes.InvalidArgument)
}

func hwMemory(t *testing.T, uri string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mem := sni.NewDeviceMemoryClient(conn)
	orig, err := mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{wram(hwScratch, 16)}})
	if err != nil {
		t.Fatal(err)
	}
	write := func(data []byte) {
		t.Helper()
		_, err := mem.MultiWrite(context.Background(), &sni.MultiWriteMemoryRequest{Uri: uri, Requests: []*sni.WriteMemoryRequest{{
			RequestAddress: hwScratch, RequestAddressSpace: sni.AddressSpace_SnesABus, RequestMemoryMapping: sni.MemoryMapping_LoROM, Data: data}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	defer write(orig.Responses[0].Data)

	// a WRAM write (exec hook) while a watch session is open
	ws, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(ctx, hwWatchReq(uri, 0, 0, wram(hwScratch, 16)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ws.Recv(); err != nil {
		t.Fatal(err)
	}
	want := []byte("sni-hw-test-0123")
	start := time.Now()
	write(want)
	t.Logf("WRAM write during a watch: %v", time.Since(start))
	r, err := mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{wram(hwScratch, 16)}})
	if err != nil || !bytes.Equal(r.Responses[0].Data, want) {
		t.Fatalf("read back %q %v", r.Responses[0].Data, err)
	}
	// the watch sees it within a few frames
	for i := 0; ; i++ {
		e, err := ws.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(e.Responses[0].Data, want) {
			break
		}
		if i > 10 {
			t.Fatalf("watch still reads %q", e.Responses[0].Data)
		}
	}
}

func hwSRAM(t *testing.T, uri string) {
	c := sni.NewDeviceSRAMClient(conn)
	ctx := context.Background()
	rsp, err := c.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: uri, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveDisable})
	if err != nil || rsp.SramAutoSaveEnabled || !rsp.SramAutoSaveOverridden {
		t.Fatalf("%v %v", rsp, err)
	}
	start := time.Now()
	if _, err = c.SyncSRAM(ctx, &sni.SyncSRAMRequest{Uri: uri}); err != nil {
		t.Fatal(err)
	}
	t.Logf("SyncSRAM %v", time.Since(start))
	rsp, err = c.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: uri, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveFollowConfig})
	if err != nil || rsp.SramAutoSaveOverridden {
		t.Fatalf("%v %v", rsp, err)
	}
	t.Logf("auto-save per config: %v", rsp.SramAutoSaveEnabled)
}

func hwFiles(t *testing.T, uri string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fs := sni.NewDeviceFilesystemExtClient(conn)
	legacy := sni.NewDeviceFilesystemClient(conn)
	dir := fmt.Sprintf("/sni-hw-test-%d", time.Now().Unix())
	if _, err := legacy.MakeDirectory(ctx, &sni.MakeDirectoryRequest{Uri: uri, Path: dir}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx := context.Background()
		ls, err := legacy.ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: uri, Path: dir})
		if err == nil {
			for _, e := range ls.Entries {
				if e.Name != "." && e.Name != ".." {
					_, _ = legacy.RemoveFile(ctx, &sni.RemoveFileRequest{Uri: uri, Path: dir + "/" + e.Name})
				}
			}
		}
		if _, err = legacy.RemoveFile(ctx, &sni.RemoveFileRequest{Uri: uri, Path: dir}); err != nil {
			t.Errorf("remove %s: %v", dir, err)
		}
	}()

	// a 1 MiB ROM, written atomically and verified, with a watch running all along
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i*13 + i>>9)
	}
	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	ws, err := sni.NewDeviceMemoryWatchClient(conn).WatchMemory(wctx, hwWatchReq(uri, 0, 0, wram(0x7E0000, 64)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ws.Recv(); err != nil {
		t.Fatal(err)
	}
	// other opcodes close the watch session (spec 8.5), so the watch pauses
	// during the upload and resumes after it
	type ev struct {
		at      time.Time
		skipped uint32
	}
	events := make(chan ev, 10000)
	go func() {
		for {
			e, err := ws.Recv()
			if err != nil {
				close(events)
				return
			}
			events <- ev{time.Now(), e.Skipped}
		}
	}()

	start := time.Now()
	w, err := fs.WriteFile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const piece = 64 << 10
	for off := 0; off < len(data); off += piece {
		req := &sni.WriteFileRequest{Data: data[off:min(off+piece, len(data))]}
		if off == 0 {
			req.Uri, req.Path, req.Size, req.Truncate, req.Atomic, req.Verify = uri, dir+"/rom.sfc", uint32(len(data)), true, true, true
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
	_ = w.CloseSend()
	el := time.Since(start)
	if !last.Verified || last.Crc32 != crc32.ChecksumIEEE(data) || last.Written != uint32(len(data)) {
		t.Fatalf("%v", last)
	}
	t.Logf("WriteFile 1 MiB atomic+verified: %v (%.0f KB/s)", el, float64(len(data))/el.Seconds()/1000)
	end := start.Add(el)
	var during, after int
	var skipped uint32
	var resumed time.Duration
	timeout := time.After(5 * time.Second)
	for after < 10 {
		select {
		case e, ok := <-events:
			if !ok {
				t.Fatal("watch ended")
			}
			if e.at.Before(end) {
				during++
				continue
			}
			if after == 0 {
				resumed = e.at.Sub(end)
				skipped = e.skipped
			}
			after++
		case <-timeout:
			t.Fatalf("watch did not resume: %d events after the upload", after)
		}
	}
	wcancel()
	t.Logf("watch: %d events during the upload; first event %v after it, skipped %d", during, resumed, skipped)

	st, err := fs.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: dir + "/rom.sfc", FreeSpace: true})
	if err != nil || st.Size != uint32(len(data)) || st.TotalClusters == 0 {
		t.Fatalf("%v %v", st, err)
	}
	t.Logf("card: %d clusters of %d B, %d free", st.TotalClusters, st.ClusterBytes, st.FreeClusters)
	start = time.Now()
	crc, err := fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: uri, Files: []*sni.FileCRC32File{{Path: dir + "/rom.sfc"}}})
	if err != nil || crc.Results[0].Crc32 != crc32.ChecksumIEEE(data) || crc.Results[0].Length != uint32(len(data)) {
		t.Fatalf("%v %v", crc, err)
	}
	t.Logf("FileCRC32 of 1 MiB: %v", time.Since(start))
	crc, err = fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: uri, Files: []*sni.FileCRC32File{{Path: dir + "/rom.sfc", Offset: 1000, Length: 100_000}}})
	if err != nil || crc.Results[0].Crc32 != crc32.ChecksumIEEE(data[1000:101_000]) || crc.Results[0].Length != 100_000 {
		t.Fatalf("%v %v", crc, err)
	}

	start = time.Now()
	rs, err := fs.ReadFile(ctx, &sni.ReadFileRequest{Uri: uri, Path: dir + "/rom.sfc", Offset: 5, Length: 300_000})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for {
		rsp, err := rs.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if rsp.Offset != 5+uint32(len(got)) {
			t.Fatalf("offset %d after %d bytes", rsp.Offset, len(got))
		}
		got = append(got, rsp.Data...)
	}
	if !bytes.Equal(got, data[5:300_005]) {
		t.Fatalf("read %d bytes, contents differ", len(got))
	}
	t.Logf("ReadFile 300000 B: %v", time.Since(start))

	if _, err = fs.TruncateFile(ctx, &sni.TruncateFileRequest{Uri: uri, Path: dir + "/rom.sfc", Size: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err = fs.SetFileInfo(ctx, &sni.SetFileInfoRequest{Uri: uri, Path: dir + "/rom.sfc", SetTime: true, FatDate: 0x5A21, FatTime: 0x1234}); err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.PutFile(ctx, &sni.PutFileRequest{Uri: uri, Path: dir + "/b.sfc", Data: []byte("abc")}); err != nil {
		t.Fatal(err)
	}
	_, err = fs.MoveFile(ctx, &sni.MoveFileRequest{Uri: uri, Path: dir + "/rom.sfc", NewPath: dir + "/b.sfc"})
	wantStatus(t, "MoveFile onto an existing file", err, codes.AlreadyExists)
	if _, err = fs.MoveFile(ctx, &sni.MoveFileRequest{Uri: uri, Path: dir + "/rom.sfc", NewPath: dir + "/b.sfc", Replace: true}); err != nil {
		t.Fatal(err)
	}
	_, err = fs.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: dir + "/rom.sfc"})
	wantStatus(t, "StatFile of a moved file", err, codes.NotFound)
	st, err = fs.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: dir + "/b.sfc"})
	if err != nil || st.Size != 10 || st.FatDate != 0x5A21 || st.FatTime != 0x1234 {
		t.Fatalf("%v %v", st, err)
	}
	// ReadDirectory's file info (firmware v1.12.0 LS flags) agrees with StatFile
	if _, err = legacy.MakeDirectory(ctx, &sni.MakeDirectoryRequest{Uri: uri, Path: dir + "/sub"}); err != nil {
		t.Fatal(err)
	}
	ls, err := legacy.ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: uri, Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range ls.Entries {
		if e.Size == nil || e.FatDate == nil || e.FatTime == nil || e.FatAttributes == nil {
			t.Fatalf("ReadDirectory %q: file info missing: %v", e.Name, e)
		}
		est, err := fs.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: dir + "/" + e.Name})
		if err != nil {
			t.Fatal(err)
		}
		if e.GetSize() != est.Size || e.GetFatDate() != est.FatDate || e.GetFatTime() != est.FatTime ||
			e.GetFatAttributes() != est.FatAttributes {
			t.Fatalf("ReadDirectory %q = %v; StatFile %v", e.Name, e, est)
		}
		switch e.Name {
		case "b.sfc":
			seen++
			if e.Type != sni.DirEntryType_File || e.GetSize() != 10 {
				t.Fatalf("ReadDirectory b.sfc: %v", e)
			}
		case "sub":
			seen++
			if e.Type != sni.DirEntryType_Directory || e.GetFatAttributes()&0x10 == 0 {
				t.Fatalf("ReadDirectory sub: %v", e)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("ReadDirectory %s: %v", dir, ls.Entries)
	}
	crc, err = fs.FileCRC32(ctx, &sni.FileCRC32Request{Uri: uri, Files: []*sni.FileCRC32File{
		{Path: dir + "/b.sfc", Offset: 5, Length: 10}, {Path: dir + "/b.sfc", Offset: 11}, {Path: dir + "/nope"}}})
	if err != nil || crc.Results[0].Length != 5 || crc.Results[1].Status != sni.FileCRC32Status_FileCRC32StatusReadError ||
		crc.Results[2].Status != sni.FileCRC32Status_FileCRC32StatusNotFound {
		t.Fatalf("FileCRC32 past the end: %v %v", crc, err)
	}
	_, err = fs.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: dir + "/nope"})
	wantStatus(t, "StatFile of a missing file", err, codes.NotFound)
}
