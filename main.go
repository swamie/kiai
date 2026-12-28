package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"

	"kiai/colldb"
	"kiai/collector"
	"kiai/core"
	"kiai/job"
	"kiai/mirror"
	"kiai/osudir"
	"kiai/proto"
	"kiai/server"
	"kiai/ui"
)

func main() {
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(64 << 20)
	if err := run(os.Args[1:]); err != nil {
		showError(err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	id, browser := 0, true
	for _, arg := range args {
		switch arg {
		case "--version":
			showInfo(core.Name + " " + core.Version)
			return nil
		case "--unregister":
			return setProtocol(false)
		case "--no-browser":
			browser = false
		default:
			n, ok := proto.ParseLink(arg)
			if !ok {
				return fmt.Errorf("%q is not a collection link. It should look like osucollector.com/collections/123.", arg)
			}
			id = n
		}
	}

	ln, err := server.Listen()
	if err != nil {
		if !server.Handoff(id) {
			return fmt.Errorf("%s could not start because another program is using port %d. Close that program and try again.", core.Name, core.Port)
		}
		if browser {
			return openPage(id)
		}
		return nil
	}
	defer ln.Close()

	if proto.Supported() && !proto.Registered() && !protocolOff() {
		if err := proto.Register(); err != nil {
			fmt.Fprintln(os.Stderr, "Links from osucollector.com will not open in Kiai:", err)
		}
	}

	srv := server.New(server.Deps{
		Catalog:         collector.New(),
		Jobs:            job.New(mirror.New()),
		Static:          fs.FS(ui.FS),
		Load:            osudir.LoadConfig,
		Save:            osudir.SaveConfig,
		Owned:           osudir.Owned,
		Usable:          osudir.Usable,
		CollDBPath:      osudir.CollDBPath,
		CollDBAdd:       colldb.Add,
		OsuRunning:      colldb.OsuRunning,
		ProtoSupported:  proto.Supported,
		ProtoRegistered: proto.Registered,
		ProtoSet:        setProtocol,
		Quit:            func() { ln.Close() },
	})
	if browser {
		// The listener already queues connections, so the page can load before Run starts.
		if err := openPage(id); err != nil {
			go showError(err.Error()) // the Windows message box blocks until it is closed
		}
	}
	err = srv.Run(ln)
	if errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func openPage(id int) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/", core.Port)
	if id > 0 {
		url += fmt.Sprintf("#/c/%d", id)
	}
	if err := proto.OpenBrowser(url); err != nil {
		return fmt.Errorf("%s could not open your browser. Go to %s", core.Name, url)
	}
	return nil
}

func offMarker() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, core.Name, "protocolOff"), nil
}

func protocolOff() bool {
	path, err := offMarker()
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

func setProtocol(enable bool) error {
	path, err := offMarker()
	if err != nil {
		return err
	}
	if enable {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return proto.Register()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return err
	}
	return proto.Unregister()
}
