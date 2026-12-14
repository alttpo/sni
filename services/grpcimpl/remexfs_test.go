package grpcimpl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
)

// End-to-end tests of DeviceRemexFilesystem, and of DeviceFilesystem on a
// Remex device, against remexsim's in-memory card (see remex_test.go).

func fsClient() sni.DeviceRemexFilesystemClient { return sni.NewDeviceRemexFilesystemClient(conn) }

func randomData(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// fsDir makes a fresh folder for one test and removes it afterwards.
func fsDir(t *testing.T) string {
	t.Helper()
	dir := "/" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	if sim.Exists(dir) {
		t.Fatalf("%s exists", dir)
	}
	if err := sim.MkdirAll(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeAll(t, dir) })
	return dir
}

func removeAll(t *testing.T, path string) {
	ctx := context.Background()
	st, err := fsClient().Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: path})
	if err != nil {
		return
	}
	if st.Entry.Attr&0x10 != 0 {
		for _, name := range listNames(t, path) {
			removeAll(t, path+"/"+name)
		}
	}
	if _, err := fsClient().Remove(ctx, &sni.RemexRemoveRequest{Uri: simURI, Path: path}); err != nil {
		t.Errorf("remove %s: %v", path, err)
	}
}

func listNames(t *testing.T, path string) (names []string) {
	t.Helper()
	stream, err := fsClient().ListDirectory(context.Background(), &sni.RemexListDirectoryRequest{Uri: simURI, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	for {
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatalf("list %s: %v", path, err)
		}
		for _, e := range rsp.Entries {
			names = append(names, e.Name)
		}
	}
}

// writeFile streams data to path in chunks of chunk bytes, collecting the
// progress responses.
func writeFile(ctx context.Context, first *sni.RemexWriteFileRequest, data []byte, chunk int) (progress []uint32, last *sni.RemexWriteFileResponse, err error) {
	stream, err := fsClient().WriteFile(ctx)
	if err != nil {
		return nil, nil, err
	}
	first.Uri = simURI
	first.Size = uint32(len(data))
	if err = stream.Send(first); err != nil {
		return nil, nil, err
	}
	sendErr := make(chan error, 1)
	go func() {
		for off := 0; off < len(data); off += chunk {
			if err := stream.Send(&sni.RemexWriteFileRequest{Data: data[off:min(off+chunk, len(data))]}); err != nil {
				sendErr <- err
				return
			}
		}
		// keep the request side open until done, as a client may
		sendErr <- nil
	}()
	for {
		rsp, err := stream.Recv()
		if err != nil {
			return progress, last, err
		}
		if rsp.Done {
			_ = stream.CloseSend()
			return progress, rsp, <-sendErr
		}
		progress = append(progress, rsp.Written)
	}
}

func readFile(ctx context.Context, path string, offset, length uint32) (size uint32, data []byte, responses int, err error) {
	stream, err := fsClient().ReadFile(ctx, &sni.RemexReadFileRequest{Uri: simURI, Path: path, Offset: offset, Length: length})
	if err != nil {
		return 0, nil, 0, err
	}
	for {
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return size, data, responses, nil
		}
		if err != nil {
			return size, data, responses, err
		}
		if responses == 0 {
			size = rsp.Size
		}
		if rsp.Offset != offset+uint32(len(data)) {
			return size, data, responses, fmt.Errorf("response offset %d; want %d", rsp.Offset, offset+uint32(len(data)))
		}
		data = append(data, rsp.Data...)
		responses++
	}
}

