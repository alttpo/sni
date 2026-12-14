package grpcimpl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"

	"github.com/alttpo/snes-devices/devices"
	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DeviceRemexFilesystemService implements sni.DeviceRemexFilesystemServer:
// files on the SD card of a device that serves the Remex filesystem opcodes.
type DeviceRemexFilesystemService struct {
	sni.UnimplementedDeviceRemexFilesystemServer
}

// readFileChunk is the most data a ReadFile response carries.
const readFileChunk = 32 << 10

// remexFSDevice resolves uri to a device whose driver has the RemexFilesystem
// capability.
func remexFSDevice(uri string) (devices.AutoCloseableDevice, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	driver, device, err := devices.DeviceByUri(u)
	if err != nil {
		return nil, grpcError(err)
	}
	if _, err := driver.HasCapabilities(sni.DeviceCapability_RemexFilesystem); err != nil {
		return nil, status.Error(codes.Unimplemented, err.Error())
	}
	return device, nil
}

func invalidArgument(format string, a ...any) error {
	return status.Error(codes.InvalidArgument, fmt.Sprintf(format, a...))
}

func dirEntry(e devices.RemexDirEntry) *sni.RemexDirEntry {
	return &sni.RemexDirEntry{
		Name:      e.Name,
		Size:      e.Size,
		Fdate:     uint32(e.FDate),
		Ftime:     uint32(e.FTime),
		Attr:      uint32(e.Attr),
		ShortName: e.ShortName,
	}
}

func (s *DeviceRemexFilesystemService) FilesystemInfo(ctx context.Context, request *sni.RemexFilesystemInfoRequest) (*sni.RemexFilesystemInfoResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	info, err := device.RemexFilesystemInfo(ctx, request.GetFreeSpace())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexFilesystemInfoResponse{
		Uri:           request.GetUri(),
		MaxHandles:    uint32(info.MaxHandles),
		MaxFiles:      uint32(info.MaxFiles),
		MaxDirs:       uint32(info.MaxDirs),
		MaxPath:       uint32(info.MaxPath),
		CardMounted:   info.CardMounted,
		Msu1Active:    info.MSU1Active,
		ClusterBytes:  info.ClusterBytes,
		TotalClusters: info.TotalClusters,
		FreeClusters:  info.FreeClusters,
	}, nil
}

func (s *DeviceRemexFilesystemService) Stat(ctx context.Context, request *sni.RemexStatRequest) (*sni.RemexStatResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	e, err := device.RemexStat(ctx, request.GetPath())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexStatResponse{Uri: request.GetUri(), Path: request.GetPath(), Entry: dirEntry(e)}, nil
}

func (s *DeviceRemexFilesystemService) ListDirectory(request *sni.RemexListDirectoryRequest, stream sni.DeviceRemexFilesystem_ListDirectoryServer) error {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return err
	}
	err = device.RemexListDirectory(stream.Context(), request.GetPath(), func(batch []devices.RemexDirEntry) error {
		rsp := &sni.RemexListDirectoryResponse{
			Uri:     request.GetUri(),
			Path:    request.GetPath(),
			Entries: make([]*sni.RemexDirEntry, len(batch)),
		}
		for i, e := range batch {
			rsp.Entries[i] = dirEntry(e)
		}
		return stream.Send(rsp)
	})
	return grpcError(err)
}

