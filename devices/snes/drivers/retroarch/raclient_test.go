package retroarch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"sni/devices"
	"sni/protos/sni"
)

func loopbackClient(t *testing.T, timeout time.Duration) (*RAClient, *net.UDPConn) {
	t.Helper()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	if err := server.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	addr := server.LocalAddr().(*net.UDPAddr)
	client := NewRAClient(addr, t.Name(), timeout)
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Connect(addr); err != nil {
		t.Fatal(err)
	}
	return client, server
}

func TestMultiWriteMemoryDatagramSize(t *testing.T) {
	client, server := loopbackClient(t, 5*time.Second)

	data := make([]byte, 0x3f7)
	for i := range data {
		data[i] = byte(i)
	}
	writes := []devices.MemoryWriteRequest{
		{RequestAddress: devices.AddressTuple{Address: 0x707802, AddressSpace: sni.AddressSpace_SnesABus}, Data: data},
		{RequestAddress: devices.AddressTuple{Address: 0x707800, AddressSpace: sni.AddressSpace_SnesABus}, Data: []byte{0x12, 0x34}},
	}
	type result struct {
		responses []devices.MemoryWriteResponse
		err       error
	}
	done := make(chan result, 1)
	go func() {
		responses, err := client.MultiWriteMemory(context.Background(), writes...)
		done <- result{responses, err}
	}()

	const firstChunk = 673
	for _, chunk := range []struct {
		address uint32
		data    []byte
	}{
		{0x707802, data[:firstChunk]},
		{0x707802 + firstChunk, data[firstChunk:]},
		{0x707800, writes[1].Data},
	} {
		var buf [4096]byte
		n, addr, err := server.ReadFromUDP(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		if n > 2047 {
			t.Fatalf("command is %d bytes, exceeds RetroArch's 2047-byte datagram limit", n)
		}
		fields := strings.Fields(string(buf[:n]))
		if len(fields) != len(chunk.data)+2 || fields[0] != "WRITE_CORE_MEMORY" || fields[1] != fmt.Sprintf("%06x", chunk.address) {
			t.Fatalf("unexpected write command for address %06x with %d bytes", chunk.address, len(chunk.data))
		}
		for i, value := range fields[2:] {
			parsed, err := strconv.ParseUint(value, 16, 8)
			if err != nil || byte(parsed) != chunk.data[i] {
				t.Fatalf("payload byte %d = %q, want %02x", i, value, chunk.data[i])
			}
		}
		if _, err := server.WriteToUDP([]byte(fmt.Sprintf("WRITE_CORE_MEMORY %06x %d\n", chunk.address, len(chunk.data))), addr); err != nil {
			t.Fatal(err)
		}
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if len(got.responses) != 2 || got.responses[0].Size != len(data) || got.responses[1].Size != 2 {
		t.Fatalf("unexpected write responses: %+v", got.responses)
	}
}

func TestMemoryBatchWithUnexpectedReply(t *testing.T) {
	client, server := loopbackClient(t, 5*time.Second)
	addr := devices.AddressTuple{Address: 0x707802, AddressSpace: sni.AddressSpace_SnesABus}
	done := make(chan error, 1)
	go func() {
		writes := make([]devices.MemoryWriteRequest, 32)
		for i := range writes {
			writes[i] = devices.MemoryWriteRequest{RequestAddress: addr, Data: []byte{1}}
		}
		_, err := client.MultiWriteMemory(context.Background(), writes...)
		done <- err
	}()

	var buf [2048]byte
	_, _, err := server.ReadFromUDP(buf[:])
	if err != nil {
		t.Fatal(err)
	}
	_, peer, err := server.ReadFromUDP(buf[:])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.WriteToUDP([]byte("WRITE_CORE_MEMORY 707800 1\n"), peer); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if !devices.IsFatal(err) || !strings.Contains(err.Error(), "expected response starting with") {
			t.Fatalf("expected a fatal response mismatch, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write batch did not return after the malformed reply")
	}
	if !client.IsClosed() {
		t.Fatal("socket still open after response mismatch")
	}
}

func TestMultiReadMemoryTimeoutWithPendingRequests(t *testing.T) {
	client, _ := loopbackClient(t, 200*time.Millisecond)
	reads := make([]devices.MemoryReadRequest, 32)
	for i := range reads {
		reads[i] = devices.MemoryReadRequest{
			RequestAddress: devices.AddressTuple{Address: 0x707802, AddressSpace: sni.AddressSpace_SnesABus},
			Size:           1,
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := client.MultiReadMemory(context.Background(), reads...)
		done <- err
	}()
	select {
	case err := <-done:
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("expected UDP timeout, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read batch did not return after UDP timeout")
	}
	if !client.IsClosed() {
		t.Fatal("socket still open after UDP timeout")
	}
}