func waitNoHandles(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); sim.OpenHandles() != 0; {
		if time.Now().After(end) {
			t.Fatalf("%d handles still open", sim.OpenHandles())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDeviceRemexFilesystem_listed(t *testing.T) {
	rsp, err := sni.NewDevicesClient(conn).ListDevices(context.Background(), &sni.DevicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rsp.Devices {
		if d.Uri == simURI {
			for _, c := range []sni.DeviceCapability{sni.DeviceCapability_RemexFilesystem, sni.DeviceCapability_PutFile, sni.DeviceCapability_GetFile} {
				if !slices.Contains(d.Capabilities, c) {
					t.Errorf("%s lacks %v: %v", d.Uri, c, d.Capabilities)
				}
			}
			return
		}
	}
	t.Fatalf("%s not in %v", simURI, rsp.Devices)
}

func TestDeviceRemexFilesystem_FilesystemInfo(t *testing.T) {
	info, err := fsClient().FilesystemInfo(context.Background(), &sni.RemexFilesystemInfoRequest{Uri: simURI, FreeSpace: true})
	if err != nil {
		t.Fatal(err)
	}
	if info.MaxHandles != 8 || info.MaxFiles != 2 || info.MaxDirs != 2 || info.MaxPath != 255 || !info.CardMounted ||
		info.Msu1Active || info.ClusterBytes == 0 || info.FreeClusters == 0 || info.FreeClusters > info.TotalClusters {
		t.Fatalf("FilesystemInfo = %v", info)
	}
}

// TestDeviceRemexFilesystem_streams: a streamed write reports what the card
// has, in order, and ReadFile streams it back whole and in ranges.
func TestDeviceRemexFilesystem_streams(t *testing.T) {
	dir := fsDir(t)
	ctx := context.Background()
	data := randomData(300_000, 1)
	path := dir + "/Data.bin"

	progress, last, err := writeFile(ctx, &sni.RemexWriteFileRequest{Path: path, Mode: sni.RemexWriteMode_RemexWriteCreateNew, Verify: true}, data, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if !last.Done || last.Written != uint32(len(data)) || last.FileSize != uint32(len(data)) ||
		last.Crc32 != crc32.ChecksumIEEE(data) || !last.Verified {
		t.Errorf("last response = %v", last)
	}
	if len(progress) < len(data)/4096 || !slices.IsSorted(progress) || progress[len(progress)-1] != uint32(len(data)) {
		t.Errorf("%d progress responses, from %d to %d; want one per 4 KiB written, rising to %d",
			len(progress), progress[0], progress[len(progress)-1], len(data))
	}
	if got, _ := sim.ReadFile(path); !bytes.Equal(got, data) {
		t.Fatalf("the card holds %d bytes, not the data", len(got))
	}

	size, got, n, err := readFile(ctx, strings.ToUpper(path), 0, 0)
	if err != nil || size != uint32(len(data)) || !bytes.Equal(got, data) {
		t.Fatalf("ReadFile = size %d, %d bytes, %v", size, len(got), err)
	}
	if n < len(data)/readFileChunk {
		t.Errorf("%d responses; want chunks of at most %d bytes", n, readFileChunk)
	}
	for _, r := range [][2]uint32{{1, 1}, {4095, 4098}, {299_990, 0}, {299_990, 100}, {300_000, 0}, {400_000, 5}} {
		size, got, _, err := readFile(ctx, path, r[0], r[1])
		end := uint32(len(data))
		if r[1] != 0 {
			end = min(end, r[0]+r[1])
		}
		want := data[min(r[0], end):end]
		if err != nil || size != uint32(len(data)) || !bytes.Equal(got, want) {
			t.Errorf("ReadFile(%d, %d) = size %d, %d bytes, %v; want %d bytes", r[0], r[1], size, len(got), err, len(want))
		}
	}

	// an empty file gets one response, with the size
	if _, _, err = writeFile(ctx, &sni.RemexWriteFileRequest{Path: dir + "/empty", Mode: sni.RemexWriteMode_RemexWriteCreateNew}, nil, 1); err != nil {
		t.Fatal(err)
	}
	if size, got, n, err := readFile(ctx, dir+"/empty", 0, 0); err != nil || size != 0 || len(got) != 0 || n != 1 {
		t.Errorf("ReadFile of an empty file = size %d, %d bytes, %d responses, %v", size, len(got), n, err)
	}

	// write into the middle, then append
	if _, _, err = writeFile(ctx, &sni.RemexWriteFileRequest{Path: path, Mode: sni.RemexWriteMode_RemexWriteOpenExisting, Offset: 1000}, []byte("middle"), 4); err != nil {
		t.Fatal(err)
	}
	if _, last, err = writeFile(ctx, &sni.RemexWriteFileRequest{Path: path, Mode: sni.RemexWriteMode_RemexWriteOpenOrCreate, Offset: uint32(len(data))}, []byte("end"), 4); err != nil {
		t.Fatal(err)
	}
	want := append(slices.Concat(data[:1000], []byte("middle"), data[1006:]), "end"...)
	if got, _ := sim.ReadFile(path); !bytes.Equal(got, want) || last.FileSize != uint32(len(want)) {
		t.Errorf("after writing into the file: %d bytes, size %d", len(got), last.FileSize)
	}

	crc, err := fsClient().FileCRC32(ctx, &sni.RemexFileCRC32Request{Uri: simURI, Path: path, Offset: 10, Length: 200_000})
	if err != nil || crc.Crc32 != crc32.ChecksumIEEE(want[10:200_010]) || crc.Length != 200_000 {
		t.Errorf("FileCRC32 = %v, %v", crc, err)
	}
	crc, err = fsClient().FileCRC32(ctx, &sni.RemexFileCRC32Request{Uri: simURI, Path: path})
	if err != nil || crc.Crc32 != crc32.ChecksumIEEE(want) || crc.Length != uint32(len(want)) {
		t.Errorf("FileCRC32 of the whole file = %v, %v", crc, err)
	}
	_, err = fsClient().FileCRC32(ctx, &sni.RemexFileCRC32Request{Uri: simURI, Path: path, Offset: uint32(len(want)), Length: 1})
	wantStatus(t, "FileCRC32 past the end", err, codes.OutOfRange)

	if _, err = fsClient().TruncateFile(ctx, &sni.RemexTruncateFileRequest{Uri: simURI, Path: path, Size: 1234}); err != nil {
		t.Fatal(err)
	}
	if got, _ := sim.ReadFile(path); !bytes.Equal(got, want[:1234]) {
		t.Errorf("after TruncateFile: %d bytes", len(got))
	}
	waitNoHandles(t)
}

// TestDeviceRemexFilesystem_atomic: an atomic write never shows a partial file,
// and replaces the old one only once complete.
func TestDeviceRemexFilesystem_atomic(t *testing.T) {
	dir := fsDir(t)
	ctx := context.Background()
	path := dir + "/rom.sfc"
	old := randomData(5000, 2)
	if err := sim.WriteFile(path, old); err != nil {
		t.Fatal(err)
	}
	data := randomData(100_000, 3)
	_, last, err := writeFile(ctx, &sni.RemexWriteFileRequest{Path: path, Mode: sni.RemexWriteMode_RemexWriteTruncate, Atomic: true, Verify: true}, data, 8192)
	if err != nil || !last.Verified {
		t.Fatalf("atomic write = %v, %v", last, err)
	}
	if got, _ := sim.ReadFile(path); !bytes.Equal(got, data) {
		t.Errorf("the file was not replaced")
	}
	if names := listNames(t, dir); !slices.Equal(names, []string{"rom.sfc"}) {
		t.Errorf("folder holds %v", names)
	}

	_, _, err = writeFile(ctx, &sni.RemexWriteFileRequest{Path: dir + "/x", Mode: sni.RemexWriteMode_RemexWriteOpenExisting, Atomic: true}, data, 8192)
	wantStatus(t, "atomic write with mode OpenExisting", err, codes.InvalidArgument)
}

// TestDeviceRemexFilesystem_writeCut: cancelling a write, or ending the request
// stream early, closes the file and removes an atomic write's temporary file.
func TestDeviceRemexFilesystem_writeCut(t *testing.T) {
	dir := fsDir(t)
	path := dir + "/kept.bin"
	old := randomData(3000, 4)
	if err := sim.WriteFile(path, old); err != nil {
		t.Fatal(err)
	}

	for _, cut := range []string{"cancel", "short"} {
		t.Run(cut, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stream, err := fsClient().WriteFile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			err = stream.Send(&sni.RemexWriteFileRequest{Uri: simURI, Path: path, Mode: sni.RemexWriteMode_RemexWriteTruncate,
				Size: 1 << 20, Atomic: true, Data: randomData(50_000, 5)})
			if err != nil {
				t.Fatal(err)
			}
			// wait until some of it is on the card
			if _, err = stream.Recv(); err != nil {
				t.Fatal(err)
			}
			if len(listNames(t, dir)) != 2 {
				t.Errorf("no temporary file while writing: %v", listNames(t, dir))
			}
			if cut == "cancel" {
				cancel()
			} else {
				_ = stream.CloseSend()
			}
			for err == nil {
				_, err = stream.Recv()
			}
			if cut == "cancel" {
				wantStatus(t, "Recv after cancel", err, codes.Canceled)
			} else {
				wantStatus(t, "Recv after a short request stream", err, codes.InvalidArgument)
			}
			waitNoHandles(t)
			for end := time.Now().Add(2 * time.Second); len(listNames(t, dir)) != 1 && time.Now().Before(end); {
				time.Sleep(10 * time.Millisecond)
			}
			if names := listNames(t, dir); !slices.Equal(names, []string{"kept.bin"}) {
				t.Errorf("folder holds %v", names)
			}
			if got, _ := sim.ReadFile(path); !bytes.Equal(got, old) {
				t.Errorf("the old file changed")
			}
		})
	}

	// more data than size
	_, _, err := writeFile(context.Background(), &sni.RemexWriteFileRequest{Path: dir + "/long", Mode: sni.RemexWriteMode_RemexWriteCreateNew,
		Data: []byte("abcdef")}, []byte("abc"), 3)
	wantStatus(t, "write of more than size", err, codes.InvalidArgument)
	waitNoHandles(t)
}

// TestDeviceRemexFilesystem_paths: folder and rename operations, and their
// errors.
func TestDeviceRemexFilesystem_paths(t *testing.T) {
	dir := fsDir(t)
	ctx := context.Background()
	fs := fsClient()

	_, err := fs.MakeDirectory(ctx, &sni.RemexMakeDirectoryRequest{Uri: simURI, Path: dir + "/a/b"})
	wantStatus(t, "MakeDirectory without parents", err, codes.NotFound)
	if _, err = fs.MakeDirectory(ctx, &sni.RemexMakeDirectoryRequest{Uri: simURI, Path: dir + "/a/b", Parents: true}); err != nil {
		t.Fatal(err)
	}
	_, err = fs.MakeDirectory(ctx, &sni.RemexMakeDirectoryRequest{Uri: simURI, Path: dir + "/A"})
	wantStatus(t, "MakeDirectory of an existing folder", err, codes.AlreadyExists)
	if _, err = fs.MakeDirectory(ctx, &sni.RemexMakeDirectoryRequest{Uri: simURI, Path: dir + "/A", ExistOk: true}); err != nil {
		t.Fatal(err)
	}

	_, err = fs.Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: dir + "/a:b"})
	wantStatus(t, "Stat of a bad path", err, codes.InvalidArgument)
	_, err = fs.Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: dir + "/missing"})
	wantStatus(t, "Stat of a missing file", err, codes.NotFound)
	st, err := fs.Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: strings.ToUpper(dir + "/a")})
	if err != nil || st.Entry.Name != "a" || st.Entry.Attr&0x10 == 0 {
		t.Errorf("Stat = %v, %v", st, err)
	}

	if err = sim.WriteFile(dir+"/a/f.txt", []byte("file")); err != nil {
		t.Fatal(err)
	}
	_, err = fs.Remove(ctx, &sni.RemexRemoveRequest{Uri: simURI, Path: dir + "/a"})
	wantStatus(t, "Remove of a non-empty folder", err, codes.FailedPrecondition)

	if _, err = fs.Rename(ctx, &sni.RemexRenameRequest{Uri: simURI, Path: dir + "/a/f.txt", NewPath: dir + "/a/b/G.txt"}); err != nil {
		t.Fatal(err)
	}
	if err = sim.WriteFile(dir+"/other.txt", []byte("other")); err != nil {
		t.Fatal(err)
	}
	_, err = fs.Rename(ctx, &sni.RemexRenameRequest{Uri: simURI, Path: dir + "/other.txt", NewPath: dir + "/a/b/g.txt"})
	wantStatus(t, "Rename onto a file", err, codes.AlreadyExists)
	if _, err = fs.Rename(ctx, &sni.RemexRenameRequest{Uri: simURI, Path: dir + "/other.txt", NewPath: dir + "/a/b/g.txt", Replace: true}); err != nil {
		t.Fatal(err)
	}
	if got, _ := sim.ReadFile(dir + "/a/b/G.txt"); string(got) != "other" {
		t.Errorf("after Rename with replace: %q", got)
	}

	fdate, ftime := uint32(2020-1980)<<9|5<<5|6, uint32(7<<11|8<<5|9)
	_, err = fs.SetFileInfo(ctx, &sni.RemexSetFileInfoRequest{Uri: simURI, Path: dir + "/a/b/g.txt", SetTime: true, Fdate: fdate, Ftime: ftime, Attr: 1, AttrMask: 1})
	if err != nil {
		t.Fatal(err)
	}
	st, err = fs.Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: dir + "/a/b/g.txt"})
	if err != nil || st.Entry.Fdate != fdate || st.Entry.Ftime != ftime || st.Entry.Attr&1 == 0 || st.Entry.Size != 5 {
		t.Errorf("Stat after SetFileInfo = %v, %v", st, err)
	}
	_, err = fs.Remove(ctx, &sni.RemexRemoveRequest{Uri: simURI, Path: dir + "/a/b/g.txt"})
	wantStatus(t, "Remove of a read-only file", err, codes.FailedPrecondition)
	_, err = fs.SetFileInfo(ctx, &sni.RemexSetFileInfoRequest{Uri: simURI, Path: dir + "/a/b/g.txt", Attr: 0x10, AttrMask: 0x10})
	wantStatus(t, "SetFileInfo of the folder attribute", err, codes.InvalidArgument)
	if _, err = fs.SetFileInfo(ctx, &sni.RemexSetFileInfoRequest{Uri: simURI, Path: dir + "/a/b/g.txt", AttrMask: 1}); err != nil {
		t.Fatal(err)
	}

	many := make([]string, 80)
	for i := range many {
		many[i] = fmt.Sprintf("entry %02d with a long name %s", i, strings.Repeat("x", 100))
		if err = sim.WriteFile(dir+"/A/"+many[i], nil); err != nil {
			t.Fatal(err)
		}
	}
	stream, err := fs.ListDirectory(ctx, &sni.RemexListDirectoryRequest{Uri: simURI, Path: dir + "/a"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	batches := 0
	for {
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		batches++
		for _, e := range rsp.Entries {
			names = append(names, e.Name)
		}
	}
	slices.Sort(names)
	if want := slices.Sorted(slices.Values(append(slices.Clone(many), "b"))); !slices.Equal(names, want) || batches < 2 {
		t.Errorf("ListDirectory: %d names in %d batches", len(names), batches)
	}
	if stream, err = fs.ListDirectory(ctx, &sni.RemexListDirectoryRequest{Uri: simURI, Path: dir + "/missing"}); err == nil {
		_, err = stream.Recv()
	}
	wantStatus(t, "ListDirectory of a missing folder", err, codes.NotFound)
	waitNoHandles(t)
}

// TestDeviceRemexFilesystem_errors: device states that refuse file requests.
func TestDeviceRemexFilesystem_errors(t *testing.T) {
	dir := fsDir(t)
	ctx := context.Background()
	if err := sim.WriteFile(dir+"/f", []byte("x")); err != nil {
		t.Fatal(err)
	}
	stat := func() error {
		_, err := fsClient().Stat(ctx, &sni.RemexStatRequest{Uri: simURI, Path: dir + "/f"})
		return err
	}

	sim.SetMSUActive(true)
	wantStatus(t, "Stat while MSU-1 streams", stat(), codes.Unavailable)
	sim.SetMSUActive(false)

	sim.SetCardCapacity(64 << 10)
	defer sim.SetCardCapacity(4 << 30)
	_, last, err := writeFile(ctx, &sni.RemexWriteFileRequest{Path: dir + "/big", Mode: sni.RemexWriteMode_RemexWriteCreateNew}, randomData(1<<20, 6), 1<<16)
	wantStatus(t, fmt.Sprintf("write to a full card (%v)", last), err, codes.ResourceExhausted)
	sim.SetCardCapacity(4 << 30)

	sim.SetCardMounted(false)
	wantStatus(t, "Stat without a card", stat(), codes.FailedPrecondition)
	sim.SetCardMounted(true)
	if err := stat(); err != nil {
		t.Fatal(err)
	}
	waitNoHandles(t)
}

// TestDeviceRemexFilesystem_handlesShared: more clients reading files at once
// than the device has handles for all succeed: requests wait for a handle.
func TestDeviceRemexFilesystem_handlesShared(t *testing.T) {
	dir := fsDir(t)
	files := make([][]byte, 8)
	for i := range files {
		files[i] = randomData(40_000+i, int64(10+i))
		if err := sim.WriteFile(fmt.Sprintf("%s/f%d", dir, i), files[i]); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i := range 3 * len(files) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k := i % len(files)
			_, got, _, err := readFile(context.Background(), fmt.Sprintf("%s/f%d", dir, k), 0, 0)
			if err != nil || !bytes.Equal(got, files[k]) {
				t.Errorf("reader %d: %d bytes, %v", i, len(got), err)
			}
		}()
	}
	wg.Wait()
	waitNoHandles(t)
}

