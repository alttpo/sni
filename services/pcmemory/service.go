package pcmemory

import (
	"context"
	"errors"
	"log"
	"net"
	"runtime"
	"sni/cmd/sni/config"
	pcpb "sni/protos/pc"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// Service is the PcMemory gRPC service. DeviceMemory is a different service
// and is not modified by this one.
type Service struct {
	pcpb.UnimplementedPcMemoryServer
	reader *Reader
}

func NewService() *Service {
	return &Service{reader: NewReader()}
}

// LogStatus records whether the reader is available. Called once at startup.
func LogStatus() {
	if disabled() {
		log.Printf("pc: process memory reader disabled\n")
		return
	}
	switch runtime.GOOS {
	case "windows", "linux", "darwin":
	default:
		log.Printf("pc: process memory reader is not implemented on %s\n", runtime.GOOS)
		return
	}
	log.Printf("pc: process memory reader enabled\n")
	prepareAllowlist()
}

func disabled() bool {
	return config.Config != nil && config.Config.GetBool("pc_disable")
}

func (s *Service) ListProcesses(ctx context.Context, request *pcpb.ListProcessesRequest) (*pcpb.ListProcessesResponse, error) {
	if err := gate(ctx); err != nil {
		return nil, err
	}
	found, err := s.reader.List(request.GetExecutable(), request.GetWindowsOnly())
	if err != nil {
		return nil, readerError(err)
	}
	response := &pcpb.ListProcessesResponse{}
	for _, process := range found {
		response.Processes = append(response.Processes, &pcpb.ProcessInfo{
			Pid:         process.PID,
			Executable:  process.Executable,
			HasWindow:   process.HasWindow,
			WindowTitle: process.WindowTitle,
		})
	}
	return response, nil
}

func (s *Service) ListModules(ctx context.Context, request *pcpb.ListModulesRequest) (*pcpb.ListModulesResponse, error) {
	if err := gate(ctx); err != nil {
		return nil, err
	}
	set, err := s.reader.Modules(request.GetPid())
	if err != nil {
		return nil, readerError(err)
	}
	response := &pcpb.ListModulesResponse{
		Alive:      set.Alive,
		Is_64Bit:   set.Is64,
		MainModule: set.MainModule,
	}
	for name, base := range set.Modules {
		response.Modules = append(response.Modules, &pcpb.ModuleInfo{Name: name, Base: base})
	}
	return response, nil
}

func (s *Service) Read(ctx context.Context, request *pcpb.ReadRequest) (*pcpb.ReadResponse, error) {
	if err := gate(ctx); err != nil {
		return nil, err
	}
	ops := make([]Op, 0, len(request.GetOps()))
	for _, op := range request.GetOps() {
		offsets := op.GetPointerOffsets()
		copied := make([]uint64, len(offsets))
		copy(copied, offsets)
		ops = append(ops, Op{
			Module:   op.GetModule(),
			Offset:   op.GetOffset(),
			Absolute: op.GetAbsolute(),
			Offsets:  copied,
			Size:     int(op.GetSize()),
		})
	}
	outcome, err := s.reader.Read(request.GetPid(), ops)
	if err != nil {
		return nil, readerError(err)
	}
	response := &pcpb.ReadResponse{
		Alive:      outcome.Alive,
		Is_64Bit:   outcome.Is64,
		MainModule: outcome.MainModule,
	}
	for _, hit := range outcome.Hits {
		response.Hits = append(response.Hits, &pcpb.ReadHit{Ok: hit.OK, Data: hit.Data})
	}
	return response, nil
}

func (s *Service) Write(ctx context.Context, request *pcpb.WriteRequest) (*pcpb.WriteResponse, error) {
	if err := gate(ctx); err != nil {
		return nil, err
	}
	ops := make([]WriteOp, 0, len(request.GetOps()))
	for _, op := range request.GetOps() {
		offsets := op.GetPointerOffsets()
		copied := make([]uint64, len(offsets))
		copy(copied, offsets)
		ops = append(ops, WriteOp{
			Module:   op.GetModule(),
			Offset:   op.GetOffset(),
			Absolute: op.GetAbsolute(),
			Offsets:  copied,
			Data:     append([]byte(nil), op.GetData()...),
		})
	}
	outcome, err := s.reader.Write(request.GetPid(), ops)
	if err != nil {
		return nil, readerError(err)
	}
	response := &pcpb.WriteResponse{
		Alive:      outcome.Alive,
		Is_64Bit:   outcome.Is64,
		MainModule: outcome.MainModule,
	}
	for _, hit := range outcome.Hits {
		response.Hits = append(response.Hits, &pcpb.WriteHit{Ok: hit.OK})
	}
	return response, nil
}

func (s *Service) QueryImage(ctx context.Context, request *pcpb.QueryImageRequest) (*pcpb.QueryImageResponse, error) {
	if err := gate(ctx); err != nil {
		return nil, err
	}
	path, err := s.reader.ImagePath(request.GetPid())
	if err != nil {
		return nil, readerError(err)
	}
	if path == "" {
		return &pcpb.QueryImageResponse{}, nil
	}
	return &pcpb.QueryImageResponse{Found: true, FilePath: path}, nil
}

func (s *Service) MethodRequestString(method string, req interface{}) string {
	switch method {
	case "/PcMemory/Read":
		request, ok := req.(*pcpb.ReadRequest)
		if !ok || request == nil {
			return ""
		}
		return "pid=" + itoa(request.GetPid()) + " ops=" + itoa(uint32(len(request.GetOps())))
	case "/PcMemory/Write":
		request, ok := req.(*pcpb.WriteRequest)
		if !ok || request == nil {
			return ""
		}
		return "pid=" + itoa(request.GetPid()) + " ops=" + itoa(uint32(len(request.GetOps())))
	case "/PcMemory/ListModules":
		request, ok := req.(*pcpb.ListModulesRequest)
		if !ok || request == nil {
			return ""
		}
		return "pid=" + itoa(request.GetPid())
	case "/PcMemory/QueryImage":
		request, ok := req.(*pcpb.QueryImageRequest)
		if !ok || request == nil {
			return ""
		}
		return "pid=" + itoa(request.GetPid())
	default:
		return ""
	}
}

func (s *Service) MethodResponseString(method string, rsp interface{}) string {
	switch method {
	case "/PcMemory/Read":
		response, ok := rsp.(*pcpb.ReadResponse)
		if !ok || response == nil {
			return ""
		}
		return "alive=" + boolText(response.GetAlive()) + " hits=" + itoa(uint32(len(response.GetHits())))
	case "/PcMemory/Write":
		response, ok := rsp.(*pcpb.WriteResponse)
		if !ok || response == nil {
			return ""
		}
		return "alive=" + boolText(response.GetAlive()) + " hits=" + itoa(uint32(len(response.GetHits())))
	default:
		return ""
	}
}

// gate limits the service to this computer and to an enabled reader.
// The gRPC port is shared with SNES clients and may listen on every
// interface, so a remote caller must not be able to read process memory.
func gate(ctx context.Context) error {
	if disabled() {
		return status.Error(codes.Unimplemented, "pc memory reader is disabled")
	}
	if err := localOnly(ctx); err != nil {
		return err
	}
	return nil
}

func localOnly(ctx context.Context) error {
	caller, ok := peer.FromContext(ctx)
	if !ok || caller.Addr == nil {
		return status.Error(codes.PermissionDenied, "pc memory is only available to local clients")
	}
	host, _, err := net.SplitHostPort(caller.Addr.String())
	if err != nil {
		host = caller.Addr.String()
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return status.Error(codes.PermissionDenied, "pc memory is only available to local clients")
	}
	return nil
}

func readerError(err error) error {
	if errors.Is(err, ErrUnsupported) {
		return status.Error(codes.Unimplemented, err.Error())
	}
	if errors.Is(err, ErrTooManyOps) {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	return status.Error(codes.Internal, err.Error())
}

func itoa(value uint32) string {
	if value == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	return string(buf[i:])
}

func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
