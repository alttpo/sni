# SNI - Super Nintendo Interface

![SNI Logo](https://github.com/alttpo/sni/blob/main/cmd/sni/icon/sni-logo.png?raw=true)

SNI is an interface that allows multiple concurrent applications to access
various kinds of Super Nintendo devices connected to the computer.

SNI is cross-platform and works equally well on Windows, MacOS, and Linux
computers.

SNI is designed and implemented by **jsd1982** and was started in May 2021.

# For End Users

Simply start `sni.exe` (Windows) or `./SNI` (MacOS/Linux) and leave it running.

If you are using Linux and an SD2SNES hardware USB-enabled SNES cartridge, you will need to install the udev rule in `linux/udev/rules.d` and either reboot or reload udev. You will need root to do this.

```
$ sudo cp linux/udev/rules.d/51-fxpak.rules /etc/udev/rules.d/.
$ sudo udevadm control --reload
$ sudo udevadm trigger
```

SNI is intended to be easy to use with little to no direct user interaction. It should always Just Work™.

Once started, a systray icon will appear. Clicking it will reveal this menu:

![image](https://user-images.githubusercontent.com/538152/148602819-3d11d4a2-70c5-4f01-aca7-daef56af6801.png)

The top menu item is for informational purposes and shows the current version of SNI running. Clicking it will reveal the SNI logs/configuration folder, i.e. `%LOCALAPPDATA%\sni` on Windows, `~/.sni/` on MacOS/Linux.

The "Devices" sub menu will reflect the currently detected list of devices. A "Refresh" menu item is available to refresh the list and detect any new devices.

The "Applications" sub menu is driven by the `apps.yaml` configuration file as read from the SNI logs/configuration folder. See the example `apps.yaml` file distributed with SNI for documentation on how to configure custom app launchers. This file *MUST* be placed in the SNI logs/configuration folder (`%LOCALAPPDATA%\sni` or `~/.sni/`), *NOT* the current folder where `sni.exe` resides.

The "Disconnect SNES" menu item is sort of like an emergency stop button if you need to disconnect SNI from your SNES devices. This feature is intended to release the SD2SNES / FX Pak Pro device temporarily so that other non-SNI applications may make use of it. Note that this feature will not disconnect SNI applications from SNI. If SNI applications are currently connected to SNI, this will only be a temporary measure as the next application request made will automatically reestablish a connection with your SNES device.

The "Log all requests" is a checkbox menu item. Enabling it will enable detailed logging of all requests made to SNI via either the gRPC service or the usb2snes WebSockets compatibility protocol. If disabled, only error responses are recorded in the log.

The "Log all responses" is a checkbox menu item. Enabling it will enable detailed logging of all responses and exact response data sent back for all requests.

The "Show Console" is a checkbox menu item. Enabling/disabling it will show/hide the console window which displays diagnostic messages and log messages.

Currently supported SNES devices are:

* FX Pak Pro a.k.a. SD2SNES hardware USB-enabled SNES cartridge with usb2snes-compatible firmware (e.g. v1.10.3-usb)
* Lua Bridge compatible emulators e.g. Snes9x-rr, BizHawk
* RetroArch with bsnes-mercury emulator core

## Configuration

All configuration options are exposed via environment variables. At start-up,
SNI logs details about the environment variables that it reads and the defaults
it assumes if they are not set.

The following environment variables are defined:

| Name                      | Default                              | Purpose                                                                                                                                                   |
|---------------------------|--------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------|
| SNI_DEBUG                 | 0                                    | enable debug logging                                                                                                                                      |
| SNI_GRPC_LISTEN_HOST      | 0.0.0.0                              | grpc: host to listen on for gRPC connections                                                                                                              |
| SNI_GRPC_LISTEN_PORT      | 8191                                 | grpc: port to listen on for gRPC connections                                                                                                              |
| SNI_GRPCWEB_LISTEN_PORT   | 8190                                 | grpc-web: port to listen on for gRPC-Web connections (WebSockets support for gRPC)                                                                        |
| SNI_USB2SNES_DISABLE      | 0                                    | usb2snes: set to 1 to disable usb2snes server                                                                                                             |
| SNI_USB2SNES_LISTEN_ADDRS | 0.0.0.0:23074                        | usb2snes: comma-delimited list of host:ports to listen on                                                                                                 |
| SNI_FXPAKPRO_DISABLE      | 0                                    | fxpakpro: set to 1 to disable FX Pak Pro driver                                                                                                           |
| SNI_FXPAKPRO_READ_TIMEOUT | 15s                                  | fxpakpro: how long the device may send no data before a request fails                                                                                     |
| SNI_FXPAKPRO_WRITE_TIMEOUT | 15s                                 | fxpakpro: how long the device may accept no data before a request fails                                                                                   |
| SNI_FXPAKPRO_HONOR_CALLER_DEADLINE | 1                           | fxpakpro: set to 0 to make clients wait for device commands to finish even past their gRPC deadline; see [gRPC Deadlines and Cancellation](#grpc-deadlines-and-cancellation) |
| SNI_FXPAKPRO_CHUNK_DELAY  | 0s                                   | fxpakpro: optional pause after each 512-byte chunk written during a transfer (diagnostic)                                                                 |
| SNI_FXPAKTCP_DISABLE      | 0                                    | fxpaktcp: set to 1 to disable the driver for emulators that serve the FX Pak Pro USB protocol over TCP                                                    |
| SNI_FXPAKTCP_HOSTS        | 127.0.0.1:24940                      | fxpaktcp: comma-separated host:port list to look for such emulators at; empty for none                                                                    |
| SNI_RETROARCH_DISABLE     | 0                                    | retroarch: set to 1 to disable Retroarch driver                                                                                                           |
| SNI_RETROARCH_HOSTS       | localhost:55355                      | retroarch: list of comma-delimited host:port pairs to detect retroarch instances on; configure these with `network_cmd_port` setting in `retroarch.cfg`   |
| SNI_RETROARCH_DETECT_LOG  | 0                                    | retroarch: set to 1 to enable logging of RA emulator detection                                                                                            |
| SNI_LUABRIDGE_LISTEN_HOST | 127.0.0.1                            | luabridge: host/IP to listen on                                                                                                                           |
| SNI_LUABRIDGE_LISTEN_PORT | 65398                                | luabridge: port number to listen on                                                                                                                       |
| SNI_EMUNW_DISABLE         | 0                                    | nwa: set to 1 to disable emunwa protocol                                                                                                                  |
| SNI_EMUNW_DETECT_LOG      | 0                                    | nwa: set to 1 to enable logging of emulator detection                                                                                                     |
| SNI_EMUNW_HOSTS           | localhost:48879,...,localhost:48888  | nwa: comma-delimited list of host:port pairs to scan for nwa-enabled emulators                                                                            |
| NWA_PORT_RANGE            | 48879                                | nwa: default starting port number for port range (0xbeef)                                                                                                 |
| NWA_DISABLE_OLD_RANGE     | 1                                    | nwa: set to 1 to disable deprecated port range 65400..65409                                                                                               |
| SNI_PROXY_BACKEND_HOST    |                                      | proxy: host:port of remote SNI instance to proxy requests to.  For example, to use with [SNES on a Mister](https://github.com/MiSTer-devel/SNES_MiSTer)   |

### USB2SNES Compatibility

SNI also offers a compatibility `usb2snes` WebSockets server listening on port 23074.

The `usb2snes` listener on port `8080` has been deprecated as of v0.0.97 by default. To re-enable it, set this
environment variable before launching SNI:

```
SNI_USB2SNES_LISTEN_ADDRS=0.0.0.0:23074,0.0.0.0:8080
```

## Log Files

SNI logs important activity to a log file found in your system's temporary
folder.

On Windows, this folder is `%LOCALAPPDATA%\sni`.

On MacOS and Linux, this folder is `$XDG_CONFIG_HOME/sni/` or `$HOME/.config/sni/` with `$HOME/.sni/` as a fallback.
SNI uses the following order when choosing a config folder:
1. `$HOME/.sni/` if it already exists
2. `$XDG_CONFIG_HOME/sni/` if `$XDG_CONFIG_HOME` is set (not empty)
3. `$HOME/.config/sni/`

During start-up, in the console window, SNI will output where the current log
file is located at:
```
2022/01/07 20:33:28.378428 logging to '/Users/username/.sni/sni-2022-01-07T14-33-28-377Z.log'
```

# How to Build

## On Windows
```shell
go get ./...
go build -ldflags -H=windowsgui ./cmd/sni
```

## On MacOS
```shell
go get ./...
go build ./cmd/sni
```

## On Linux
```shell
sudo apt-get install -y gcc libgtk-3-dev libayatana-appindicator3-dev
go get ./...
go build ./cmd/sni
```

See [BUILD.md](BUILD.md#linux) for more details or if the build fails.

# For Developers

SNI offers a [gRPC](https://grpc.io/) API as its primary means of communication
with application clients.

## gRPC API Design Goals
1. The gRPC protocol implemented by SNI is entirely **stateless**.
1. Every request is always paired with a response and there is no chance of
   request-response ordering being broken.
1. Clients do not "bind" to any specific device and are instead free to make
   requests of any device connected to the system at any time.
1. All gRPC methods are "thread safe" and may be invoked concurrently with
   all other gRPC methods
1. A client's connection to the gRPC server does NOT indicate any
   device-specific connection has been established.
1. Device connections are only established between the SNI service and the
   device itself.
1. Device connections are created on-demand when clients make requests.
1. Device connections are maintained until an unrecoverable device error is
   encountered when talking with the device.
1. When a device error is encountered, the device connection is immediately
   closed and should be re-established with the next client request.
   This is done to attempt to keep the device in a consistent and usable state
   at all times and to never get "stuck" in a useless state where no requests
   can be satisfied.

If you find a scenario where any of these goals are violated, we urge you to
file an [issue report](https://github.com/alttpo/sni/issues/new).

## Generating gRPC Client Code
To get started, choose your favorite programming language and use grpc's
`protoc` tool to generate client code [using the provided sni.proto file](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto).

There is plenty of existing documentation on grpc's tooling, so we consider such
documentation out of the scope of SNI's documentation.

A great UI tool for ad-hoc testing of gRPC services is [grpcui](https://github.com/fullstorydev/grpcui).

To use `grpcui`, invoke it like this on the command line:

```grpcui -plaintext -port 8192 localhost:8191```

This will open the gRPC web UI at [localhost:8192](http://localhost:8192) and interface with SNI at localhost:8191.

SNI has grpc reflection enabled to allow using such ad-hoc testing tools as `grpcui`.

SNI also only exposes the "insecure" grpc protocol and does not make use of TLS
because of the need for low latency.

## gRPC Foreword
In this documentation we'll only refer to the gRPC services, methods, and
messages as they are defined by the [sni.proto](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto)
service definition file. It would not make much sense to discuss gRPC details
in terms of any one specific programming language's generated gRPC client API,
so we avoid doing so.

The gRPC client APIs generated by `protoc` can and do look very different
depending on the programming language and framework generated for and their
respective naming conventions and best practices.

## gRPC Services
In gRPC terms, a "service" is simply a collection of related methods. One can
think of it as somewhat analogous to a "class" in object-oriented terms.

SNI offers four primary gRPC services:
* `Devices`
* `DeviceMemory`
* `DeviceControl`
* `DeviceFilesystem`

and, for devices with the matching capability, three more:
* `DeviceMemoryWatch` (`WatchMemory`)
* `DeviceSRAM` (`SRAMControl`)
* `DeviceFilesystemExt` (one capability per method or option, `StatFile` to `WriteFile`)

Let's start with the [Devices](#devices) service as it serves as the main entry
point to SNI.

### Devices

The `Devices` service exposes a single method:

#### ListDevices
This method allows us to query the system and detect the currently connected
SNES devices.

Request:
```grpc
  // optional list of device kind filters
  repeated string kinds = 1;
```

As part of the request, we can filter on specific `kind`s of devices if we
want, or just leave the field empty to request all devices.

Response:
```grpc
  message Device {
    // URI that describes exactly how to connect to the device, e.g.:
    // RetroArch:  "ra://127.0.0.1:55355"
    // FX Pak Pro: "fxpakpro://./dev/cu.usbmodemDEMO000000001" (MacOS)
    //             "fxpakpro://./COM4"                         (Windows)
    //             "fxpakpro://./dev/ttyACM0"                  (Linux)
    // uri is used as the unique identifier of the device for clients to refer to
    string uri = 1;
    // friendly display name of the device
    string displayName = 2;
    // device kind, e.g. "fxpakpro", "retroarch", "lua"
    string kind = 3;
    // all device capabilities:
    repeated DeviceCapability capabilities = 4;
    // default address space for the device:
    AddressSpace defaultAddressSpace = 5;
  }

  repeated Device devices = 1;
```

The response contains a repeated list of `Device`s.

The ideal user experience would be to provide the end user with the list of
devices detected and let them select the best device to use for their gaming
session. This list should be refreshed periodically to accommodate for devices
being connected and disconnected at will.

`ListDevices` must never interfere with any other service call, so it should
always be safe to call at any point in time.

### Device URIs
A `Device` is uniquely identified by its `uri`. A Device URI always contains
enough information to uniquely identify the device it represents. Example
Device URIs are as follows:

* `ra://127.0.0.1:55355` (RetroArch instance)
* `fxpakpro://./COM4` (FX Pak Pro on Windows)
* `fxpakpro://./dev/cu.usbmodemDEMO000000001` (FX Pak Pro on MacOS)
* `fxpaktcp://127.0.0.1:24940` (an emulator serving the FX Pak Pro USB protocol over TCP)
* `luabridge://127.0.0.1:50996` (Lua Bridge client)

These URIs are NOT URLs; they have no meaning outside the SNI system. They
are arbitrarily constructed by SNI to be used as device identifiers. End users
cannot "click" on them and expect any useful action to occur. Ideally, end
users should never see a Device URI in an application's UI except perhaps in
a log file or console window.

Generally, the URI scheme (e.g. `ra`, `fxpakpro`) indicates the SNI driver used
to connect to the device. The URI host:port or the path component is then used
to uniquely identify the device, depending on its kind. If only a path is
required, then a `.` is used for the hostname to indicate a local device and
also to avoid URI parsing ambiguities.

Device URIs SHOULD NOT be hard-coded nor constructed dynamically by application
code. Most Device URIs are NOT guaranteed to be predictable due to several
external factors.

As an example, when an FX Pak Pro device is connected it may be assigned a random
COM port number on Windows systems e.g. COM3, COM4, COM8. This random assignment
is of course not predictable and would be very difficult to hard-code or assume
as a default.

Another counter example is the URIs for the Lua Bridge driver. Since SNI acts as
a server, and the lua script as a client, the URIs that SNI generates
represent the host:port of the _remote_ side of the TCP connection from SNI's
perspective as a server. These remote port numbers are randomly assigned by the
OS and are unpredictable.

For these reasons and more, it is best to avoid hard-coding Device URIs in
your application and instead always rely on the `ListDevices` method to return
the known URIs of currently connected devices.

However, there are certain cases where hand-crafting your own Device URIs may
be your only option where device detection would otherwise fail. For example,
you could have a RetroArch instance that is NOT running on the local system and
thus cannot be easily detected by `ListDevices`. For scenarios like these,
specific to the retroarch driver, the environment variable `SNI_RETROARCH_HOSTS`
is read on SNI start-up to allow for custom endpoints to be scanned for
RetroArch instances.

#### DisplayName
Each `Device` has a `displayName` field that can be presented to an end user.

#### Kind
The `Device`'s `kind` field can be used to group devices together which are
detected by the same driver. There are only a handful of distinct `kind` values
which correspond with the internal driver that the device is detected by.
These `kind` values are:

* `fxpakpro`
* `fxpaktcp`
* `luabridge`
* `retroarch`

#### Capabilities
Each `Device` has a list of `capabilities` that it supports. This list determines
what methods can be called on the `DeviceMemory` service and the `DeviceControl`
service.

Currently defined capabilities are:
```grpc
// capabilities of a device
enum DeviceCapability {
  None = 0;
  ReadMemory = 1;
  WriteMemory = 2;
  ExecuteASM = 3;
  ResetSystem = 4;
  PauseUnpauseEmulation = 5;
  PauseToggleEmulation = 6;
  ResetToMenu = 7;
  FetchFields = 8;

  ReadDirectory = 10;
  MakeDirectory = 11;
  RemoveFile = 12;
  RenameFile = 13;
  PutFile = 14;
  GetFile = 15;
  BootFile = 16;

  NWACommand = 20;

  // DeviceMemoryWatch
  WatchMemory = 30;
  // DeviceSRAM
  SRAMControl = 31;
  // DeviceFilesystemExt, one capability per feature (see each method's comment):
  StatFile = 32;
  // StatFile with freeSpace
  StatFileFreeSpace = 33;
  MoveFile = 34;
  SetFileInfo = 35;
  TruncateFile = 36;
  // FileCRC32 of whole files, or from an offset to the end
  FileCRC32 = 37;
  // FileCRC32 with a non-zero length
  FileCRC32Length = 38;
  // FileCRC32 with mode FileCRC32ModeKey
  FileCRC32Key = 39;
  // ReadFile from an offset to the end of the file
  ReadFile = 40;
  // ReadFile with a non-zero length
  ReadFileLength = 41;
  WriteFile = 42;

  // ReadDirectory entries carry more than name and type, one capability per field of DirEntry:
  // ReadDirectory entries have size
  ReadDirectoryFileSize = 43;
  // ReadDirectory entries have fatDate
  ReadDirectoryFileDate = 44;
  // ReadDirectory entries have fatTime
  ReadDirectoryFileTime = 45;
  // ReadDirectory entries have fatAttributes
  ReadDirectoryFileAttributes = 46;
}
```

The `ReadMemory` capability grants usage of the `DeviceMemory` service's
`SingleRead`, `MultiRead`, and `StreamRead` methods.

The `WriteMemory` capability grants usage of the the `DeviceMemory` service's
`SingleWrite`, `MultiWrite`, and `StreamWrite` methods.

The `ResetSystem` capability grants usage of the `DeviceControl` service's
`ResetSystem` method.

The `ResetToMenu` capability grants usage of the `DeviceControl` service's
`ResetToMenu` method.

The `PauseUnpauseEmulation` capability grants usage of the
`DeviceControl.PauseUnpauseEmulation` method.

The `PauseToggleEmulation` capability grants usage of the
`DeviceControl.PauseToggleEmulation` method.

There are two kinds of Pause capabilities (mainly for emulators) due to the
two kinds of commonly available yet incompatible pause control systems:
explicit pause vs. unpause, and toggling of the pause state without feedback.

### Memory Access

The memory access subsystem of SNI is designed to allow for flexibility in the
way memory addresses are specified to and translated by SNI.

For every memory access request (reads and writes), an address tuple must be
specified that represents a memory location:

* The 24-bit address value e.g. $7E0010, $F50010, $00FFB0
* The address space the address value is interpreted in e.g. FX Pak Pro, SNES
  A-bus, Raw
* The memory mapping mode of the ROM currently loaded e.g. LoROM, HiROM, ExHiROM

When a memory request is handled by SNI, the request address tuple is translated
into a device address tuple. The device address tuple is used to specify the
address to the specific device.

The request address space does not have to be the same as the device address
space. SNI knows how to translate between the available address spaces using
the values provided in the request address tuple. This feature allows
developers to select a single consistent address space to specify all memory
addresses with and let SNI translate as necessary.

The memory mapping mode is only required when translating between different
address spaces.

Let's define the concept of an **address space**. Memory addresses may be
specified in one of three address spaces:

* [FX Pak Pro address space](#fx-pak-pro-address-space)
* [SNES A-bus address space](#snes-a-bus-address-space)
* [Raw address space](#raw-address-space)

#### FX Pak Pro Address Space
The FX Pak Pro address space presents a 24-bit custom mapping where the various
kinds of SNES memory are linearly mapped to specific address ranges:

```
$00_0000..$DF_FFFF =   ROM contents, linearly mapped, read-write
$E0_0000..$EF_FFFF =  SRAM contents, linearly mapped, read-write
$F5_0000..$F6_FFFF =  WRAM contents, linearly mapped, read-only
$F7_0000..$F7_FFFF =  VRAM contents, linearly mapped, read-only
$F8_0000..$F8_FFFF =   APU contents, linearly mapped, read-only
$F9_0000..$F9_01FF = CGRAM contents, linearly mapped, read-only
$F9_0200..$F9_041F =   OAM contents, linearly mapped, read-only
$F9_0420..$F9_04FF =  MISC contents, linearly mapped, read-only
$F9_0500..$F9_06FF =         PPUREG, linearly mapped, read-only
$F9_0700..$F9_08FF =         CPUREG, linearly mapped, read-only
```

This mapping takes its name from the FX Pak Pro / SD2SNES cart. The cart
monitors all memory access exposed over the SNES memory bus and records the
data read from or written to each SNES memory chip into its own static RAM
chip found inside the cart. The address ranges above are the static RAM chip's
addresses used to store the memory data that was intercepted.

The FX Pak Pro SNI driver natively uses this address space and all requests
made to it are translated into this address space.

For developers familiar with the `usb2snes` WebSockets protocol, this is the
address space used by those systems.

SNI extends this address space to allow access to the FX Pak Pro cart's
`CMD` space. In simple terms, the `SNES` space is mapped starting at `$00_000000`
up to `$00_FFFFFF`, and the `CMD` space is mapped starting at `$01_000000`.
For any other SNES device, this `CMD` space is not used. This was put in place
to allow for backwards compatibility with the `usb2snes` protocol's `GetAddress`
and `PutAddress` opcodes with `"Space": "CMD"`.

#### SNES A-bus Address Space
The SNES A-bus is the primary memory bus that SNES code deals with. If you
are familiar with SNES development, this address space is probably the most
natural to you.

The exact address ranges and their interpretation depends on the memory mapping
mode of the ROM e.g. LoROM, HiROM, or ExHiROM.

#### Raw Address Space
The Raw address space serves as an escape mechanism to allow developers
complete control over the address values submitted to the underlying device.
When SNI sees a request with a raw address space, no address translation is
performed; the request address value is handed directly to the device as-is.

### DeviceMemory Service

#### [SingleRead](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L117) method

Reads a single memory segment with a given size from the given device.

Request:
```grpc
message SingleReadMemoryRequest {
  string uri = 1;
  ReadMemoryRequest request = 2;
}
message ReadMemoryRequest {
  uint32        requestAddress = 1;
  AddressSpace  requestAddressSpace = 2;
  MemoryMapping requestMemoryMapping = 4;

  uint32 size = 3;
}
```

The `uri` is required to identify the device to read memory from.

The `request` contains the memory details. It may seem unnecessary to split
the request into two messages but makes sense from a reuse standpoint when we
consider the `MultiReadRequest` method.

Response:
```grpc
message SingleReadMemoryResponse {
  string uri = 1;
  ReadMemoryResponse response = 2;
}
message ReadMemoryResponse {
  uint32        requestAddress = 1;
  AddressSpace  requestAddressSpace = 2;
  MemoryMapping requestMemoryMapping = 6;

  // the address sent to the device and its space
  uint32       deviceAddress = 3;
  AddressSpace deviceAddressSpace = 4;

  bytes data = 5;
}
```

The `response` contains both the request and device address tuples and the `data`
that was read. The device address tuple allows the developer to see what SNI
translated the address to in the device's address space.

#### [SingleWrite](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L119) method
Writes a single memory segment with the given data to the given device.

Request:
```grpc
message SingleWriteMemoryRequest {
  string uri = 1;
  WriteMemoryRequest request = 2;
}
message WriteMemoryRequest {
  uint32        requestAddress = 1;
  AddressSpace  requestAddressSpace = 2;
  MemoryMapping requestMemoryMapping = 4;

  bytes data = 3;
}
```

Similarly to `SingleRead`, the device `uri` must be specified and the `request`
to be fulfilled as well. The request address tuple specifies what memory
location to write to and the `data` is simply the data to write to that
location.

Response:
```grpc
message SingleWriteMemoryResponse {
  string uri = 1;
  WriteMemoryResponse response = 2;
}
message WriteMemoryResponse {
  uint32        requestAddress = 1;
  AddressSpace  requestAddressSpace = 2;
  MemoryMapping requestMemoryMapping = 6;

  uint32       deviceAddress = 3;
  AddressSpace deviceAddressSpace = 4;

  uint32 size = 5;
}
```

The response returns the `size` of the data written and where possible
(depending on the SNES device) waits for the write operation to complete
before returning.

#### [MultiRead](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L121) method
This method acts exactly the same as `SingleRead` except it allows multiple
requests to be executed together. The exact behavior depends on the SNES device
connected to. All read requests are issued to the device in the order they 
are requested. Generally, `SingleRead` is implemented in terms of `MultiRead`.

#### [MultiWrite](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L123) method
This method acts exactly the same as `SingleWrite` except it allows multiple
requests to be executed together. The exact behavior depends on the SNES device
connected to. All write requests are issued to the device in the order they 
are requested. Generally, `SingleWrite` is implemented in terms of `MultiWrite`.

#### [StreamRead](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L126) method
This method calls `MultiRead` for every request. All requests are streamed from
the client. Responses are streamed back to the client immediately after
executing the request and in the same order received.

#### [StreamWrite](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L128) method
This method calls `MultiWrite` for every request. All requests are streamed from
the client. Responses are streamed back to the client immediately after
executing the request and in the same order received.

### DeviceControl

#### [ResetSystem](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L81)
On devices that support it, this method resets the system the same way pressing
the RESET button/slider on the SNES hardware console does.

#### [ResetToMenu](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L21)
On devices that support it (currently only FXPakPro), this method resets the system to the menu.

#### [PauseUnpauseEmulation](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L83)
On devices that support it, this method allows the application to explicitly
control the paused/running state of emulation. This is generally not supported
on real hardware.

#### [PauseToggleEmulation](https://github.com/alttpo/sni/blob/main/protos/sni/sni.proto#L85)
On devices that support it, this method allows the application to simply
toggle the paused/running state of emulation. There is no feedback whether
the command was successful nor what the resulting state of paused/running is
after the toggle. This is generally not supported on real hardware.

### DeviceMemoryWatch

Available with the `WatchMemory` capability: an FX Pak Pro whose firmware has the
USB protocol extensions (sd2snes `README.USB-Extensions.md`), or an emulator that
serves them over TCP.

`WatchMemory` streams memory reads that the device takes by itself each time an
SNES-side counter byte reaches a chosen value, such as once per frame, so nothing
is polled and no frame is read twice or missed without being counted in
`skipped`. Watches of all clients with the same counter, `counterBits` and
`counterPhase` share one watcher on the device, which reads the union of their
reads. `WatchInfo` reports the limits, which all clients of a device share: the
distinct counters (`maxWatchers`), the 256-byte regions all watches together can
read (`maxRegions`), and about how many bytes per frame the device can send
(`frameBudget`).

While watches run, `DeviceMemory` reads and writes are served inside the watch
session. Other requests (files, control, `FetchFields`) end it briefly; the
watches miss a frame or two and carry on.

### DeviceSRAM

Available with the `SRAMControl` capability. `SetSRAMAutoSave` turns the device's
SRAM auto-save off or on for the running game, or back to its configuration;
`SyncSRAM` writes the game's SRAM to its save file now. The override ends when
SNI closes the device.

### DeviceFilesystem

`ReadDirectory` (capability `ReadDirectory`) lists a folder. Each `DirEntry` has a
`name` and a `type` (file or directory). It can also carry more fields, each one only
when the device has the capability for it:

| Field | Capability | Meaning |
|---|---|---|
| `size` | `ReadDirectoryFileSize` | file size in bytes; 0 for a directory |
| `fatDate` | `ReadDirectoryFileDate` | date last modified, FAT format: bits 15-9 year - 1980, 8-5 month, 4-0 day |
| `fatTime` | `ReadDirectoryFileTime` | time last modified, FAT format: bits 15-11 hour, 10-5 minute, 4-0 second / 2 |
| `fatAttributes` | `ReadDirectoryFileAttributes` | FAT attribute bits: $01 read-only, $02 hidden, $04 system, $10 directory, $20 archive |

The fields are proto3 `optional`, so check their presence: a device or SNI version
without them leaves them unset, and clients built before they existed ignore them.
Date and time are the device's local time, with no time zone.

The FX Pak Pro has all four with firmware v1.12.0 or later, which SNI tells from the
version the firmware reports (`FetchFields` `DeviceVersion`). Builds that report a
version without a number, such as `SNAPSHOT`, are treated as older firmware.

### DeviceFilesystemExt

More file operations. A device can have any of them, because firmware can
implement only part of the USB protocol extensions (sd2snes+, for example, has
only the CRC and file offsets), so each needs its own capability:

| Method | Capability | Option and the capability it also needs |
|---|---|---|
| `StatFile` | `StatFile` | `freeSpace`: `StatFileFreeSpace` |
| `MoveFile` (into another folder, optionally replacing a file) | `MoveFile` | |
| `SetFileInfo` | `SetFileInfo` | |
| `TruncateFile` | `TruncateFile` | |
| `FileCRC32` (computed on the device) | `FileCRC32` | a file with a `length`: `FileCRC32Length`; mode `FileCRC32ModeKey`: `FileCRC32Key` |
| `ReadFile` (streamed, from an offset) | `ReadFile` | `length`: `ReadFileLength` |
| `WriteFile` (streamed, at an offset) | `WriteFile` | `truncate`: `StatFile` and `TruncateFile`; `atomic`: `MoveFile`; `verify`: `FileCRC32Length` |

Without the capability a method fails with `UNIMPLEMENTED`. `WriteFile` can
truncate, write atomically (to a temporary file moved into place once complete)
and verify the result against the device's CRC-32.

`FileCRC32` takes any number of files and returns one result per file, in order:
a status (hashed, not found, or read error), the file's size, and the CRC-32 of
the range hashed. A file's range is `length` bytes at most from `offset`
(`length` 0 = to the end); a range that runs past the end stops there. Mode
`FileCRC32ModeKey` returns instead each ROM file's quick key as sd2snes+ computes
it, with the header it left out.

## gRPC Deadlines and Cancellation

SNI honors gRPC deadlines and cancellation. For the FX Pak Pro, a
deadline ends the client's wait but the device firmware still expects a completed
request/response cycle and any in-progress data transfer to run to completion.

The FX Pak Pro talks over USB in strict request/response order and there is
no way to cancel a command that has been started. If a command stops partway, the
next command would see data meant for the first one. Closing and reopening the USB
connection does not reliably reset the firmware. Once SNI has started a
command on the device it must always finish it:

* **You get your error at your deadline.** When your deadline passes or you
  cancel, SNI returns `DEADLINE_EXCEEDED` (or `CANCELLED`) right away.
* **The command finishes in the background.** SNI reads and discards any data
  the device still sends.
* **Later requests wait their turn.** Requests to the same device queue until
  the abandoned command has finished. A queued request whose own deadline
  passes while it waits fails with `DEADLINE_EXCEEDED` and sends nothing to
  the device.
* **An expired request sends nothing.** If your deadline has already passed
  when the request reaches the device, nothing is sent.
* **A failed background finish forces a reconnect.** If the device stops
  responding while finishing an abandoned command, the next request fails and
  SNI reconnects to the device.

### What a deadline error means for writes

A `DEADLINE_EXCEEDED` error does **not** mean the operation had no effect:

* **Memory writes** (`SingleWrite`, `MultiWrite`) that were already in flight
  are still completed. A `MultiWrite` is sent to the device in batches. The
  batch in progress completes and later batches are not sent so the whole write
  may not have been applied in full.
* **File uploads** (`PutFile`) must still send the whole declared size to the
  device. After your deadline passes, SNI can no longer read from your request
  data, so it **fills the rest of the file with zero bytes**. The file on the
  SD card ends up the right size but has zeros from that point on.
* **File downloads** (`GetFile`) are read to the end and discarded.

### Avoiding unwanted deadline errors

File transfers can take a long time. While a file allocation runs on a large,
nearly full SD card, the FX Pak Pro can stop responding for several seconds.
To avoid unwanted deadline errors:

* **Use a generous deadline on file transfers or none at all.** SNI has its
  own timeouts that detect a stuck device. If the device sends no data for
  `SNI_FXPAKPRO_READ_TIMEOUT`, or accepts none for
  `SNI_FXPAKPRO_WRITE_TIMEOUT` (15 seconds by default), the request fails.
  These timeouts start over whenever data moves, so a slow transfer that is
  still making progress is not cut off. You do not need a client deadline to
  protect against a hung device.
* **If you use a deadline, base it on the file size.** Time a transfer of a
  similar size on your own setup and allow plenty of margin on top, rather
  than using a fixed short timeout.
* **Set deadlines per call, not as a default for the whole channel.** A short
  deadline that suits frequent memory reads is far too short for a ROM upload.
  Some gRPC client libraries and frameworks apply a default deadline to every
  call, so check yours.
* **Expect polling to stall during transfers.** Requests to a device run one
  at a time. A memory read sent during an upload, or just after an abandoned
  one, waits until the transfer finishes. If your app polls memory with short
  deadlines, pause the polling during file transfers, or treat
  `DEADLINE_EXCEEDED` as "try again later" rather than as a lost connection.
* **Be aware of the periodic SRAM sync to the SD card.** When SRAM is used by
  a ROM, the firmware periodically synchronizes the SRAM contents to the SD
  card at a cadence of 250 ms. This operation takes precedence over USB
  protocol handling and may take a few dozen milliseconds to complete. This 
  means any short deadlines you set for reads or writes will fail while this
  synchronization happens.

To make SNI wait for each command to finish, even past your deadline, set
`SNI_FXPAKPRO_HONOR_CALLER_DEADLINE=0`. The setting only changes whether you
get your error at the deadline or when the device is done.

## Device Behavior

### FX Pak Pro

#### Reads and Writes

For the FX Pak Pro, the firmware VGET/VPUT commands are used for read and write
respectively, which allow for 8 smaller requests to be sent to the cart in a
single USB request-response cycle. Each small request can be up to 255 bytes
thus allowing for a maximum of 2040 bytes to be read by a single VGET command.
Each original client request larger than 255 bytes is broken up into several 
small 255-byte sized requests followed by the remainder if any. After this step,
the small requests are batched into groups of 8 and put into VGET/VPUT commands 
which are then sent to the device until all original client requests are 
satisfied.

When targeting the FX Pak Pro it is advisable to keep this 8 requests per USB
request-response cycle limitation in mind as it could impact the correctness
of your application logic.

The hardware cannot be stopped or suspended to service read or write requests.
This implies there is no guarantee of atomicity or consistency of data
returned from a read operation.

#### Feature Support Matrix

A ROM's usage of certain enhancement chips affects the availability of features offered
by the FX Pak Pro. The following table applies to the firmware version v1.11.0:

| Chip | WRAM mirror<br/>($F50000) | USB EXE<br/>($2C00) |
|------|---------------------------|---------------------|
| Base | Y                         | Y                   |
| DSP  | Y                         | Y                   |
| CX4  | N                         | N                   |
| GSU  | N                         | N                   |
| OBC1 | N                         | N                   |
| SA1  | N                         | N                   |
| SDD1 | N                         | N                   |
| SGB  | N                         | N                   |

The "WRAM mirror" feature refers to how the FPGA spies on the SNES bus and captures
WRAM writes into its internal SRAM chip at addresses $F50000..$F6FFFF. This feature
is only present for "base" ROMs (ones which do not use significant enhancement
chips) and DSP-using ROMs (e.g. Mario Kart, Pilotwings, etc.).

The "USB EXE" feature refers to the 512-byte area of FPGA BRAM mapped to the SNES
address range $002C00..$002DFF. If the byte at $002C00 is not $00 then the NMI
vector is overridden to point to this block of ASM code. Applications can upload custom
ASM code into this memory region.

#### WRAM writes

SNI uses a custom feature of the pak to handle writes to the WRAM region
`$F5:0000-F6:FFFF` in the FX Pak Pro address space.

The pak cannot normally write to WRAM at arbitrary points in time due to
design limitations of the SNES itself. WRAM is located in the SNES and is
not accessible by the cartridge; only the CPU can write to WRAM.

To get around this limitation, the pak offers a feature we'll call USB EXE.

The pak maps a writable 512 byte RAM buffer into the SNES A-bus at
`$2C00-2DFF` in banks `$00-3F` and banks `$80-BF`. When this region is written
to, the USB EXE feature is enabled. When the SNES reads the NMI vector
(at `$FFEA`) to jump to, the pak overrides the vector to point to its own
code buffer mapped at `$2C00`.
The SNES then jumps to that code which should itself end in a `JMP ($FFEA)`
so that the original NMI vector is executed as well. To disable the feature,
write `$00` to `$00:2C00`.

That's great and all, but what does that have to do with WRAM writes?

In this 512 byte buffer, we can place any arbitrary code we want, including
**code that writes to WRAM**. SNI does exactly that using `MVN` instructions.

There are a few caveats:

* The USB EXE feature can only be used once per frame.
* The buffer available for custom ASM is only 512 bytes in size.
* The current SNI implementation has a fixed overhead of `0x1B` bytes of setup
  ASM code plus `0x0C` bytes of ASM code per transfer; these overheads
  shorten the amount of WRAM data available to write per frame.
* It costs time to await the USB EXE feature to be available to write to
  and to confirm that the USB EXE code was executed on the next frame.
  In practice, this whole process takes on average 36ms.

To take more control over the approach, you can use the `CMD` space mapping
in the FXPakPro address space and use the `$2C00` feature yourself. The
`CMD` space is mapped from `$01_000000` to `$01_FFFFFF` in the FXPakPro
address space.

This would mean generating your own SNES ASM code to perform your custom
WRAM write logic (or whatever else you want).

SNI has [its own internal Go package](https://github.com/alttpo/snes/blob/main/asm/emitter.go)
that is very capable of programmatically emitting SNES machine code. If your
application is written in Go, you are free to reuse this package. For other
languages, feel free to take inspiration from the package's simple design
and implement your own ASM emitter library.

To see this package in action, you can run `go test memory_test.go` in the
[snes/drivers/fxpakpro](https://github.com/alttpo/sni/blob/main/snes/drivers/fxpakpro/memory_test.go#L12)
folder after checking out the repository. This test will show the ASM generated
as text with helpful comments about the machine code emitted.

### RetroArch

The RetroArch SNI driver assumes most emulator cores expose the SNES A-bus
address space. This is true for the **bsnes-mercury** core at least. Unfortunately,
RetroArch provides no ability via network commands to detect which emulator
core is running let alone determine the address space the core uses. It is
therefore impossible for SNI to determine how best to translate addresses
for RetroArch in general.

Regardless, SNI makes a best-effort approach to translate addresses using
the provided address space and memory mapping mode fields required to be
present in the request.

If working with multiple emulator cores, it is advisable for the application
to offer the end user a manual selection of which emulator core is running
and then use the Raw address space for memory requests so that SNI does not
translate the address mistakenly.

Until the situation is resolved on RetroArch's end and we can reliably
detect the emulator core and discover its memory mapping, we cannot accept
nor act on bug reports about this particular situation as there is nothing
that can be done about it from SNI's perspective.

#### Reads and Writes

RetroArch processes its network commands during vsync just after the last game
frame is presented to the end user. This means there is a **maximum delay of
16ms** between when RetroArch receives the network command into its buffer and
when it performs the command and sends back the reply.

Since network commands are queued up while waiting for RetroArch to process them,
we can submit multiple commands into the queue and then RetroArch will process
all of them in order during vsync.

SNI takes advantage of this regular cadence and sends multiple requests during
the 16ms window. Replies are awaited for in the order commands were delivered.

This design allows multiple applications to issue reads and writes concurrently
without waiting for each other to complete. It also increases throughput for
applications that submit multiple read requests sequentially.

#### RetroArch Versions

RetroArch version 1.9.0 and earlier have different behavior from RetroArch
version 1.9.2 and later with respect to network commands. Version 1.9.1 is
broken so don't use it.

Version 1.9.0 and earlier only support the commands `READ_CORE_RAM` and
`WRITE_CORE_RAM`. These commands have many limitations and in most cases are
not enabled out of the box. They also rely on the "Cheevos" achievement
system to function as they were originally designed for implementing
achievements with.

Version 1.9.2 and later added new commands `READ_CORE_MEMORY` and
`WRITE_CORE_MEMORY` which are not dependent on the Cheevos system and are
better designed to be general purpose memory access commands.

The older `WRITE_CORE_RAM` command does not send back a reply for successful
writes. Without this reply, SNI does not know when the write completed thus
making writes appear to the application to complete much faster than they
actually do.

The newer `READ_CORE_MEMORY` and `WRITE_CORE_MEMORY` commands always send
back replies. SNI always waits for those replies before completing the requests
and returning the response to the application. These commands can also reply
back with specific text describing errors when they occur. SNI forwards those
error messages to the application.