// TestDeviceRemexFilesystem_duringWatch: file transfers run while a WatchMemory
// stream does, without a gap in its events or a new session.
func TestDeviceRemexFilesystem_duringWatch(t *testing.T) {
	dir := fsDir(t)
	const dur = 3 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), dur)
	defer cancel()
	stream, err := sni.NewDeviceRemexClient(conn).WatchMemory(ctx, &sni.WatchMemoryRequest{
		Uri:                  simURI,
		CounterAddress:       simCounter,
		CounterAddressSpace:  sni.AddressSpace_SnesABus,
		CounterMemoryMapping: sni.MemoryMapping_LoROM,
		Reads:                []*sni.ReadMemoryRequest{wram(simData, 0x200)},
	})
	if err != nil {
		t.Fatal(err)
	}
	conns := sim.Stats().Connections
	ws := &watchStats{name: "during file transfers", every: 1}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ws.collect(t, recvWatchMemory(stream))
	}()

	data := randomData(200_000, 20)
	transfers := 0
	for i := 0; ctx.Err() == nil; i++ {
		path := fmt.Sprintf("%s/t%d", dir, i%2)
		fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
		if _, _, err := writeFile(fctx, &sni.RemexWriteFileRequest{Path: path, Mode: sni.RemexWriteMode_RemexWriteTruncate}, data, 1<<16); err != nil {
			t.Fatal(err)
		}
		if _, got, _, err := readFile(fctx, path, 0, 0); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("read back: %d bytes, %v", len(got), err)
		}
		fcancel()
		transfers++
	}
	<-done
	t.Logf("%d round trips of %d bytes", transfers, len(data))
	if transfers < 2 {
		t.Errorf("only %d transfers ran", transfers)
	}
	ws.check(t, dur)
	if c := sim.Stats().Connections; c != conns {
		t.Errorf("%d new connections during the transfers", c-conns)
	}
}

