package main

import (
	"flag"
	"fmt"
	"github.com/alttpo/snes-devices/drivers/emunwa"
	"github.com/alttpo/snes-devices/drivers/fxpakpro"
	"github.com/alttpo/snes-devices/drivers/luabridge"
	"github.com/alttpo/snes-devices/drivers/mock"
	"github.com/alttpo/snes-devices/drivers/remex"
	"github.com/alttpo/snes-devices/drivers/retroarch"
	"github.com/postfinance/single"
	"log"
	"net/http"
	"runtime"
	"sni/cmd/sni/appversion"
	"sni/cmd/sni/config"
	"sni/cmd/sni/logging"
	"sni/cmd/sni/tray"
	"sni/devices/snes/drivers/proxy"
	"sni/services/grpcimpl"
	"sni/services/usb2snes"
)

import _ "net/http/pprof"

// build variables set via ldflags by `go build -ldflags="-X 'main.version=v1.0.0'"`:
var (
	version string = "v0.0.0"
	commit  string = "dirty"
	date    string = "2021-05-03T00:17:00Z"
	builtBy string = "go"
)

var (
	cpuprofile = flag.String("cpuprofile", "", "start pprof profiler on addr:port")
)

func main() {
	// keep the initial goroutine on this thread for GUI threading purposes
	runtime.LockOSThread()

	// make the version info public in the appversion package because the main package cannot be imported:
	appversion.Init(
		version,
		commit,
		date,
		builtBy,
	)

	config.InitDir()

	var err error

	// ensure only one instance of sni is running at a time:
	var one *single.Single
	one, _ = single.New("sni", single.WithLockPath(config.Dir))
	if err = one.Lock(); err != nil {
		fmt.Println(err)
		tray.ShowMessage("SNI", "SNI cannot start", err.Error())
		return
	}
	// release lock file:
	defer func(one *single.Single) {
		err := one.Unlock()
		if err != nil {
			fmt.Println(err)
		}
	}(one)

	// initialize tray, i.e. the Console window functionality:
	err = tray.Init()
	if err != nil {
		log.Fatalln(err)
		return
	}

	// initialize logging subsystem:
	logging.Init()

	flag.Parse()
	if *cpuprofile != "" {
		go func() {
			// "localhost:6060"
			// /debug/pprof/
			log.Println(http.ListenAndServe(*cpuprofile, nil))
		}()
	}

	// load configuration:
	config.Load()

	// explicitly initialize all the drivers:
	fxpakpro.DriverInit()
	remex.DriverInit()
	emunwa.DriverInit()
	luabridge.DriverInit()
	retroarch.DriverInit()
	mock.DriverInit()
	proxy.DriverInit()

	// start the servers:
	grpcimpl.StartGrpcServer()
	usb2snes.StartHttpServer()

	// start up a systray:
	tray.CreateSystray()

	log.Println("main: exit")
}