func (s *DeviceRemexFilesystemService) MakeDirectory(ctx context.Context, request *sni.RemexMakeDirectoryRequest) (*sni.RemexMakeDirectoryResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.RemexMakeDirectory(ctx, request.GetPath(), request.GetExistOk(), request.GetParents()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexMakeDirectoryResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

func (s *DeviceRemexFilesystemService) Remove(ctx context.Context, request *sni.RemexRemoveRequest) (*sni.RemexRemoveResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.RemexRemove(ctx, request.GetPath()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexRemoveResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

func (s *DeviceRemexFilesystemService) Rename(ctx context.Context, request *sni.RemexRenameRequest) (*sni.RemexRenameResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.RemexRename(ctx, request.GetPath(), request.GetNewPath(), request.GetReplace()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexRenameResponse{Uri: request.GetUri(), Path: request.GetPath(), NewPath: request.GetNewPath()}, nil
}

func (s *DeviceRemexFilesystemService) SetFileInfo(ctx context.Context, request *sni.RemexSetFileInfoRequest) (*sni.RemexSetFileInfoResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if request.GetFdate() > 0xFFFF || request.GetFtime() > 0xFFFF {
		return nil, invalidArgument("fdate and ftime are 16-bit FAT values")
	}
	if request.GetAttr()&^0x27 != 0 || request.GetAttrMask()&^0x27 != 0 {
		return nil, invalidArgument("attr and attrMask may only have $01, $02, $04 and $20")
	}
	info := devices.RemexSetFileInfo{
		SetTime:  request.GetSetTime(),
		FDate:    uint16(request.GetFdate()),
		FTime:    uint16(request.GetFtime()),
		SetAttr:  request.GetAttrMask() != 0,
		Attr:     uint8(request.GetAttr()),
		AttrMask: uint8(request.GetAttrMask()),
	}
	if err = device.RemexSetFileInfo(ctx, request.GetPath(), info); err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexSetFileInfoResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

// readFileSender collects the file's data into ReadFile responses of up to
// readFileChunk bytes.
type readFileSender struct {
	request *sni.RemexReadFileRequest
	stream  sni.DeviceRemexFilesystem_ReadFileServer
	size    uint32
	offset  uint32 // of buf's first byte in the file
	buf     []byte
	sent    bool
}

func (r *readFileSender) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(len(p), readFileChunk-len(r.buf))
		r.buf = append(r.buf, p[:k]...)
		p = p[k:]
		if len(r.buf) == readFileChunk {
			if err := r.flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (r *readFileSender) flush() error {
	if len(r.buf) == 0 && r.sent {
		return nil
	}
	rsp := &sni.RemexReadFileResponse{
		Uri:    r.request.GetUri(),
		Path:   r.request.GetPath(),
		Offset: r.offset,
		Data:   r.buf,
	}
	if !r.sent {
		rsp.Size = r.size
	}
	if err := r.stream.Send(rsp); err != nil {
		return err
	}
	r.sent = true
	r.offset += uint32(len(r.buf))
	r.buf = make([]byte, 0, readFileChunk)
	return nil
}

func (s *DeviceRemexFilesystemService) ReadFile(request *sni.RemexReadFileRequest, stream sni.DeviceRemexFilesystem_ReadFileServer) error {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return err
	}
	w := &readFileSender{
		request: request,
		stream:  stream,
		offset:  request.GetOffset(),
		buf:     make([]byte, 0, readFileChunk),
	}
	_, err = device.RemexReadFile(stream.Context(), request.GetPath(), request.GetOffset(), request.GetLength(), w,
		func(size uint32) { w.size = size }, nil)
	if err != nil {
		return grpcError(err)
	}
	// the rest, or for an empty read the one response with the size
	return w.flush()
}

// writeFileReader feeds the data of a WriteFile request stream to the device
// as an io.Reader.
type writeFileReader struct {
	stream sni.DeviceRemexFilesystem_WriteFileServer
	data   []byte // of the current request, not yet read
	left   uint32 // bytes still due, including data
}

func (r *writeFileReader) Read(p []byte) (int, error) {
	for len(r.data) == 0 {
		if r.left == 0 {
			return 0, io.EOF
		}
		req, err := r.stream.Recv()
		if errors.Is(err, io.EOF) {
			return 0, invalidArgument("write file: the request stream ended %d bytes short", r.left)
		}
		if err != nil {
			return 0, err
		}
		if err = r.take(req.GetData()); err != nil {
			return 0, err
		}
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func (r *writeFileReader) take(data []byte) error {
	if uint64(len(data)) > uint64(r.left) {
		return invalidArgument("write file: the requests carry more than size bytes")
	}
	r.data = data
	r.left -= uint32(len(data))
	return nil
}

func (s *DeviceRemexFilesystemService) WriteFile(stream sni.DeviceRemexFilesystem_WriteFileServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	device, err := remexFSDevice(first.GetUri())
	if err != nil {
		return err
	}
	if first.GetMode() < sni.RemexWriteMode_RemexWriteOpenExisting || first.GetMode() > sni.RemexWriteMode_RemexWriteOpenOrCreate {
		return invalidArgument("write file: unknown mode %d", first.GetMode())
	}
	req := devices.RemexWriteFileRequest{
		Path:   first.GetPath(),
		Mode:   devices.RemexWriteMode(first.GetMode()),
		Offset: first.GetOffset(),
		Size:   first.GetSize(),
		Atomic: first.GetAtomic(),
		Verify: first.GetVerify(),
	}
	r := &writeFileReader{stream: stream, left: req.Size}
	if err = r.take(first.GetData()); err != nil {
		return err
	}

	var sendErr error
	var reported uint32
	progress := func(written uint32, _ uint32) {
		if sendErr != nil || (written == reported && written != 0) {
			return
		}
		reported = written
		sendErr = stream.Send(&sni.RemexWriteFileResponse{Uri: first.GetUri(), Path: first.GetPath(), Written: written})
	}
	res, err := device.RemexWriteFile(stream.Context(), req, r, progress)
	if err != nil {
		// A request stream error (from writeFileReader) arrives wrapped, and
		// keeps its status code.
		return grpcError(err)
	}
	if sendErr != nil {
		return sendErr
	}
	// Requests after the last byte are not waited for: the client may hold
	// its side open until it sees done.
	return stream.Send(&sni.RemexWriteFileResponse{
		Uri:      first.GetUri(),
		Path:     first.GetPath(),
		Written:  req.Size,
		Done:     true,
		FileSize: res.Size,
		Crc32:    res.CRC32,
		Verified: res.Verified,
	})
}

func (s *DeviceRemexFilesystemService) TruncateFile(ctx context.Context, request *sni.RemexTruncateFileRequest) (*sni.RemexTruncateFileResponse, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.RemexTruncateFile(ctx, request.GetPath(), request.GetSize()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexTruncateFileResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

func (s *DeviceRemexFilesystemService) FileCRC32(ctx context.Context, request *sni.RemexFileCRC32Request) (*sni.RemexFileCRC32Response, error) {
	device, err := remexFSDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	crc, n, err := device.RemexFileCRC32(ctx, request.GetPath(), request.GetOffset(), request.GetLength())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexFileCRC32Response{Uri: request.GetUri(), Path: request.GetPath(), Crc32: crc, Length: n}, nil
}