// TestDeviceFilesystem_remex: the DeviceFilesystem RPCs on a Remex device.
func TestDeviceFilesystem_remex(t *testing.T) {
	dir := fsDir(t)
	ctx := context.Background()
	fs := sni.NewDeviceFilesystemClient(conn)
	if _, err := fs.MakeDirectory(ctx, &sni.MakeDirectoryRequest{Uri: simURI, Path: dir + "/sub"}); err != nil {
		t.Fatal(err)
	}
	data := randomData(70_000, 30)
	if _, err := fs.PutFile(ctx, &sni.PutFileRequest{Uri: simURI, Path: dir + "/sub/game.sfc", Data: data}); err != nil {
		t.Fatal(err)
	}
	if got, _ := sim.ReadFile(dir + "/sub/game.sfc"); !bytes.Equal(got, data) {
		t.Fatalf("PutFile wrote %d bytes", len(got))
	}
	get, err := fs.GetFile(ctx, &sni.GetFileRequest{Uri: simURI, Path: dir + "/SUB/GAME.SFC"})
	if err != nil || !bytes.Equal(get.Data, data) || get.Size != uint32(len(data)) {
		t.Fatalf("GetFile = %d bytes, %v", len(get.GetData()), err)
	}
	ls, err := fs.ReadDirectory(ctx, &sni.ReadDirectoryRequest{Uri: simURI, Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ls.Entries {
		names = append(names, fmt.Sprintf("%s:%v", e.Name, e.Type))
	}
	if !slices.Contains(names, "sub:Directory") {
		t.Errorf("ReadDirectory = %v", names)
	}
	if _, err = fs.RenameFile(ctx, &sni.RenameFileRequest{Uri: simURI, Path: dir + "/sub/game.sfc", NewFilename: "renamed.sfc"}); err != nil {
		t.Fatal(err)
	}
	if !sim.Exists(dir + "/sub/renamed.sfc") {
		t.Errorf("RenameFile did not rename")
	}
	if _, err = fs.RemoveFile(ctx, &sni.RemoveFileRequest{Uri: simURI, Path: dir + "/sub/renamed.sfc"}); err != nil {
		t.Fatal(err)
	}
	_, err = fs.GetFile(ctx, &sni.GetFileRequest{Uri: simURI, Path: dir + "/sub/renamed.sfc"})
	wantStatus(t, "GetFile of a removed file", err, codes.NotFound)
	waitNoHandles(t)
}
