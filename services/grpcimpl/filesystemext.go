package grpcimpl

import (
	"context"
	"errors"
	"io"

	"github.com/alttpo/snes-devices/devices"
	"github.com/alttpo/snes-devices/protos/sni"
)

// DeviceFilesystemExtService implements sni.DeviceFilesystemExtServer.
type DeviceFilesystemExtService struct {
	sni.UnimplementedDeviceFilesystemExtServer
}

func (s *DeviceFilesystemExtService) StatFile(ctx context.Context, request *sni.StatFileRequest) (*sni.StatFileResponse, error) {
	need := []sni.DeviceCapability{sni.DeviceCapability_StatFile}
	if request.GetFreeSpace() {
		need = append(need, sni.DeviceCapability_StatFileFreeSpace)
	}
	device, err := capableDevice(request.GetUri(), need...)
	if err != nil {
		return nil, err
	}
	st, err := device.StatFile(ctx, request.GetPath(), request.GetFreeSpace())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.StatFileResponse{
		Uri:           request.GetUri(),
		Path:          request.GetPath(),
		Size:          st.Size,
		FatDate:       uint32(st.FatDate),
		FatTime:       uint32(st.FatTime),
		FatAttributes: uint32(st.FatAttributes),
		ClusterBytes:  st.ClusterBytes,
		TotalClusters: st.TotalClusters,
		FreeClusters:  st.FreeClusters,
	}, nil
}

func (s *DeviceFilesystemExtService) MoveFile(ctx context.Context, request *sni.MoveFileRequest) (*sni.MoveFileResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_MoveFile)
	if err != nil {
		return nil, err
	}
	if err = device.MoveFile(ctx, request.GetPath(), request.GetNewPath(), request.GetReplace()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.MoveFileResponse{Uri: request.GetUri(), Path: request.GetPath(), NewPath: request.GetNewPath()}, nil
}

func (s *DeviceFilesystemExtService) SetFileInfo(ctx context.Context, request *sni.SetFileInfoRequest) (*sni.SetFileInfoResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_SetFileInfo)
	if err != nil {
		return nil, err
	}
	if request.GetFatDate() > 0xFFFF || request.GetFatTime() > 0xFFFF {
		return nil, invalidArgument("fatDate and fatTime are 16-bit values")
	}
	if request.GetFatAttributesMask()&^0x27 != 0 {
		return nil, invalidArgument("fatAttributesMask $%02X: only $01, $02, $04 and $20 can be set", request.GetFatAttributesMask())
	}
	info := devices.SetFileInfo{
		SetTime:           request.GetSetTime(),
		FatDate:           uint16(request.GetFatDate()),
		FatTime:           uint16(request.GetFatTime()),
		SetAttr:           request.GetFatAttributesMask() != 0,
		FatAttributes:     uint8(request.GetFatAttributes()),
		FatAttributesMask: uint8(request.GetFatAttributesMask()),
	}
	if err = device.SetFileInfo(ctx, request.GetPath(), info); err != nil {
		return nil, grpcError(err)
	}
	return &sni.SetFileInfoResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

func (s *DeviceFilesystemExtService) TruncateFile(ctx context.Context, request *sni.TruncateFileRequest) (*sni.TruncateFileResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_TruncateFile)
	if err != nil {
		return nil, err
	}
	if err = device.TruncateFile(ctx, request.GetPath(), request.GetSize()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.TruncateFileResponse{Uri: request.GetUri(), Path: request.GetPath()}, nil
}

