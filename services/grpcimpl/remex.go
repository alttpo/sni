package grpcimpl

import (
	"context"
	"net/url"

	"github.com/alttpo/snes-devices/devices"
	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DeviceRemexService implements sni.DeviceRemexServer for devices that speak
// the Remex (Retro Memory Extensions) protocol.
type DeviceRemexService struct {
	sni.UnimplementedDeviceRemexServer
}

// remexDevice resolves uri to a device whose driver has the Remex capability.
func remexDevice(uri string) (devices.AutoCloseableDevice, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	driver, device, err := devices.DeviceByUri(u)
	if err != nil {
		return nil, grpcError(err)
	}
	if _, err := driver.HasCapabilities(sni.DeviceCapability_Remex); err != nil {
		return nil, status.Error(codes.Unimplemented, err.Error())
	}
	return device, nil
}

func (s *DeviceRemexService) RemexInfo(ctx context.Context, request *sni.RemexInfoRequest) (*sni.RemexInfoResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	info, err := device.RemexInfo(ctx)
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.RemexInfoResponse{
		Uri:                    request.GetUri(),
		ProtocolVersion:        info.ProtocolVersion,
		FirmwareVersion:        info.FirmwareVersion,
		MaxWatches:             uint32(info.MaxWatches),
		MaxWatchRegions:        uint32(info.MaxWatchRegions),
		MaxMemorySets:          uint32(info.MaxMemorySets),
		SramAutoSaveEnabled:    info.SRAMAutoSaveEnabled,
		SramAutoSaveOverridden: info.SRAMAutoSaveOverridden,
	}, nil
}

func (s *DeviceRemexService) WatchMemory(request *sni.WatchMemoryRequest, stream sni.DeviceRemex_WatchMemoryServer) error {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return err
	}
	if err = checkCounter(request.GetCounterBits(), request.GetCounterPhase()); err != nil {
		return err
	}

	watch := devices.MemoryWatch{
		Counter: devices.AddressTuple{
			Address:       request.GetCounterAddress(),
			AddressSpace:  request.GetCounterAddressSpace(),
			MemoryMapping: request.GetCounterMemoryMapping(),
		},
		CounterBits:  uint8(request.GetCounterBits()),
		CounterPhase: uint8(request.GetCounterPhase()),
		Reads:        readRequests(request.GetReads()),
	}

	err = device.WatchMemory(stream.Context(), watch, func(e devices.MemoryWatchEvent) error {
		rsp := &sni.WatchMemoryResponse{
			Uri:       request.GetUri(),
			Counter:   uint32(e.Counter),
			Skipped:   e.Skipped,
			Responses: make([]*sni.ReadMemoryResponse, len(e.Responses)),
		}
		for i, r := range e.Responses {
			rsp.Responses[i] = readResponse(r)
		}
		return stream.Send(rsp)
	})
	if err != nil {
		return grpcError(err)
	}
	return nil
}

func (s *DeviceRemexService) WatchMemorySet(request *sni.WatchMemorySetRequest, stream sni.DeviceRemex_WatchMemorySetServer) error {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return err
	}
	if err = checkCounter(request.GetCounterBits(), request.GetCounterPhase()); err != nil {
		return err
	}

	watch := devices.MemorySetWatch{
		Counter: devices.AddressTuple{
			Address:       request.GetCounterAddress(),
			AddressSpace:  request.GetCounterAddressSpace(),
			MemoryMapping: request.GetCounterMemoryMapping(),
		},
		CounterBits:  uint8(request.GetCounterBits()),
		CounterPhase: uint8(request.GetCounterPhase()),
		MemorySetID:  request.GetMemorySetId(),
	}
	err = device.WatchMemorySet(stream.Context(), watch, func(e devices.MemorySetWatchEvent) error {
		return stream.Send(&sni.WatchMemorySetResponse{
			Uri:         request.GetUri(),
			MemorySetId: request.GetMemorySetId(),
			Counter:     uint32(e.Counter),
			Skipped:     e.Skipped,
			Data:        e.Data,
		})
	})
	if err != nil {
		return grpcError(err)
	}
	return nil
}

// checkCounter checks a watch's counterBits and counterPhase.
func checkCounter(bits, phase uint32) error {
	if bits > 8 {
		return status.Errorf(codes.InvalidArgument, "counterBits %d is not between 0 and 8", bits)
	}
	if phase >= 1<<bits {
		return status.Errorf(codes.InvalidArgument, "counterPhase %d does not fit in %d bits", phase, bits)
	}
	return nil
}

func (s *DeviceRemexService) SetSRAMAutoSave(ctx context.Context, request *sni.SetSRAMAutoSaveRequest) (*sni.SetSRAMAutoSaveResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	enabled, overridden, err := device.SetSRAMAutoSave(ctx, request.GetMode())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.SetSRAMAutoSaveResponse{
		Uri:                    request.GetUri(),
		SramAutoSaveEnabled:    enabled,
		SramAutoSaveOverridden: overridden,
	}, nil
}

