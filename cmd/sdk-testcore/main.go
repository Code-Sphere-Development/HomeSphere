// Command sdk-testcore is a minimal core for the integration tests of the
// plugin SDKs in other languages. It serves exactly one plugin session on
// the Unix socket given by -socket. Every message from the plugin is
// printed to stdout as one line of protojson (a PluginMessage); every line
// read from stdin must be a protojson CoreMessage and is sent to the plugin.
// Once the socket accepts connections it prints {"listening":true}.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

func main() {
	socket := flag.String("socket", "", "Unix socket to listen on")
	flag.Parse()
	if *socket == "" {
		fmt.Fprintln(os.Stderr, "sdk-testcore: -socket is required")
		os.Exit(2)
	}
	_ = os.Remove(*socket)
	lis, err := net.Listen("unix", *socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sdk-testcore:", err)
		os.Exit(1)
	}
	core := fakecore.New()
	stop := core.Serve(lis)
	defer stop()

	out := bufio.NewWriter(os.Stdout)
	emit := func(line []byte) {
		out.Write(line)
		out.WriteByte('\n')
		out.Flush()
	}
	emit([]byte(`{"listening":true}`))

	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			var m pluginpb.CoreMessage
			if err := protojson.Unmarshal(sc.Bytes(), &m); err != nil {
				fmt.Fprintln(os.Stderr, "sdk-testcore: bad core message:", err)
				continue
			}
			core.Out <- &m
		}
		// stdin closed: the test is over.
		os.Exit(0)
	}()

	for m := range core.In {
		b, err := protojson.Marshal(m)
		if err != nil {
			fmt.Fprintln(os.Stderr, "sdk-testcore:", err)
			continue
		}
		var buf bytes.Buffer // protojson output is unstable in whitespace; compact it
		if json.Compact(&buf, b) != nil {
			continue
		}
		emit(buf.Bytes())
	}
}
