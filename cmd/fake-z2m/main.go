// Command fake-z2m runs a fake Zigbee2MQTT (internal/testkit/fakez2m) on an
// MQTT broker, with the devices of the JSON files in a directory (Zigbee2MQTT
// bridge/devices entries), for developing without Zigbee hardware.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"

	"smarthome/internal/testkit/fakez2m"
)

func main() {
	url := flag.String("url", "mqtt://127.0.0.1:1883", "MQTT broker URL")
	user := flag.String("user", "", "MQTT username")
	pass := flag.String("pass", "", "MQTT password")
	base := flag.String("base", "zigbee2mqtt", "base topic")
	dir := flag.String("fixtures", "cmd/plugin-zigbee/testdata", "directory of device JSON files")
	hold := flag.String("hold", "", "comma-separated fixture names (file without .json) that are not present at start but can be joined through the control address")
	control := flag.String("control", "", "loopback address (host:port) of a test control endpoint (see control.go); off by default")
	flag.Parse()

	files, err := filepath.Glob(filepath.Join(*dir, "*.json"))
	if err != nil || len(files) == 0 {
		fmt.Fprintf(os.Stderr, "fake-z2m: no *.json fixtures in %s\n", *dir)
		os.Exit(2)
	}
	sort.Strings(files)
	held := map[string]bool{}
	for _, n := range strings.Split(*hold, ",") {
		if n = strings.TrimSpace(n); n != "" {
			held[n] = true
		}
	}
	var fixtures [][]byte
	joinable := map[string][]byte{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fake-z2m: %v\n", err)
			os.Exit(2)
		}
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if held[name] {
			joinable[name] = b
			delete(held, name)
			continue
		}
		fixtures = append(fixtures, b)
		joinable[name] = b
	}
	if len(held) > 0 {
		fmt.Fprintf(os.Stderr, "fake-z2m: -hold names no fixture: %v\n", held)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	f := fakez2m.New(*url, *user, *pass, *base, fixtures...)
	if err := f.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "fake-z2m: %v\n", err)
		os.Exit(1)
	}
	if *control != "" {
		l, err := listenControl(*control)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fake-z2m: %v\n", err)
			os.Exit(2)
		}
		go func() {
			if err := (&controlServer{fake: f, fixture: joinable}).serve(l); err != nil {
				fmt.Fprintf(os.Stderr, "fake-z2m: control: %v\n", err)
			}
		}()
	}
	fmt.Printf("fake-z2m: %d fixture files, base topic %s\n", len(fixtures), *base)
	<-ctx.Done()
	f.Stop()
}
