package grpcimpl

// TestHW_stock runs SNI against a real FX Pak Pro on USB with stock firmware,
// without the USB protocol extensions (upstream v1.11.2 or v1.12.0): skipped
// unless SNI_FXPAK_HW_STOCK is set (SNI_FXPAK_HW must be set too, for the
// serial driver). The extension services must answer Unimplemented and leave
// the device usable; the legacy services must work. Runs from the menu or in
// a game. Files go to a new folder in the root of the card, removed again
// afterwards.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
)

func TestHW_stock(t *testing.T) {
	if os.Getenv("SNI_FXPAK_HW_STOCK") == "" || os.Getenv("SNI_FXPAK_HW") == "" {
		t.Skip("SNI_FXPAK_HW and SNI_FXPAK_HW_STOCK are not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	devs := sni.NewDevicesClient(conn)
	rsp, err := devs.ListDevices(ctx, &sni.DevicesRequest{Kinds: []string{"fxpakpro"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rsp.Devices) == 0 {
		t.Fatal("no FX Pak Pro found")
	}
	uri := rsp.Devices[0].Uri
	t.Logf("device %s", uri)

	// open the device; afterwards the capabilities say what its firmware has
	mem := sni.NewDeviceMemoryClient(conn)
	start := time.Now()
	if _, err = mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{wram(0x7E0000, 16)}}); err != nil {
		t.Fatal(err)
	}
	t.Logf("first read (opens the device) %v", time.Since(start))
	info, err := sni.NewDeviceInfoClient(conn).FetchFields(ctx, &sni.FieldsRequest{Uri: uri,
		Fields: []sni.Field{sni.Field_DeviceName, sni.Field_DeviceVersion, sni.Field_RomFileName}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fields %v", info.Values)
	v112 := len(info.Values) > 1 && info.Values[1] >= "1.12"
	if rsp, err = devs.ListDevices(ctx, &sni.DevicesRequest{Kinds: []string{"fxpakpro"}}); err != nil {
		t.Fatal(err)
	}
	caps := rsp.Devices[0].Capabilities
	t.Logf("capabilities %v", caps)
	for _, c := range []sni.DeviceCapability{sni.DeviceCapability_WatchMemory, sni.DeviceCapability_SRAMControl,
		sni.DeviceCapability_StatFile, sni.DeviceCapability_StatFileFreeSpace, sni.DeviceCapability_MoveFile,
		sni.DeviceCapability_SetFileInfo, sni.DeviceCapability_TruncateFile, sni.DeviceCapability_FileCRC32,
		sni.DeviceCapability_FileCRC32Length, sni.DeviceCapability_FileCRC32Key, sni.DeviceCapability_ReadFile,
		sni.DeviceCapability_ReadFileLength, sni.DeviceCapability_WriteFile} {
		if slices.Contains(caps, c) {
			t.Errorf("reports %v", c)
		}
	}
	for _, c := range []sni.DeviceCapability{sni.DeviceCapability_ReadDirectoryFileSize,
		sni.DeviceCapability_ReadDirectoryFileDate, sni.DeviceCapability_ReadDirectoryFileTime,
		sni.DeviceCapability_ReadDirectoryFileAttributes} {
		if slices.Contains(caps, c) != v112 {
			t.Errorf("%v reported %v, want %v", c, !v112, v112)
		}
	}
	for _, c := range []sni.DeviceCapability{sni.DeviceCapability_ReadMemory, sni.DeviceCapability_WriteMemory,
		sni.DeviceCapability_ReadDirectory, sni.DeviceCapability_MakeDirectory, sni.DeviceCapability_RemoveFile,
		sni.DeviceCapability_RenameFile, sni.DeviceCapability_PutFile, sni.DeviceCapability_GetFile,
		sni.DeviceCapability_BootFile, sni.DeviceCapability_ResetSystem} {
		if !slices.Contains(caps, c) {
			t.Errorf("lacks %v", c)
		}
	}

	// the extension services answer Unimplemented
	wc := sni.NewDeviceMemoryWatchClient(conn)
	_, err = wc.WatchInfo(ctx, &sni.WatchInfoRequest{Uri: uri})
	wantStatus(t, "WatchInfo", err, codes.Unimplemented)
	ws, err := wc.WatchMemory(ctx, hwWatchReq(uri, 0, 0, wram(0x7E0000, 16)))
	if err == nil {
		_, err = ws.Recv()
	}
	wantStatus(t, "WatchMemory", err, codes.Unimplemented)
	sram := sni.NewDeviceSRAMClient(conn)
	_, err = sram.SetSRAMAutoSave(ctx, &sni.SetSRAMAutoSaveRequest{Uri: uri, Mode: sni.SRAMAutoSaveMode_SRAMAutoSaveDisable})
	wantStatus(t, "SetSRAMAutoSave", err, codes.Unimplemented)
	_, err = sram.SyncSRAM(ctx, &sni.SyncSRAMRequest{Uri: uri})
	wantStatus(t, "SyncSRAM", err, codes.Unimplemented)
	fx := sni.NewDeviceFilesystemExtClient(conn)
	_, err = fx.StatFile(ctx, &sni.StatFileRequest{Uri: uri, Path: "/sd2snes"})
	wantStatus(t, "StatFile", err, codes.Unimplemented)
	_, err = fx.MoveFile(ctx, &sni.MoveFileRequest{Uri: uri, Path: "/a", NewPath: "/b"})
	wantStatus(t, "MoveFile", err, codes.Unimplemented)
	_, err = fx.TruncateFile(ctx, &sni.TruncateFileRequest{Uri: uri, Path: "/a"})
	wantStatus(t, "TruncateFile", err, codes.Unimplemented)
	_, err = fx.SetFileInfo(ctx, &sni.SetFileInfoRequest{Uri: uri, Path: "/a", SetTime: true})
	wantStatus(t, "SetFileInfo", err, codes.Unimplemented)
	_, err = fx.FileCRC32(ctx, &sni.FileCRC32Request{Uri: uri, Files: []*sni.FileCRC32File{{Path: "/a"}}})
	wantStatus(t, "FileCRC32", err, codes.Unimplemented)
	rs, err := fx.ReadFile(ctx, &sni.ReadFileRequest{Uri: uri, Path: "/a"})
	if err == nil {
		_, err = rs.Recv()
	}
	wantStatus(t, "ReadFile", err, codes.Unimplemented)
	w, err := fx.WriteFile(ctx)
	if err == nil {
		if err = w.Send(&sni.WriteFileRequest{Uri: uri, Path: "/a", Size: 1, Data: []byte{0}}); err == nil {
			_, err = w.Recv()
		}
	}
	wantStatus(t, "WriteFile", err, codes.Unimplemented)

	// legacy memory, still working
	var rtt []time.Duration
	for i := 0; i < 60; i++ {
		start := time.Now()
		if _, err = mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{
			wram(0x7E0000, 300), wram(0x7E1000, 64)}}); err != nil {
			t.Fatal(err)
		}
		rtt = append(rtt, time.Since(start))
	}
	slices.Sort(rtt)
	t.Logf("MultiRead 2 regions: median %v, max %v", rtt[len(rtt)/2], rtt[len(rtt)-1])

	// legacy files
	fs := sni.NewDeviceFilesystemClient(conn)
	dir := fmt.Sprintf("/sni-stock-test-%d", time.Now().Unix())
	if _, err = fs.MakeDirectory(ctx, &sni.MakeDirectoryRequest{Uri: uri, Path: dir}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx := context.Background()
		for _, p := range []string{dir + "/a.sfc", dir + "/b.sfc", dir} {
			_, _ = fs.RemoveFile(ctx, &sni.RemoveFileRequest{Uri: uri, Path: p})
		}
		ls, err := fs.ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: uri, Path: "/"})
		if err != nil {
			t.Errorf("ls /: %v", err)
			return
		}
		for _, e := range ls.Entries {
			if "/"+e.Name == dir {
				t.Errorf("%s was not removed", dir)
			}
		}
	}()
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i*13 + i>>9)
	}
	start = time.Now()
	if _, err = fs.PutFile(ctx, &sni.PutFileRequest{Uri: uri, Path: dir + "/a.sfc", Data: data}); err != nil {
		t.Fatal(err)
	}
	el := time.Since(start)
	t.Logf("PutFile 1 MiB: %v (%.0f KB/s)", el, float64(len(data))/el.Seconds()/1000)
	if _, err = fs.RenameFile(ctx, &sni.RenameFileRequest{Uri: uri, Path: dir + "/a.sfc", NewFilename: "b.sfc"}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	g, err := fs.GetFile(ctx, &sni.GetFileRequest{Uri: uri, Path: dir + "/b.sfc"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GetFile 1 MiB: %v", time.Since(start))
	if !bytes.Equal(g.Data, data) {
		t.Fatalf("GetFile: %d bytes, contents differ", len(g.Data))
	}
	ls, err := fs.ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: uri, Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range ls.Entries {
		if e.Name != "b.sfc" {
			continue
		}
		found = true
		if v112 != (e.Size != nil && e.FatDate != nil && e.FatTime != nil && e.FatAttributes != nil) {
			t.Errorf("entry %v (v1.12 %v)", e, v112)
		}
		if e.Size != nil && *e.Size != uint32(len(data)) {
			t.Errorf("size %d", *e.Size)
		}
	}
	if !found {
		t.Fatalf("b.sfc not listed: %v", ls.Entries)
	}
	if _, err = fs.RemoveFile(ctx, &sni.RemoveFileRequest{Uri: uri, Path: dir + "/b.sfc"}); err != nil {
		t.Fatal(err)
	}
	if _, err = mem.MultiRead(ctx, &sni.MultiReadMemoryRequest{Uri: uri, Requests: []*sni.ReadMemoryRequest{wram(0x7E0000, 16)}}); err != nil {
		t.Fatal(err)
	}
}
