package grpcimpl

import (
	"context"
	"fmt"
	"net/url"

	"github.com/alttpo/snes-devices/devices"
	"github.com/alttpo/snes-devices/protos/sni"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func invalidArgument(format string, a ...any) error {
	return status.Error(codes.InvalidArgument, fmt.Sprintf(format, a...))
}

// capableDevice resolves uri to a device whose driver has the capabilities.
func capableDevice(uri string, capabilities ...sni.DeviceCapability) (devices.AutoCloseableDevice, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	driver, device, err := devices.DeviceByUri(u)
	if err != nil {
		return nil, grpcError(err)
	}
	if _, err := driver.HasCapabilities(capabilities...); err != nil {
		return nil, status.Error(codes.Unimplemented, err.Error())
	}
	return device, nil
}

// DeviceMemoryWatchService implements sni.DeviceMemoryWatchServer.
type DeviceMemoryWatchService struct {
	sni.UnimplementedDeviceMemoryWatchServer
}

func (s *DeviceMemoryWatchService) WatchInfo(ctx context.Context, request *sni.WatchInfoRequest) (*sni.WatchInfoResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_WatchMemory)
	if err != nil {
		return nil, err
	}
	info, err := device.WatchInfo(ctx)
	if err != nil {
		return nil, grpcError(err)
	}
	return &sni.WatchInfoResponse{
		Uri:         request.GetUri(),
		MaxWatchers: uint32(info.MaxWatchers),
		MaxRegions:  uint32(info.MaxRegions),
		FrameBudget: uint32(info.FrameBudget),
	}, nil
}

func (s *DeviceMemoryWatchService) WatchMemory(request *sni.WatchMemoryRequest, stream sni.DeviceMemoryWatch_WatchMemoryServer) error {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_WatchMemory)
	if err != nil {
		return err
	}
	bits, phase := request.GetCounterBits(), request.GetCounterPhase()
	if bits > 8 {
		return invalidArgument("counterBits %d is not between 0 and 8", bits)
	}
	if phase >= 1<<bits {
		return invalidArgument("counterPhase %d does not fit in %d bits", phase, bits)
	}

	watch := devices.MemoryWatch{
		Counter: devices.AddressTuple{
			Address:       request.GetCounterAddress(),
			AddressSpace:  request.GetCounterAddressSpace(),
			MemoryMapping: request.GetCounterMemoryMapping(),
		},
		CounterBits:  uint8(bits),
		CounterPhase: uint8(phase),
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

// DeviceSRAMService implements sni.DeviceSRAMServer.
type DeviceSRAMService struct {
	sni.UnimplementedDeviceSRAMServer
}

func (s *DeviceSRAMService) SetSRAMAutoSave(ctx context.Context, request *sni.SetSRAMAutoSaveRequest) (*sni.SetSRAMAutoSaveResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_SRAMControl)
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

func (s *DeviceSRAMService) SyncSRAM(ctx context.Context, request *sni.SyncSRAMRequest) (*sni.SyncSRAMResponse, error) {
	device, err := capableDevice(request.GetUri(), sni.DeviceCapability_SRAMControl)
	if err != nil {
		return nil, err
	}
	if err = device.SyncSRAM(ctx); err != nil {
		return nil, grpcError(err)
	}
	return &sni.SyncSRAMResponse{Uri: request.GetUri()}, nil
}