func (s *DeviceRemexService) SyncSRAM(ctx context.Context, request *sni.SyncSRAMRequest) (*sni.SyncSRAMResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.SyncSRAM(ctx); err != nil {
		return nil, grpcError(err)
	}
	return &sni.SyncSRAMResponse{Uri: request.GetUri()}, nil
}

func readRequests(reads []*sni.ReadMemoryRequest) []devices.MemoryReadRequest {
	l := make([]devices.MemoryReadRequest, len(reads))
	for i, r := range reads {
		l[i] = devices.MemoryReadRequest{
			RequestAddress: devices.AddressTuple{
				Address:       r.GetRequestAddress(),
				AddressSpace:  r.GetRequestAddressSpace(),
				MemoryMapping: r.GetRequestMemoryMapping(),
			},
			Size: int(r.GetSize()),
		}
	}
	return l
}

func readResponse(r devices.MemoryReadResponse) *sni.ReadMemoryResponse {
	return &sni.ReadMemoryResponse{
		RequestAddress:       r.RequestAddress.Address,
		RequestAddressSpace:  r.RequestAddress.AddressSpace,
		RequestMemoryMapping: r.RequestAddress.MemoryMapping,
		DeviceAddress:        r.DeviceAddress.Address,
		DeviceAddressSpace:   r.DeviceAddress.AddressSpace,
		Data:                 r.Data,
	}
}

func memorySet(set devices.MemorySet) *sni.MemorySet {
	m := &sni.MemorySet{
		MemorySetId: set.ID,
		Regions:     make([]*sni.ReadMemoryResponse, len(set.Regions)),
		TotalSize:   uint32(set.TotalSize),
		Watches:     uint32(set.Watches),
	}
	for i, r := range set.Regions {
		r.Data = nil
		m.Regions[i] = readResponse(r)
	}
	return m
}

func (s *DeviceRemexService) ClearWatches(ctx context.Context, request *sni.ClearWatchesRequest) (*sni.ClearWatchesResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.ClearWatches(ctx); err != nil {
		return nil, grpcError(err)
	}
	return &sni.ClearWatchesResponse{Uri: request.GetUri()}, nil
}

func (s *DeviceRemexService) DefineMemorySet(ctx context.Context, request *sni.DefineMemorySetRequest) (*sni.DefineMemorySetResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	set, err := device.DefineMemorySet(ctx, readRequests(request.GetRegions()))
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.DefineMemorySetResponse{Uri: request.GetUri(), MemorySet: memorySet(set)}, nil
}

func (s *DeviceRemexService) ListMemorySets(ctx context.Context, request *sni.ListMemorySetsRequest) (*sni.ListMemorySetsResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	sets, err := device.ListMemorySets(ctx)
	if err != nil {
		return nil, grpcError(err)
	}
	rsp := &sni.ListMemorySetsResponse{Uri: request.GetUri(), MemorySets: make([]*sni.MemorySet, len(sets))}
	for i, set := range sets {
		rsp.MemorySets[i] = memorySet(set)
	}
	return rsp, nil
}

func (s *DeviceRemexService) FreeMemorySet(ctx context.Context, request *sni.FreeMemorySetRequest) (*sni.FreeMemorySetResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.FreeMemorySet(ctx, request.GetMemorySetId()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.FreeMemorySetResponse{Uri: request.GetUri()}, nil
}

func (s *DeviceRemexService) ClearMemorySets(ctx context.Context, request *sni.ClearMemorySetsRequest) (*sni.ClearMemorySetsResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.ClearMemorySets(ctx); err != nil {
		return nil, grpcError(err)
	}
	return &sni.ClearMemorySetsResponse{Uri: request.GetUri()}, nil
}

func (s *DeviceRemexService) ReadMemorySet(ctx context.Context, request *sni.ReadMemorySetRequest) (*sni.ReadMemorySetResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	data, err := device.ReadMemorySet(ctx, request.GetMemorySetId())
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.ReadMemorySetResponse{
		Uri:         request.GetUri(),
		MemorySetId: request.GetMemorySetId(),
		Data:        data,
	}, nil
}

func (s *DeviceRemexService) WriteMemorySet(ctx context.Context, request *sni.WriteMemorySetRequest) (*sni.WriteMemorySetResponse, error) {
	device, err := remexDevice(request.GetUri())
	if err != nil {
		return nil, err
	}
	if err = device.WriteMemorySet(ctx, request.GetMemorySetId(), request.GetData()); err != nil {
		return nil, grpcError(err)
	}
	return &sni.WriteMemorySetResponse{Uri: request.GetUri(), MemorySetId: request.GetMemorySetId()}, nil
}