func (s *DeviceFilesystemExtService) FileCRC32(ctx context.Context, request *sni.FileCRC32Request) (*sni.FileCRC32Response, error) {
	need := []sni.DeviceCapability{sni.DeviceCapability_FileCRC32}
	switch request.GetMode() {
	case sni.FileCRC32Mode_FileCRC32ModeFile:
	case sni.FileCRC32Mode_FileCRC32ModeKey:
		need = append(need, sni.DeviceCapability_FileCRC32Key)
	default:
		return nil, invalidArgument("crc32: unknown mode %v", request.GetMode())
	}
	files := make([]devices.FileCRC32File, len(request.GetFiles()))
	ranged := false
	for i, f := range request.GetFiles() {
		files[i] = devices.FileCRC32File{Path: f.GetPath(), Offset: f.GetOffset(), Length: f.GetLength()}
		ranged = ranged || f.GetLength() != 0
	}
	if ranged {
		need = append(need, sni.DeviceCapability_FileCRC32Length)
	}
	device, err := capableDevice(request.GetUri(), need...)
	if err != nil {
		return nil, err
	}
	res, err := device.FileCRC32(ctx, request.GetMode(), files)
	if err != nil {
		return nil, grpcError(err)
	}
	rsp := &sni.FileCRC32Response{Uri: request.GetUri(), Mode: request.GetMode(), Results: make([]*sni.FileCRC32Result, len(res))}
	for i, r := range res {
		rsp.Results[i] = &sni.FileCRC32Result{
			Path:   files[i].Path,
			Status: r.Status,
			Size:   r.Size,
			Offset: r.Offset,
			Length: r.Length,
			Crc32:  r.CRC32,
			Header: r.Header,
		}
	}
	return rsp, nil
}

// readFileChunk is the most data per ReadFile response.
const readFileChunk = 32 << 10

// readFileSender sends what the device delivers as ReadFile responses of up
// to readFileChunk bytes.
type readFileSender struct {
	request *sni.ReadFileRequest
	stream  sni.DeviceFilesystemExt_ReadFileServer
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
	rsp := &sni.ReadFileResponse{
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

func (s *DeviceFilesystemExtService) ReadFile(request *sni.ReadFileRequest, stream sni.DeviceFilesystemExt_ReadFileServer) error {
	need := []sni.DeviceCapability{sni.DeviceCapability_ReadFile}
	if request.GetLength() != 0 {
		need = append(need, sni.DeviceCapability_ReadFileLength)
	}
	device, err := capableDevice(request.GetUri(), need...)
	if err != nil {
		return err
	}
	w := &readFileSender{
		request: request,
		stream:  stream,
		offset:  request.GetOffset(),
		buf:     make([]byte, 0, readFileChunk),
	}
	_, err = device.ReadFile(stream.Context(), request.GetPath(), request.GetOffset(), request.GetLength(), w,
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
	stream sni.DeviceFilesystemExt_WriteFileServer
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

func (s *DeviceFilesystemExtService) WriteFile(stream sni.DeviceFilesystemExt_WriteFileServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	need := []sni.DeviceCapability{sni.DeviceCapability_WriteFile}
	if first.GetTruncate() {
		need = append(need, sni.DeviceCapability_StatFile, sni.DeviceCapability_TruncateFile)
	}
	if first.GetAtomic() {
		need = append(need, sni.DeviceCapability_MoveFile)
	}
	if first.GetVerify() {
		need = append(need, sni.DeviceCapability_FileCRC32Length)
	}
	device, err := capableDevice(first.GetUri(), need...)
	if err != nil {
		return err
	}
	req := devices.WriteFileRequest{
		Path:     first.GetPath(),
		Offset:   first.GetOffset(),
		Size:     first.GetSize(),
		Truncate: first.GetTruncate(),
		Atomic:   first.GetAtomic(),
		Verify:   first.GetVerify(),
	}
	if req.Truncate && req.Offset != 0 {
		return invalidArgument("write file: truncate needs offset 0")
	}
	if req.Atomic && !req.Truncate {
		return invalidArgument("write file: atomic needs truncate")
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
		sendErr = stream.Send(&sni.WriteFileResponse{Uri: first.GetUri(), Path: first.GetPath(), Written: written})
	}
	res, err := device.WriteFile(stream.Context(), req, r, progress)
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
	return stream.Send(&sni.WriteFileResponse{
		Uri:      first.GetUri(),
		Path:     first.GetPath(),
		Written:  req.Size,
		Done:     true,
		Crc32:    res.CRC32,
		Verified: res.Verified,
	})
}
